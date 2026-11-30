package protect_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/mnkd/cred/internal/protect"
	"github.com/mnkd/cred/internal/protect/protecttest"
)

// newKey returns an enclave that holds a key, and that key.
func newKey(t *testing.T) (*protecttest.Enclave, protect.Key) {
	t.Helper()
	e := &protecttest.Enclave{}
	k, err := protect.EncryptionKey(e, true)
	if err != nil {
		t.Fatal(err)
	}
	return e, k
}

func seal(t *testing.T, k protect.Key, ns, key, value string) string {
	t.Helper()
	s, err := protect.Seal(k, ns, key, value)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// edit decodes an envelope, lets f change its fields, and encodes it again.
func edit(t *testing.T, s string, f func(m map[string]any)) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, "cred-se:v1:"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	f(m)
	b, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return "cred-se:v1:" + base64.StdEncoding.EncodeToString(b)
}

// flip changes one byte of a base64 field.
func flip(t *testing.T, m map[string]any, field string, index int) {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(m[field].(string))
	if err != nil {
		t.Fatal(err)
	}
	if index < 0 {
		index += len(b)
	}
	b[index] ^= 0x01
	m[field] = base64.StdEncoding.EncodeToString(b)
}

func TestSealAndDecrypt(t *testing.T) {
	e, k := newKey(t)
	a := seal(t, k, "work", "A", "value-a")
	b := seal(t, k, "other", "B", "value-b")

	if !protect.IsEnvelope(a) {
		t.Fatalf("IsEnvelope(%q) = false", a)
	}
	if strings.Contains(a, "value-a") {
		t.Fatal("the envelope contains the value")
	}

	got, err := protect.Decrypt(e, "run x with A, B", []protect.Item{
		{Namespace: "work", Key: "A", Value: a},
		{Namespace: "other", Key: "B", Value: b},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "value-a" || got[1] != "value-b" {
		t.Errorf("Decrypt = %q", got)
	}
	if len(e.Reasons) != 1 || e.Reasons[0] != "run x with A, B" {
		t.Errorf("authenticated %q, want once with the reason", e.Reasons)
	}
}

func TestIsEnvelope(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"cred-se:v1:abc", true},
		{"cred-se:v2:abc", true}, // a later version is still protected
		{"sk-plain", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := protect.IsEnvelope(tt.value); got != tt.want {
			t.Errorf("IsEnvelope(%q) = %v, want %v", tt.value, got, tt.want)
		}
	}
}

func TestDecryptRejectsTampering(t *testing.T) {
	e, k := newKey(t)
	a := seal(t, k, "work", "A", "value-a")
	b := seal(t, k, "work", "B", "value-b")
	field := func(s, name string) any {
		var v any
		edit(t, s, func(m map[string]any) { v = m[name] })
		return v
	}

	tests := []struct {
		name      string
		namespace string
		key       string
		value     string
		wantErr   error
	}{
		{"changed ciphertext", "work", "A", edit(t, a, func(m map[string]any) { flip(t, m, "ct", 0) }), protect.ErrDecrypt},
		{"changed tag", "work", "A", edit(t, a, func(m map[string]any) { flip(t, m, "ct", -1) }), protect.ErrDecrypt},
		{"stored under another key", "work", "B", a, protect.ErrDecrypt},
		{"stored under another namespace", "other", "A", a, protect.ErrDecrypt},
		{"swapped ephemeral key", "work", "A", edit(t, a, func(m map[string]any) { m["epk"] = field(b, "epk") }), protect.ErrDecrypt},
		{"swapped salt", "work", "A", edit(t, a, func(m map[string]any) { m["salt"] = field(b, "salt") }), protect.ErrDecrypt},
		{"different key ID", "work", "A", edit(t, a, func(m map[string]any) { m["kid"] = "0000000000000000" }), protect.ErrOtherKey},
		{"unknown version", "work", "A", "cred-se:v2:" + strings.TrimPrefix(a, "cred-se:v1:"), protect.ErrUnknownVersion},
		{"not base64", "work", "A", "cred-se:v1:!!!", protect.ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := protect.Decrypt(e, "r", []protect.Item{{Namespace: tt.namespace, Key: tt.key, Value: tt.value}})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.namespace+"/"+tt.key) {
				t.Errorf("err = %v, want it to name %s/%s", err, tt.namespace, tt.key)
			}
		})
	}
}

func TestDecryptChecksFormatBeforeAuthenticating(t *testing.T) {
	e, k := newKey(t)
	a := seal(t, k, "work", "A", "value-a")
	other := edit(t, a, func(m map[string]any) { m["kid"] = "0000000000000000" })

	_, err := protect.Decrypt(e, "r", []protect.Item{
		{Namespace: "work", Key: "A", Value: a},
		{Namespace: "work", Key: "B", Value: other},
	})
	if !errors.Is(err, protect.ErrOtherKey) {
		t.Fatalf("err = %v, want ErrOtherKey", err)
	}
	if len(e.Reasons) != 0 {
		t.Errorf("authenticated %d times, want none for an envelope that cannot be opened", len(e.Reasons))
	}
}

func TestDecryptAuthenticationFails(t *testing.T) {
	e, k := newKey(t)
	a := seal(t, k, "work", "A", "value-a")
	e.AuthErr = errors.New("cancelled")

	got, err := protect.Decrypt(e, "r", []protect.Item{{Namespace: "work", Key: "A", Value: a}})
	if err == nil || got != nil {
		t.Fatalf("Decrypt = %q, %v; want an error and no values", got, err)
	}
}

func TestDecryptWithoutSecureEnclave(t *testing.T) {
	e, k := newKey(t)
	a := seal(t, k, "work", "A", "value-a")
	e.Unavailable = true

	_, err := protect.Decrypt(e, "r", []protect.Item{{Namespace: "work", Key: "A", Value: a}})
	if !errors.Is(err, protect.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestKeyItemErrors(t *testing.T) {
	tests := []struct {
		name    string
		enclave *protecttest.Enclave
		wantErr error
	}{
		{"missing", &protecttest.Enclave{}, protect.ErrKeyMissing},
		{"unreadable", &protecttest.Enclave{ItemErr: errors.New("SecItemCopyMatching: -25293")}, protect.ErrKeyUnreadable},
		{"damaged", &protecttest.Enclave{Item: []byte("not a key")}, protect.ErrKeyUnreadable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := protect.LoadKey(tt.enclave); !errors.Is(err, tt.wantErr) {
				t.Errorf("LoadKey: err = %v, want %v", err, tt.wantErr)
			}
			if _, err := protect.EncryptionKey(tt.enclave, false); !errors.Is(err, tt.wantErr) {
				t.Errorf("EncryptionKey: err = %v, want %v", err, tt.wantErr)
			}
			if tt.enclave.Created != 0 {
				t.Error("a key was created instead of reporting the error")
			}
		})
	}
}

func TestEncryptionKeyCreatesOnlyWhenAsked(t *testing.T) {
	e := &protecttest.Enclave{}
	k, err := protect.EncryptionKey(e, true)
	if err != nil {
		t.Fatal(err)
	}
	again, err := protect.EncryptionKey(e, true)
	if err != nil {
		t.Fatal(err)
	}
	if e.Created != 1 || again.ID() != k.ID() {
		t.Errorf("created %d keys, IDs %s and %s; want one key reused", e.Created, k.ID(), again.ID())
	}
}

func TestEncryptionKeyCreateFailsWhenUnreadable(t *testing.T) {
	e := &protecttest.Enclave{ItemErr: errors.New("denied")}
	if _, err := protect.EncryptionKey(e, true); !errors.Is(err, protect.ErrKeyUnreadable) {
		t.Fatalf("err = %v, want ErrKeyUnreadable", err)
	}
	if e.Created != 0 {
		t.Error("a key that cannot be read must not be replaced")
	}
}

func TestEncryptionKeyRefusesKeyWithoutPresence(t *testing.T) {
	e := &protecttest.Enclave{NoPresence: true}
	if _, err := protect.EncryptionKey(e, true); !errors.Is(err, protect.ErrNoPresence) {
		t.Fatalf("err = %v, want ErrNoPresence", err)
	}
}

func TestCheck(t *testing.T) {
	_, k := newKey(t)
	a := seal(t, k, "work", "A", "value-a")
	if err := protect.Check(k, a); err != nil {
		t.Errorf("Check(valid) = %v", err)
	}
	other := edit(t, a, func(m map[string]any) { m["kid"] = "0000000000000000" })
	if err := protect.Check(k, other); !errors.Is(err, protect.ErrOtherKey) {
		t.Errorf("Check(other key) = %v, want ErrOtherKey", err)
	}
}

func TestDecryptRejectsMoveAcrossSeparator(t *testing.T) {
	e, k := newKey(t)
	s := seal(t, k, "a|b", "c", "value")
	_, err := protect.Decrypt(e, "r", []protect.Item{{Namespace: "a", Key: "b|c", Value: s}})
	if !errors.Is(err, protect.ErrDecrypt) {
		t.Fatalf("err = %v, want ErrDecrypt", err)
	}
}

func TestConfirmKey(t *testing.T) {
	e, k := newKey(t)
	if err := protect.ConfirmKey(e, k, "protect namespace work"); err != nil {
		t.Fatal(err)
	}
	if len(e.Reasons) != 1 || e.Reasons[0] != "protect namespace work" {
		t.Errorf("authenticated %q, want once with the reason", e.Reasons)
	}

	e.ECDHErr = errors.New("needs an application password")
	if err := protect.ConfirmKey(e, k, "r"); !errors.Is(err, protect.ErrNotCredKey) {
		t.Errorf("err = %v, want ErrNotCredKey", err)
	}

	e.ECDHErr = nil
	e.AuthErr = errors.New("cancelled")
	err := protect.ConfirmKey(e, k, "r")
	if err == nil || errors.Is(err, protect.ErrNotCredKey) {
		t.Errorf("err = %v, want the authentication error, not ErrNotCredKey", err)
	}
}
