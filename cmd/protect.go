package cmd

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mnkd/cred/internal/config"
	"github.com/mnkd/cred/internal/enclave"
	"github.com/mnkd/cred/internal/keyring"
	"github.com/mnkd/cred/internal/protect"
)

// Replaced in tests.
var (
	getSecret  = keyring.Get
	setSecret  = keyring.Set
	newEnclave = func() protect.Enclave { return enclave.Device{} }
)

// storedEnvelopes reads the values of ns that config.yml lists and returns
// the envelopes among them, by key. A value that cannot be read is skipped;
// the error is returned only when no value could be read at all, so one
// unreadable item does not block a write.
func storedEnvelopes(cfg *config.Config, ns string) (map[string]string, error) {
	service := keyring.ServiceName(ns)
	found := map[string]string{}
	readable := 0
	var readErr error
	for _, key := range sortedKeys(cfg.Namespaces[ns].Keys) {
		v, err := getSecret(service, key)
		if errors.Is(err, keyring.ErrNotFound) {
			continue
		}
		if err != nil {
			if readErr == nil {
				readErr = fmt.Errorf("check whether %s/%s is protected: %w", ns, key, err)
			}
			continue
		}
		readable++
		if protect.IsEnvelope(v) {
			found[key] = v
		}
	}
	if readable == 0 {
		return found, readErr
	}
	return found, nil
}

// secretWriter stores values in one namespace, encrypted when the namespace
// is protected. It never creates the Secure Enclave key; only
// `cred namespace protect` does.
type secretWriter struct {
	ns  string
	key *protect.Key
}

// newSecretWriter decides whether new values of ns are encrypted: when
// config.yml marks ns as protected, or when any of its values is an
// envelope. The second rule keeps writes encrypted when only the mark is
// removed from config.yml, or when a plaintext item is added next to the
// envelopes.
//
// The key must be the one that encrypted the existing envelopes. A key item
// that was replaced after `cred namespace protect` would otherwise receive
// every value written from then on.
func newSecretWriter(cfg *config.Config, ns string) (*secretWriter, error) {
	stored, err := storedEnvelopes(cfg, ns)
	if err != nil && !cfg.Namespaces[ns].Protected {
		return nil, err
	}
	if !cfg.Namespaces[ns].Protected && len(stored) == 0 {
		return &secretWriter{ns: ns}, nil
	}
	k, err := protect.EncryptionKey(newEnclave(), false)
	if err != nil {
		return nil, err
	}
	for _, key := range sortedKeys(stored) {
		if err := protect.Check(k, stored[key]); err != nil {
			return nil, fmt.Errorf("%s/%s: %w; not storing new values with the current key", ns, key, err)
		}
	}
	return &secretWriter{ns: ns, key: &k}, nil
}

// Protected reports whether Set encrypts.
func (w *secretWriter) Protected() bool { return w.key != nil }

func (w *secretWriter) Set(key, value string) error {
	if w.key != nil {
		var err error
		if value, err = protect.Seal(*w.key, w.ns, key, value); err != nil {
			return fmt.Errorf("encrypt %s: %w", key, err)
		}
	}
	return setSecret(keyring.ServiceName(w.ns), key, value)
}

// protectNamespace encrypts every value of ns that is not encrypted yet and
// marks ns as protected in cfg; the caller saves cfg and reports the counts.
// It asks the user once: encrypting needs only the public key, but the key
// is confirmed first, since this is where cred starts to trust it.
//
// The key is created only when no value is protected yet. If the key is gone
// while protected values exist, a new key would leave them unrecoverable
// without saying so, so that is an error.
func protectNamespace(cfg *config.Config, ns string, stderr io.Writer) (encrypted, skipped int, err error) {
	nsConfig, ok := cfg.Namespaces[ns]
	if !ok {
		return 0, 0, fmt.Errorf("namespace %q does not exist", ns)
	}

	service := keyring.ServiceName(ns)
	values := map[string]string{}
	var keys []string
	var protectedNS []string
	for _, key := range sortedKeys(nsConfig.Keys) {
		v, err := getSecret(service, key)
		if errors.Is(err, keyring.ErrNotFound) {
			fmt.Fprintf(stderr, "⚠ Skipping %s: not found in keyring\n", key)
			continue
		}
		if err != nil {
			return 0, 0, fmt.Errorf("failed to retrieve %s: %w", key, err)
		}
		keys = append(keys, key)
		values[key] = v
		if protect.IsEnvelope(v) && len(protectedNS) == 0 {
			protectedNS = append(protectedNS, ns)
		}
	}
	for _, name := range sortedKeys(cfg.Namespaces) {
		if cfg.Namespaces[name].Protected && name != ns {
			protectedNS = append(protectedNS, name)
		}
	}

	k, err := protect.EncryptionKey(newEnclave(), len(protectedNS) == 0)
	if errors.Is(err, protect.ErrKeyMissing) {
		return 0, 0, fmt.Errorf("%w (protected: %s)", err, strings.Join(protectedNS, ", "))
	}
	if err != nil {
		return 0, 0, err
	}
	// The key item may hold a key that cred did not create. Confirm the key
	// with the user's authentication before trusting it with any value.
	if err := protect.ConfirmKey(newEnclave(), k, "protect namespace "+ns); err != nil {
		return 0, 0, err
	}
	// An envelope of another key is not "already encrypted": it cannot be
	// decrypted. Check them all before writing anything.
	for _, key := range keys {
		if v := values[key]; protect.IsEnvelope(v) {
			if err := protect.Check(k, v); err != nil {
				return 0, 0, fmt.Errorf("%s/%s: %w", ns, key, err)
			}
		}
	}

	for _, key := range keys {
		if protect.IsEnvelope(values[key]) {
			skipped++
			continue
		}
		sealed, err := protect.Seal(k, ns, key, values[key])
		if err != nil {
			return 0, 0, fmt.Errorf("encrypt %s: %w", key, err)
		}
		if err := setSecret(service, key, sealed); err != nil {
			return 0, 0, fmt.Errorf("failed to store %s: %w", key, err)
		}
		encrypted++
	}

	nsConfig.Protected = true
	cfg.Namespaces[ns] = nsConfig
	return encrypted, skipped, nil
}

// readSecret reads one value, and decrypts it with one authentication if it
// is protected.
func readSecret(ns, key string) (string, error) {
	v, err := getSecret(keyring.ServiceName(ns), key)
	if err != nil || !protect.IsEnvelope(v) {
		return v, err
	}
	values, err := protect.Decrypt(newEnclave(), "read "+ns+"/"+key,
		[]protect.Item{{Namespace: ns, Key: key, Value: v}})
	if err != nil {
		return "", err
	}
	return values[0], nil
}
