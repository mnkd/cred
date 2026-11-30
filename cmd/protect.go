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

// writesProtected reports whether new values of ns must be encrypted. A
// namespace that already holds an envelope counts as protected even if the
// `protected` line is removed from config.yml.
//
// Only the first readable value is checked: protect encrypts values in sorted
// order and stops at the first failure, and set encrypts every value of a
// protected namespace, so a namespace with an envelope has one in its first
// readable value. A value that cannot be read is skipped rather than failing
// the write, unless no value can be read at all.
func writesProtected(cfg *config.Config, ns string) (bool, error) {
	nsConfig := cfg.Namespaces[ns]
	if nsConfig.Protected {
		return true, nil
	}
	service := keyring.ServiceName(ns)
	var readErr error
	for _, key := range sortedKeys(nsConfig.Keys) {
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
		return protect.IsEnvelope(v), nil
	}
	return false, readErr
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
// marks ns as protected in cfg; the caller saves cfg and reports the counts.
// It shows no prompt: encrypting needs only the public key.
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
