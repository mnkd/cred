// Command cred-se-poc is exploratory code for plan 025. It is not part of cred.
//
// Usage:
//
//	cred-se-poc init               create the Secure Enclave key and store it with go-keyring
//	cred-se-poc init-native        create the key and store it through the Security framework
//	cred-se-poc put <name>         encrypt a random dummy value and store it
//	cred-se-poc get <name>         decrypt with user presence and print the value
//	cred-se-poc reset              delete everything this tool stored
package main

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
	"errors"
	"fmt"
	"os"

	"github.com/zalando/go-keyring"
)

const (
	service    = "cred-se-poc"
	keyAccount = "_se_key"
	// nativeKeyAccount holds the key blob stored through the Security
	// framework, so only this program is on the item's access list.
	nativeKeyAccount = "_se_key_native"
	namespace        = "poc"
	formatV1         = 1
	algV1            = "p256-ecdh-hkdf-sha256-aes256gcm"
)

type storedKey struct {
	Blob []byte `json:"blob"`
	Pub  []byte `json:"pub"`
}

type envelope struct {
	Version   int    `json:"v"`
	Alg       string `json:"alg"`
	KeyID     string `json:"kid"`
	Ephemeral []byte `json:"epk"`
	Salt      []byte `json:"salt"`
	Nonce     []byte `json:"nonce"`
	Sealed    []byte `json:"ct"` // ciphertext followed by the GCM tag
}

func keyID(pub []byte) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

func aad(kid, name string) []byte {
	return fmt.Appendf(nil, "cred|v%d|%s|%s|%s|%s", formatV1, algV1, kid, namespace, name)
}

func deriveKey(shared, salt []byte) ([]byte, error) {
	return hkdf.Key(sha256.New, shared, salt, "cred secret v1", 32)
}

func loadKey() (storedKey, error) {
	var k storedKey
	if b, err := kcGet(service, nativeKeyAccount); err == nil {
		fmt.Fprintln(os.Stderr, "using the key stored through the Security framework")
		return k, json.Unmarshal(b, &k)
	}
	s, err := keyring.Get(service, keyAccount)
	if err != nil {
		return k, fmt.Errorf("load key: %w", err)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return k, fmt.Errorf("decode key: %w", err)
	}
	return k, json.Unmarshal(b, &k)
}

func cmdInit() error {
	if !seAvailable() {
		return errors.New("Secure Enclave is not available")
	}
	blob, pub, err := seCreateKey()
	if err != nil {
		return err
	}
	b, _ := json.Marshal(storedKey{Blob: blob, Pub: pub})
	if err := keyring.Set(service, keyAccount, base64.StdEncoding.EncodeToString(b)); err != nil {
		return fmt.Errorf("store key: %w", err)
	}
	fmt.Fprintf(os.Stderr, "created key %s (blob %d bytes)\n", keyID(pub), len(blob))
	return nil
}

func cmdInitNative() error {
	if !seAvailable() {
		return errors.New("Secure Enclave is not available")
	}
	blob, pub, err := seCreateKey()
	if err != nil {
		return err
	}
	b, _ := json.Marshal(storedKey{Blob: blob, Pub: pub})
	if err := kcSet(service, nativeKeyAccount, b); err != nil {
		return fmt.Errorf("store key: %w", err)
	}
	fmt.Fprintf(os.Stderr, "created key %s, stored through the Security framework\n", keyID(pub))
	return nil
}

func cmdPut(name string) error {
	k, err := loadKey()
	if err != nil {
		return err
	}
	sePub, err := ecdh.P256().NewPublicKey(k.Pub)
	if err != nil {
		return fmt.Errorf("parse public key: %w", err)
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	shared, err := eph.ECDH(sePub)
	if err != nil {
		return err
	}
	salt := make([]byte, 32)
	nonce := make([]byte, 12)
	rand.Read(salt)
	rand.Read(nonce)
	dk, err := deriveKey(shared, salt)
	if err != nil {
		return err
	}
	block, _ := aes.NewCipher(dk)
	gcm, _ := cipher.NewGCM(block)

	// A random dummy value, so no real secret is ever used in the PoC.
	raw := make([]byte, 24)
	rand.Read(raw)
	value := "dummy-" + hex.EncodeToString(raw)

	kid := keyID(k.Pub)
	env := envelope{
		Version: formatV1, Alg: algV1, KeyID: kid,
		Ephemeral: eph.PublicKey().Bytes(), Salt: salt, Nonce: nonce,
		Sealed: gcm.Seal(nil, nonce, []byte(value), aad(kid, name)),
	}
	b, _ := json.Marshal(env)
	if err := keyring.Set(service, name, base64.StdEncoding.EncodeToString(b)); err != nil {
		return fmt.Errorf("store secret: %w", err)
	}
	sum := sha256.Sum256([]byte(value))
	fmt.Fprintf(os.Stderr, "stored %q, sha256 of value %s\n", name, hex.EncodeToString(sum[:8]))
	return nil
}

func cmdGet(name string) error {
	k, err := loadKey()
	if err != nil {
		return err
	}
	s, err := keyring.Get(service, name)
	if err != nil {
		return fmt.Errorf("load secret: %w", err)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return fmt.Errorf("decode secret: %w", err)
	}
	var env envelope
	if err := json.Unmarshal(b, &env); err != nil {
		return fmt.Errorf("parse secret: %w", err)
	}
	if env.Version != formatV1 || env.Alg != algV1 || env.KeyID != keyID(k.Pub) {
		return errors.New("unsupported format or key")
	}
	shared, err := seECDH(k.Blob, env.Ephemeral, fmt.Sprintf("read the secret %q", name))
	if err != nil {
		return err
	}
	dk, err := deriveKey(shared, env.Salt)
	if err != nil {
		return err
	}
	block, _ := aes.NewCipher(dk)
	gcm, _ := cipher.NewGCM(block)
	value, err := gcm.Open(nil, env.Nonce, env.Sealed, aad(env.KeyID, name))
	if err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	sum := sha256.Sum256(value)
	fmt.Fprintf(os.Stderr, "decrypted %q, sha256 of value %s\n", name, hex.EncodeToString(sum[:8]))
	fmt.Println(string(value))
	return nil
}

func cmdReset() error {
	fmt.Fprintln(os.Stderr, "SecItemDelete of the native key:", kcDelete(service, nativeKeyAccount))
	err := keyring.DeleteAll(service)
	if err != nil {
		return fmt.Errorf("reset: %w", err)
	}
	fmt.Fprintln(os.Stderr, "deleted all items of", service)
	return nil
}

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "init":
		err = cmdInit()
	case len(os.Args) == 2 && os.Args[1] == "init-native":
		err = cmdInitNative()
	case len(os.Args) == 3 && os.Args[1] == "put":
		err = cmdPut(os.Args[2])
	case len(os.Args) == 3 && os.Args[1] == "get":
		err = cmdGet(os.Args[2])
	case len(os.Args) == 2 && os.Args[1] == "reset":
		err = cmdReset()
	default:
		err = errors.New("usage: cred-se-poc init | init-native | put <name> | get <name> | reset")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
