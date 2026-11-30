package main

// Commands for the remaining tests of plan 025: one authentication per
// request (AU-01, AU-04), tampering (SE-03, SE-05), the public key (SE-04),
// and injection into a command (RT-01, RT-04, RT-05).

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/zalando/go-keyring"
)

func seal(pub []byte, name, value string) (envelope, error) {
	sePub, err := ecdh.P256().NewPublicKey(pub)
	if err != nil {
		return envelope{}, err
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return envelope{}, err
	}
	shared, err := eph.ECDH(sePub)
	if err != nil {
		return envelope{}, err
	}
	salt, nonce := make([]byte, 32), make([]byte, 12)
	rand.Read(salt)
	rand.Read(nonce)
	dk, err := deriveKey(shared, salt)
	if err != nil {
		return envelope{}, err
	}
	block, _ := aes.NewCipher(dk)
	gcm, _ := cipher.NewGCM(block)
	kid := keyID(pub)
	return envelope{
		Version: formatV1, Alg: algV1, KeyID: kid,
		Ephemeral: eph.PublicKey().Bytes(), Salt: salt, Nonce: nonce,
		Sealed: gcm.Seal(nil, nonce, []byte(value), aad(kid, name)),
	}, nil
}

// open decrypts an envelope stored under name. The format checks run before
// the key is used, so a rejected envelope never reaches the Secure Enclave.
func open(h int32, k storedKey, name string, env envelope) ([]byte, error) {
	if env.Version != formatV1 || env.Alg != algV1 {
		return nil, errors.New("unsupported format")
	}
	if env.KeyID != keyID(k.Pub) {
		return nil, errors.New("key ID does not match")
	}
	shared, err := seECDHCtx(h, k.Blob, env.Ephemeral)
	if err != nil {
		return nil, err
	}
	dk, err := deriveKey(shared, env.Salt)
	if err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(dk)
	gcm, _ := cipher.NewGCM(block)
	v, err := gcm.Open(nil, env.Nonce, env.Sealed, aad(env.KeyID, name))
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	return v, nil
}

func loadEnvelope(name string) (envelope, error) {
	var env envelope
	s, err := keyring.Get(service, name)
	if err != nil {
		return env, fmt.Errorf("load %s: %w", name, err)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return env, err
	}
	return env, json.Unmarshal(b, &env)
}

func randomValue() string {
	raw := make([]byte, 24)
	rand.Read(raw)
	return "dummy-" + hex.EncodeToString(raw)
}

// cmdPubcheck derives the public key from the stored blob without using the
// private key, and compares it with the stored public key (SE-04).
func cmdPubcheck() error {
	k, err := loadKey()
	if err != nil {
		return err
	}
	derived, err := sePublicKey(k.Blob)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "public key derived from the blob matches the stored one: %v\n", bytes.Equal(derived, k.Pub))
	fmt.Fprintf(os.Stderr, "key refuses to work without user presence: %v\n", seRequiresPresence(k.Blob))
	def, max := reuseDurations()
	fmt.Fprintf(os.Stderr, "Touch ID reuse duration: default %.0f s, maximum %.0f s\n", def, max)
	return nil
}

type check struct {
	id, name string
	ok       bool
	detail   string
}

// cmdSelftest runs the tamper and context tests with one authentication.
// The secrets are sealed in memory, so nothing is written to the keychain.
func cmdSelftest() error {
	k, err := loadKey()
	if err != nil {
		return err
	}
	values := map[string]string{"T1": randomValue(), "T2": randomValue(), "T3": randomValue()}
	envs := map[string]envelope{}
	for _, n := range []string{"T1", "T2", "T3"} {
		if envs[n], err = seal(k.Pub, n, values[n]); err != nil {
			return err
		}
	}

	h, err := authOpen("run the cred self test (3 secrets, one request)")
	if err != nil {
		return err
	}
	var results []check
	add := func(id, name string, ok bool, detail string) {
		results = append(results, check{id, name, ok, detail})
	}
	expectFail := func(id, name string, env envelope, as string, blob []byte) {
		kk := k
		if blob != nil {
			kk.Blob = blob
		}
		_, err := open(h, kk, as, env)
		add(id, name, err != nil, fmt.Sprint(err))
	}

	// AU-01: three secrets with one authentication.
	all := true
	for _, n := range []string{"T1", "T2", "T3"} {
		v, err := open(h, k, n, envs[n])
		if err != nil || string(v) != values[n] {
			all = false
		}
	}
	add("AU-01", "decrypt 3 secrets with one authentication", all, "")

	// SE-03: tampering.
	flipped := envs["T1"]
	flipped.Sealed = append([]byte(nil), flipped.Sealed...)
	flipped.Sealed[0] ^= 0x01
	expectFail("SE-03", "flipped ciphertext byte", flipped, "T1", nil)

	tag := envs["T1"]
	tag.Sealed = append([]byte(nil), tag.Sealed...)
	tag.Sealed[len(tag.Sealed)-1] ^= 0x01
	expectFail("SE-03", "flipped tag byte", tag, "T1", nil)

	expectFail("SE-03", "T1's ciphertext stored under T2 (AAD name)", envs["T1"], "T2", nil)

	mixed := envs["T1"]
	mixed.Ephemeral = envs["T2"].Ephemeral
	expectFail("SE-03", "ephemeral key swapped from T2", mixed, "T1", nil)

	salted := envs["T1"]
	salted.Salt = envs["T2"].Salt
	expectFail("SE-03", "salt swapped from T2", salted, "T1", nil)

	wrongKid := envs["T1"]
	wrongKid.KeyID = "0000000000000000"
	expectFail("SE-03", "different key ID", wrongKid, "T1", nil)

	v2 := envs["T1"]
	v2.Version = 2
	expectFail("SE-03", "unknown format version", v2, "T1", nil)

	// SE-05: a damaged key blob fails without any fallback.
	badBlob := append([]byte(nil), k.Blob...)
	badBlob[len(badBlob)/2] ^= 0x01
	expectFail("SE-05", "damaged key blob", envs["T1"], "T1", badBlob)

	// AU-04: after the request ends, the context cannot be used again.
	authClose(h)
	_, err = open(h, k, "T1", envs["T1"])
	add("AU-04", "use of the context after it was invalidated", err != nil, fmt.Sprint(err))

	failed := 0
	for _, r := range results {
		status := "PASS"
		if !r.ok {
			status = "FAIL"
			failed++
		}
		line := fmt.Sprintf("%s %-6s %s", status, r.id, r.name)
		if r.detail != "" && r.detail != "<nil>" {
			line += "  (" + firstLine(r.detail) + ")"
		}
		fmt.Fprintln(os.Stderr, line)
	}
	if failed > 0 {
		return fmt.Errorf("%d checks failed", failed)
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 120 {
		s = s[:120] + "..."
	}
	return s
}

// cmdRun decrypts the named secrets with one authentication, invalidates the
// context, and replaces itself with the command, which gets the values as
// environment variables. Values never appear in arguments or output.
func cmdRun(names, command []string) error {
	k, err := loadKey()
	if err != nil {
		return err
	}
	envs := map[string]envelope{}
	for _, n := range names {
		if envs[n], err = loadEnvelope(n); err != nil {
			return err
		}
	}
	h, err := authOpen(fmt.Sprintf("run %s with %s", command[0], strings.Join(names, ", ")))
	if err != nil {
		return err
	}
	environ := os.Environ()
	for _, n := range names {
		v, err := open(h, k, n, envs[n])
		if err != nil {
			authClose(h)
			return fmt.Errorf("%s: %w", n, err)
		}
		environ = append(environ, n+"="+string(v))
	}
	authClose(h)
	path, err := exec.LookPath(command[0])
	if err != nil {
		return err
	}
	return syscall.Exec(path, command, environ)
}
