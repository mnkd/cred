package cmd

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mnkd/cred/internal/config"
	"github.com/mnkd/cred/internal/keyring"
	"github.com/mnkd/cred/internal/protect"
	"github.com/mnkd/cred/internal/protect/protecttest"
)

// stubStore replaces getSecret and setSecret with an in-memory keychain
// keyed by "<service>/<key>".
func stubStore(t *testing.T, items map[string]string) {
	t.Helper()
	origGet, origSet := getSecret, setSecret
	getSecret = func(service, key string) (string, error) {
		v, ok := items[service+"/"+key]
		if !ok {
			return "", keyring.ErrNotFound
		}
		return v, nil
	}
	setSecret = func(service, key, value string) error {
		items[service+"/"+key] = value
		return nil
	}
	t.Cleanup(func() { getSecret, setSecret = origGet, origSet })
}

// stubEnclave replaces newEnclave with a software stand-in.
func stubEnclave(t *testing.T, e *protecttest.Enclave) {
	t.Helper()
	orig := newEnclave
	newEnclave = func() protect.Enclave { return e }
	t.Cleanup(func() { newEnclave = orig })
}

func testConfig(namespaces map[string][]string) *config.Config {
	cfg := &config.Config{Version: 1, Default: "default", Namespaces: map[string]config.Namespace{}}
	for ns, keys := range namespaces {
		cfg.EnsureNamespace(ns)
		for _, k := range keys {
			cfg.SetKeyMeta(ns, k, config.KeyMeta{})
		}
	}
	return cfg
}

// decrypt opens a stored envelope with the stand-in, for checking results.
func decrypt(t *testing.T, e *protecttest.Enclave, ns, key, value string) string {
	t.Helper()
	got, err := protect.Decrypt(e, "test", []protect.Item{{Namespace: ns, Key: key, Value: value}})
	if err != nil {
		t.Fatalf("decrypt %s/%s: %v", ns, key, err)
	}
	return got[0]
}

func TestProtectNamespace(t *testing.T) {
	items := map[string]string{
		"cred:work/A":  "value-a",
		"cred:work/B":  "value-b",
		"cred:other/C": "value-c",
	}
	stubStore(t, items)
	e := &protecttest.Enclave{}
	stubEnclave(t, e)
	cfg := testConfig(map[string][]string{"work": {"A", "B", "MISSING"}, "other": {"C"}})

	var out strings.Builder
	if err := protectNamespace(cfg, "work", &out); err != nil {
		t.Fatal(err)
	}
	if len(e.Reasons) != 0 {
		t.Errorf("protect asked the user %d times; encrypting needs no prompt", len(e.Reasons))
	}

	for _, k := range []string{"A", "B"} {
		v := items["cred:work/"+k]
		if !protect.IsEnvelope(v) {
			t.Fatalf("%s = %q, want an envelope", k, v)
		}
		if got := decrypt(t, e, "work", k, v); got != "value-"+strings.ToLower(k) {
			t.Errorf("%s decrypts to %q", k, got)
		}
	}
	if items["cred:other/C"] != "value-c" {
		t.Error("another namespace was changed")
	}
	if !cfg.Namespaces["work"].Protected {
		t.Error("the namespace is not marked as protected")
	}
	if !strings.Contains(out.String(), "MISSING") {
		t.Errorf("output %q does not mention the missing item", out.String())
	}
	if e.Created != 1 {
		t.Errorf("created %d keys, want 1", e.Created)
	}

	// A second run skips values that are already encrypted.
	a := items["cred:work/A"]
	items["cred:work/NEW"] = "value-new"
	cfg.SetKeyMeta("work", "NEW", config.KeyMeta{})
	if err := protectNamespace(cfg, "work", io.Discard); err != nil {
		t.Fatal(err)
	}
	if items["cred:work/A"] != a {
		t.Error("an encrypted value was encrypted again")
	}
	if !protect.IsEnvelope(items["cred:work/NEW"]) {
		t.Error("a value added in between was not encrypted")
	}
	if e.Created != 1 {
		t.Error("a second key was created")
	}
}

func TestProtectNamespaceErrors(t *testing.T) {
	tests := []struct {
		name    string
		ns      string
		enclave *protecttest.Enclave
		wantErr error
	}{
		{"no Secure Enclave", "work", &protecttest.Enclave{Unavailable: true}, protect.ErrUnavailable},
		{"key without presence", "work", &protecttest.Enclave{NoPresence: true}, protect.ErrNoPresence},
		{"unknown namespace", "nope", &protecttest.Enclave{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := map[string]string{"cred:work/A": "value-a"}
			stubStore(t, items)
			stubEnclave(t, tt.enclave)
			cfg := testConfig(map[string][]string{"work": {"A"}})

			err := protectNamespace(cfg, tt.ns, io.Discard)
			if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if items["cred:work/A"] != "value-a" || cfg.Namespaces["work"].Protected {
				t.Error("the namespace was changed")
			}
		})
	}
}

func TestSecretWriter(t *testing.T) {
	e := &protecttest.Enclave{}
	if _, err := protect.EncryptionKey(e, true); err != nil {
		t.Fatal(err)
	}
	k, _ := protect.LoadKey(e)
	envelope, err := protect.Seal(k, "work", "OLD", "old")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name      string
		protected bool
		existing  map[string]string
		wantEnc   bool
	}{
		{"plain namespace", false, map[string]string{"cred:work/OLD": "old"}, false},
		{"protected namespace", true, nil, true},
		{"envelope while config says not protected", false, map[string]string{"cred:work/OLD": envelope}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := map[string]string{}
			for k, v := range tt.existing {
				items[k] = v
			}
			stubStore(t, items)
			stubEnclave(t, e)
			cfg := testConfig(map[string][]string{"work": {"OLD"}})
			ns := cfg.Namespaces["work"]
			ns.Protected = tt.protected
			cfg.Namespaces["work"] = ns

			w, err := newSecretWriter(cfg, "work")
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Set("NEW", "value-new"); err != nil {
				t.Fatal(err)
			}
			got := items["cred:work/NEW"]
			if protect.IsEnvelope(got) != tt.wantEnc {
				t.Fatalf("stored %q, want encrypted = %v", got, tt.wantEnc)
			}
			if tt.wantEnc && decrypt(t, e, "work", "NEW", got) != "value-new" {
				t.Error("the stored envelope does not decrypt to the value")
			}
		})
	}
}

func TestSecretWriterWithoutKey(t *testing.T) {
	stubStore(t, map[string]string{})
	e := &protecttest.Enclave{}
	stubEnclave(t, e)
	cfg := testConfig(map[string][]string{"work": nil})
	ns := cfg.Namespaces["work"]
	ns.Protected = true
	cfg.Namespaces["work"] = ns

	if _, err := newSecretWriter(cfg, "work"); !errors.Is(err, protect.ErrKeyMissing) {
		t.Fatalf("err = %v, want ErrKeyMissing", err)
	}
	if e.Created != 0 {
		t.Error("set created a key; only protect may")
	}
}
