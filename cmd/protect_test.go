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
	encrypted, skipped, err := protectNamespace(cfg, "work", &out)
	if err != nil {
		t.Fatal(err)
	}
	if encrypted != 2 || skipped != 0 {
		t.Errorf("encrypted %d, skipped %d; want 2 and 0", encrypted, skipped)
	}
	if len(e.Reasons) != 1 || e.Reasons[0] != "protect namespace work" {
		t.Errorf("authenticated %q, want once to confirm the key", e.Reasons)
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
	encrypted, skipped, err = protectNamespace(cfg, "work", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if encrypted != 1 || skipped != 2 {
		t.Errorf("second run: encrypted %d, skipped %d; want 1 and 2", encrypted, skipped)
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

			_, _, err := protectNamespace(cfg, tt.ns, io.Discard)
			if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if items["cred:work/A"] != "value-a" || cfg.Namespaces["work"].Protected {
				t.Error("the namespace was changed")
			}
		})
	}
}

// A key that passes the silent probe but does not work after the user
// authenticated is not cred's key, e.g. one that someone planted.
func TestProtectNamespaceRejectsKeyThatFailsAfterAuthentication(t *testing.T) {
	tests := []struct {
		name    string
		enclave *protecttest.Enclave
		wantErr error
	}{
		{"key does not work with the authentication", &protecttest.Enclave{ECDHErr: errors.New("needs an application password")}, protect.ErrNotCredKey},
		{"authentication cancelled", &protecttest.Enclave{AuthErr: errors.New("cancelled")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := map[string]string{"cred:work/A": "value-a"}
			stubStore(t, items)
			stubEnclave(t, tt.enclave)
			cfg := testConfig(map[string][]string{"work": {"A"}})

			_, _, err := protectNamespace(cfg, "work", io.Discard)
			if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if items["cred:work/A"] != "value-a" || cfg.Namespaces["work"].Protected {
				t.Error("the namespace was changed")
			}
		})
	}
}

func TestProtectNamespaceAfterKeyLoss(t *testing.T) {
	tests := []struct {
		name  string
		setup func(cfg *config.Config, items map[string]string)
	}{
		{
			// The namespace itself holds envelopes of the lost key.
			name:  "envelopes in the namespace",
			setup: func(cfg *config.Config, items map[string]string) {},
		},
		{
			// Another namespace is protected; its values need the lost key.
			name: "another protected namespace",
			setup: func(cfg *config.Config, items map[string]string) {
				cfg.SetKeyMeta("new", "N", config.KeyMeta{})
				items["cred:new/N"] = "value-n"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items := map[string]string{"cred:work/A": "value-a"}
			stubStore(t, items)
			e := &protecttest.Enclave{}
			stubEnclave(t, e)
			cfg := testConfig(map[string][]string{"work": {"A"}})
			if _, _, err := protectNamespace(cfg, "work", io.Discard); err != nil {
				t.Fatal(err)
			}
			e.Item = nil // the key item is deleted
			tt.setup(cfg, items)
			target := "work"
			if _, ok := cfg.Namespaces["new"]; ok {
				target = "new"
			}
			before := items["cred:"+target+"/"+map[string]string{"work": "A", "new": "N"}[target]]

			_, _, err := protectNamespace(cfg, target, io.Discard)
			if !errors.Is(err, protect.ErrKeyMissing) {
				t.Fatalf("err = %v, want ErrKeyMissing", err)
			}
			if !strings.Contains(err.Error(), "work") {
				t.Errorf("err = %v, want it to name the protected namespace work", err)
			}
			if e.Created != 1 {
				t.Errorf("created %d keys; a new key must not replace the lost one", e.Created)
			}
			if after := items["cred:"+target+"/"+map[string]string{"work": "A", "new": "N"}[target]]; after != before {
				t.Error("a value was changed")
			}
		})
	}
}

func TestProtectNamespaceRejectsEnvelopeOfAnotherKey(t *testing.T) {
	other := &protecttest.Enclave{}
	ok, err := protect.EncryptionKey(other, true)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := protect.Seal(ok, "work", "A", "value-a")
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]string{"cred:work/A": foreign, "cred:work/B": "value-b"}
	stubStore(t, items)
	e := &protecttest.Enclave{}
	if _, err := protect.EncryptionKey(e, true); err != nil {
		t.Fatal(err)
	}
	stubEnclave(t, e)
	cfg := testConfig(map[string][]string{"work": {"A", "B"}})

	_, _, err = protectNamespace(cfg, "work", io.Discard)
	if !errors.Is(err, protect.ErrOtherKey) {
		t.Fatalf("err = %v, want ErrOtherKey", err)
	}
	if items["cred:work/B"] != "value-b" || cfg.Namespaces["work"].Protected {
		t.Error("the namespace was changed")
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

func TestSecretWriterSkipsUnreadableValues(t *testing.T) {
	e := &protecttest.Enclave{}
	k, err := protect.EncryptionKey(e, true)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := protect.Seal(k, "work", "B", "b")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		items   map[string]string
		wantEnc bool
		wantErr bool
	}{
		{"unreadable, then plain", map[string]string{"cred:work/B": "b"}, false, false},
		{"unreadable, then envelope", map[string]string{"cred:work/B": envelope}, true, false},
		{"nothing readable", map[string]string{}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubStore(t, tt.items)
			stubEnclave(t, e)
			read := getSecret
			getSecret = func(service, key string) (string, error) {
				if key == "A" {
					return "", keyring.ErrTimeout
				}
				return read(service, key)
			}
			cfg := testConfig(map[string][]string{"work": {"A", "B"}})
			if tt.name == "nothing readable" {
				cfg = testConfig(map[string][]string{"work": {"A"}})
			}

			w, err := newSecretWriter(cfg, "work")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error = %v", err, tt.wantErr)
			}
			if err == nil && w.Protected() != tt.wantEnc {
				t.Errorf("encrypts = %v, want %v", w.Protected(), tt.wantEnc)
			}
		})
	}
}

// The namespace counts as protected if any value is an envelope, so a
// plaintext item that sorts first does not make new values plaintext.
func TestSecretWriterAnyEnvelopeProtects(t *testing.T) {
	e := &protecttest.Enclave{}
	k, err := protect.EncryptionKey(e, true)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := protect.Seal(k, "work", "TOKEN", "t")
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]string{"cred:work/AAA": "planted-plaintext", "cred:work/TOKEN": envelope}
	stubStore(t, items)
	stubEnclave(t, e)
	cfg := testConfig(map[string][]string{"work": {"AAA", "TOKEN"}}) // the mark is removed

	w, err := newSecretWriter(cfg, "work")
	if err != nil {
		t.Fatal(err)
	}
	if !w.Protected() {
		t.Fatal("the writer does not encrypt although the namespace holds an envelope")
	}
}

// A key item that was replaced after protect must not receive new values.
func TestSecretWriterRejectsKeyOtherThanTheEnvelopes(t *testing.T) {
	old := &protecttest.Enclave{}
	ok, err := protect.EncryptionKey(old, true)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := protect.Seal(ok, "work", "TOKEN", "t")
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]string{"cred:work/TOKEN": envelope}
	stubStore(t, items)
	swapped := &protecttest.Enclave{}
	if _, err := protect.EncryptionKey(swapped, true); err != nil {
		t.Fatal(err)
	}
	stubEnclave(t, swapped)
	cfg := testConfig(map[string][]string{"work": {"TOKEN"}})
	ns := cfg.Namespaces["work"]
	ns.Protected = true
	cfg.Namespaces["work"] = ns

	_, err = newSecretWriter(cfg, "work")
	if !errors.Is(err, protect.ErrOtherKey) {
		t.Fatalf("err = %v, want ErrOtherKey", err)
	}
	if !strings.Contains(err.Error(), "work/TOKEN") {
		t.Errorf("err = %v, want it to name work/TOKEN", err)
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
