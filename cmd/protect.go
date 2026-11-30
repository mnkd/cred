package cmd

import (
	"errors"
	"fmt"
	"io"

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

// writesProtected reports whether new values of ns must be encrypted. A
// namespace that already holds an envelope counts as protected even if
// config.yml says otherwise, so editing config.yml alone cannot make new
// values plaintext.
func writesProtected(cfg *config.Config, ns string) (bool, error) {
	nsConfig := cfg.Namespaces[ns]
	if nsConfig.Protected {
		return true, nil
	}
	service := keyring.ServiceName(ns)
	for _, key := range sortedKeys(nsConfig.Keys) {
		v, err := getSecret(service, key)
		if errors.Is(err, keyring.ErrNotFound) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("check whether %s/%s is protected: %w", ns, key, err)
		}
		if protect.IsEnvelope(v) {
			return true, nil
		}
	}
	return false, nil
}

// secretWriter stores values in one namespace, encrypted when the namespace
// is protected. It never creates the Secure Enclave key; only
// `cred namespace protect` does.
type secretWriter struct {
	ns  string
	key *protect.Key
}

func newSecretWriter(cfg *config.Config, ns string) (*secretWriter, error) {
	protected, err := writesProtected(cfg, ns)
	if err != nil || !protected {
		return &secretWriter{ns: ns}, err
	}
	k, err := protect.EncryptionKey(newEnclave(), false)
	if err != nil {
		return nil, err
	}
	return &secretWriter{ns: ns, key: &k}, nil
}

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
// marks ns as protected in cfg; the caller saves cfg. It shows no prompt:
// encrypting needs only the public key.
func protectNamespace(cfg *config.Config, ns string, stderr io.Writer) error {
	nsConfig, ok := cfg.Namespaces[ns]
	if !ok {
		return fmt.Errorf("namespace %q does not exist", ns)
	}
	k, err := protect.EncryptionKey(newEnclave(), true)
	if err != nil {
		return err
	}

	service := keyring.ServiceName(ns)
	encrypted, skipped := 0, 0
	for _, key := range sortedKeys(nsConfig.Keys) {
		v, err := getSecret(service, key)
		if errors.Is(err, keyring.ErrNotFound) {
			fmt.Fprintf(stderr, "⚠ Skipping %s: not found in keyring\n", key)
			continue
		}
		if err != nil {
			return fmt.Errorf("failed to retrieve %s: %w", key, err)
		}
		if protect.IsEnvelope(v) {
			skipped++
			continue
		}
		sealed, err := protect.Seal(k, ns, key, v)
		if err != nil {
			return fmt.Errorf("encrypt %s: %w", key, err)
		}
		if err := setSecret(service, key, sealed); err != nil {
			return fmt.Errorf("failed to store %s: %w", key, err)
		}
		encrypted++
	}

	nsConfig.Protected = true
	cfg.Namespaces[ns] = nsConfig
	fmt.Fprintf(stderr, "✓ Protected namespace %q: %d encrypted", ns, encrypted)
	if skipped > 0 {
		fmt.Fprintf(stderr, ", %d already encrypted", skipped)
	}
	fmt.Fprintln(stderr)
	return nil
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
