// Package protect encrypts values with a Secure Enclave key that needs the
// user's presence (ADR-008). It holds no Apple API calls: those are behind
// Enclave, which internal/enclave implements, so this package is tested with
// the software stand-in in protecttest.
package protect

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
)

// Enclave is the Secure Enclave and the keychain item that holds cred's key.
type Enclave interface {
	Available() bool
	// CreateKey creates a key that needs user presence and returns its blob.
	CreateKey() ([]byte, error)
	// PublicKey returns the public key (X9.63) of a blob, without a prompt.
	PublicKey(blob []byte) ([]byte, error)
	// RequiresPresence reports whether the key refuses to work without
	// authentication. It never shows a prompt.
	RequiresPresence(blob []byte) bool
	// Authenticate asks the user once. Key operations of the returned
	// session do not ask again.
	Authenticate(reason string) (Session, error)
	// LoadKeyItem returns an error that wraps fs.ErrNotExist when there is
	// no key item, and another error when it exists but cannot be read.
	LoadKeyItem() ([]byte, error)
	// StoreKeyItem adds the key item. It never replaces an existing one.
	StoreKeyItem(data []byte) error
}

// Session is one authentication. Close invalidates it.
type Session interface {
	ECDH(blob, peer []byte) ([]byte, error)
	Close()
}

var (
	ErrUnavailable    = errors.New("this Mac has no Secure Enclave that cred can use")
	ErrKeyMissing     = errors.New("the Secure Enclave key is gone, so protected values cannot be recovered; delete each protected namespace with `cred namespace delete` (to delete the default namespace, first make another one the default with `cred namespace default`), create it again, and register its values again")
	ErrKeyUnreadable  = errors.New("the Secure Enclave key cannot be read; it may have been replaced, or access was denied")
	ErrNoPresence     = errors.New("the Secure Enclave key works without user presence, so cred did not create it; refusing to encrypt with it")
	ErrNotCredKey     = errors.New("the Secure Enclave key does not work after you authenticated, so cred did not create it; refusing to encrypt with it")
	ErrOtherKey       = errors.New("encrypted with another Secure Enclave key, so it cannot be recovered")
	ErrUnknownVersion = errors.New("encrypted in a format this version of cred does not know")
	ErrMalformed      = errors.New("the encrypted value is damaged")
	ErrDecrypt        = errors.New("decryption failed: the value was changed or moved to another key")
)

// Key is cred's Secure Enclave key: the blob that only this Mac's Secure
// Enclave can use, and its public key.
type Key struct {
	blob []byte
	pub  []byte
}

// LoadKey reads the key item. It never creates a key and never falls back.
func LoadKey(e Enclave) (Key, error) {
	blob, err := e.LoadKeyItem()
	if errors.Is(err, fs.ErrNotExist) {
		return Key{}, ErrKeyMissing
	}
	if err != nil {
		return Key{}, fmt.Errorf("%w: %v", ErrKeyUnreadable, err)
	}
	pub, err := e.PublicKey(blob)
	if err != nil {
		return Key{}, fmt.Errorf("%w: %v", ErrKeyUnreadable, err)
	}
	return Key{blob: blob, pub: pub}, nil
}

// EncryptionKey returns the key to encrypt new values with. With create, a
// key is created when there is none; a key item that exists but cannot be
// read is an error either way, so it is never replaced.
func EncryptionKey(e Enclave, create bool) (Key, error) {
	if !e.Available() {
		return Key{}, ErrUnavailable
	}
	k, err := LoadKey(e)
	if errors.Is(err, ErrKeyMissing) && create {
		k, err = createKey(e)
	}
	if err != nil {
		return Key{}, err
	}
	// Only the public key is needed to encrypt, so a key that someone else
	// put in the item would work silently. cred's key always asks.
	if !e.RequiresPresence(k.blob) {
		return Key{}, ErrNoPresence
	}
	return k, nil
}

// ConfirmKey asks the user once, with reason in the prompt, and checks that
// the key works with that authentication and matches its public key.
//
// EncryptionKey's check only shows that the key fails without
// authentication. A key that someone else put in the item can fail that way
// too and still be usable without the user, for example one unlocked by a
// password its creator knows. Such a key does not work with the user's
// authentication, so this tells it apart from a key cred created.
func ConfirmKey(e Enclave, k Key, reason string) error {
	pub, err := ecdh.P256().NewPublicKey(k.pub)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrKeyUnreadable, err)
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	want, err := eph.ECDH(pub)
	if err != nil {
		return err
	}

	s, err := e.Authenticate(reason)
	if err != nil {
		return fmt.Errorf("authentication failed: %w", err)
	}
	defer s.Close()
	got, err := s.ECDH(k.blob, eph.PublicKey().Bytes())
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNotCredKey, err)
	}
	if !bytes.Equal(got, want) {
		return ErrNotCredKey
	}
	return nil
}

func createKey(e Enclave) (Key, error) {
	blob, err := e.CreateKey()
	if err != nil {
		return Key{}, fmt.Errorf("create the Secure Enclave key: %w", err)
	}
	if err := e.StoreKeyItem(blob); err != nil {
		return Key{}, fmt.Errorf("store the Secure Enclave key: %w", err)
	}
	return LoadKey(e)
}

// Item is a value read from the keychain and where it was stored.
type Item struct {
	Namespace string
	Key       string
	Value     string // the envelope
}

// Decrypt decrypts every item with one authentication, whose prompt shows
// reason. Every envelope is checked before the prompt, so a value that
// cannot be decrypted does not ask the user first.
func Decrypt(e Enclave, reason string, items []Item) ([]string, error) {
	if !e.Available() {
		return nil, ErrUnavailable
	}
	k, err := LoadKey(e)
	if err != nil {
		return nil, err
	}
	envs := make([]envelope, len(items))
	for i, it := range items {
		if envs[i], err = parse(k, it.Value); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", it.Namespace, it.Key, err)
		}
	}

	s, err := e.Authenticate(reason)
	if err != nil {
		return nil, fmt.Errorf("authentication failed: %w", err)
	}
	defer s.Close()

	values := make([]string, len(items))
	for i, it := range items {
		if values[i], err = open(s, k, envs[i], it.Namespace, it.Key); err != nil {
			return nil, fmt.Errorf("%s/%s: %w", it.Namespace, it.Key, err)
		}
	}
	return values, nil
}

// Check checks an envelope's format and key ID, without decrypting it.
func Check(k Key, value string) error {
	_, err := parse(k, value)
	return err
}
