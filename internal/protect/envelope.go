package protect

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	// envelopePrefix marks a protected value of any version, so a value
	// written by a later cred is not taken for plaintext.
	envelopePrefix = "cred-se:"
	v1Prefix       = "cred-se:v1:"
	algV1          = "p256-ecdh-hkdf-sha256-aes256gcm"
	hkdfInfo       = "cred secret v1"
)

type envelope struct {
	KeyID     string `json:"kid"`
	Ephemeral []byte `json:"epk"`   // X9.63
	Salt      []byte `json:"salt"`  // for HKDF
	Nonce     []byte `json:"nonce"` // for AES-GCM
	Sealed    []byte `json:"ct"`    // ciphertext followed by the tag
}

// IsEnvelope reports whether a stored value is protected.
func IsEnvelope(value string) bool {
	return strings.HasPrefix(value, envelopePrefix)
}

// ID is the key ID that envelopes name: the first 8 bytes of the SHA-256 of
// the public key, in hex.
func (k Key) ID() string {
	sum := sha256.Sum256(k.pub)
	return hex.EncodeToString(sum[:8])
}

// Seal encrypts value for the key, bound to where it is stored.
func Seal(k Key, namespace, key, value string) (string, error) {
	pub, err := ecdh.P256().NewPublicKey(k.pub)
	if err != nil {
		return "", fmt.Errorf("parse the public key: %w", err)
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		return "", err
	}
	env := envelope{KeyID: k.ID(), Ephemeral: eph.PublicKey().Bytes(), Salt: make([]byte, 32)}
	rand.Read(env.Salt)
	gcm, err := newGCM(shared, env.Salt)
	if err != nil {
		return "", err
	}
	env.Nonce = make([]byte, gcm.NonceSize())
	rand.Read(env.Nonce)
	env.Sealed = gcm.Seal(nil, env.Nonce, []byte(value), aad(env.KeyID, namespace, key))

	b, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	return v1Prefix + base64.StdEncoding.EncodeToString(b), nil
}

// parse decodes an envelope for k without using the private key.
func parse(k Key, value string) (envelope, error) {
	var env envelope
	if !strings.HasPrefix(value, v1Prefix) {
		return env, ErrUnknownVersion
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, v1Prefix))
	if err != nil {
		return env, ErrMalformed
	}
	if err := json.Unmarshal(b, &env); err != nil {
		return env, ErrMalformed
	}
	if env.KeyID != k.ID() {
		return env, ErrOtherKey
	}
	return env, nil
}

func open(s Session, k Key, env envelope, namespace, key string) (string, error) {
	shared, err := s.ECDH(k.blob, env.Ephemeral)
	if err != nil {
		// A swapped ephemeral key is still a valid point, so it fails
		// below; an invalid one fails here.
		return "", fmt.Errorf("%w: %v", ErrDecrypt, err)
	}
	gcm, err := newGCM(shared, env.Salt)
	if err != nil {
		return "", err
	}
	if len(env.Nonce) != gcm.NonceSize() {
		return "", ErrMalformed
	}
	v, err := gcm.Open(nil, env.Nonce, env.Sealed, aad(env.KeyID, namespace, key))
	if err != nil {
		return "", ErrDecrypt
	}
	return string(v), nil
}

func newGCM(shared, salt []byte) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, shared, salt, hkdfInfo, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// aad binds an envelope to its key and to where it is stored. Each variable
// field is prefixed with its length: names may contain "|", and without the
// lengths ("a|b", "c") and ("a", "b|c") would give the same bytes.
func aad(kid, namespace, key string) []byte {
	return fmt.Appendf(nil, "cred|v1|%s|%d:%s|%d:%s|%d:%s",
		algV1, len(kid), kid, len(namespace), namespace, len(key), key)
}
