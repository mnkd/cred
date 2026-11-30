//go:build darwin

package cmd

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/mnkd/cred/internal/protect"
	"github.com/mnkd/cred/internal/protect/protecttest"
)

// protectedStore returns a stand-in with a key, and a keychain where the
// given entries ("<namespace>/<key>" to value) are encrypted.
func protectedStore(t *testing.T, plain, protected map[string]string) *protecttest.Enclave {
	t.Helper()
	e := &protecttest.Enclave{}
	k, err := protect.EncryptionKey(e, true)
	if err != nil {
		t.Fatal(err)
	}
	items := map[string]string{}
	for id, v := range plain {
		items["cred:"+id] = v
	}
	for id, v := range protected {
		ns, key, _ := strings.Cut(id, "/")
		if items["cred:"+id], err = protect.Seal(k, ns, key, v); err != nil {
			t.Fatal(err)
		}
	}
	stubStore(t, items)
	stubEnclave(t, e)
	return e
}

func TestBuildRunEnv_DecryptsWithOneAuthentication(t *testing.T) {
	e := protectedStore(t,
		map[string]string{"work/PLAIN": "plain-value"},
		map[string]string{"work/A": "secret-a", "work/B": "secret-b", "other/C": "secret-c"},
	)

	got, err := buildRunEnv(runEnvInput{
		Environ:           []string{"FROM_REF=cred://other/C"},
		Command:           "/usr/local/bin/npx",
		Namespace:         "work",
		NamespaceKeys:     []string{"A", "B", "PLAIN"},
		NamespaceExplicit: true,
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	m := envMap(got.Environ)
	want := map[string]string{"A": "secret-a", "B": "secret-b", "PLAIN": "plain-value", "FROM_REF": "secret-c"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	for _, v := range want {
		if !slices.Contains(got.Secrets, v) {
			t.Errorf("secrets for masking lack %q", v)
		}
	}
	for _, s := range got.Secrets {
		if protect.IsEnvelope(s) {
			t.Errorf("secrets for masking hold an envelope instead of the value")
		}
	}
	if len(e.Reasons) != 1 || e.Reasons[0] != "run npx with C, A, B" {
		t.Errorf("authenticated %q, want once for run npx with C, A, B (the order of the environment)", e.Reasons)
	}
}

func TestBuildRunEnv_PlainValuesDoNotAuthenticate(t *testing.T) {
	e := protectedStore(t, map[string]string{"work/PLAIN": "plain-value"}, nil)

	if _, err := buildRunEnv(runEnvInput{
		Command: "x", Namespace: "work", NamespaceKeys: []string{"PLAIN"}, NamespaceExplicit: true,
	}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(e.Reasons) != 0 {
		t.Errorf("authenticated %d times for plain values", len(e.Reasons))
	}
}

func TestBuildRunEnv_AuthenticationFailsStartsNothing(t *testing.T) {
	e := protectedStore(t, nil, map[string]string{"work/A": "secret-a"})
	e.AuthErr = errors.New("cancelled")

	var out strings.Builder
	got, err := buildRunEnv(runEnvInput{
		Command: "x", Namespace: "work", NamespaceKeys: []string{"A"}, NamespaceExplicit: true,
	}, &out)
	if err == nil {
		t.Fatal("want an error")
	}
	if got.Environ != nil {
		t.Error("an environment was returned")
	}
	if strings.Contains(out.String(), "Injected") {
		t.Errorf("reported injection although the command does not start: %q", out.String())
	}
}

func TestRunReason(t *testing.T) {
	tests := []struct {
		command string
		keys    []string
		want    string
	}{
		{"npx", []string{"A"}, "run npx with A"},
		{"/usr/bin/env", []string{"A", "B", "C"}, "run env with A, B, C"},
		{"npx", []string{"A", "B", "C", "D", "E"}, "run npx with A, B, C and 2 more"},
	}
	for _, tt := range tests {
		if got := runReason(tt.command, tt.keys); got != tt.want {
			t.Errorf("runReason(%q, %q) = %q, want %q", tt.command, tt.keys, got, tt.want)
		}
	}
}

func TestReadSecret(t *testing.T) {
	e := protectedStore(t, map[string]string{"work/PLAIN": "plain-value"}, map[string]string{"work/A": "secret-a"})

	got, err := readSecret("work", "A")
	if err != nil || got != "secret-a" {
		t.Fatalf("readSecret = %q, %v", got, err)
	}
	if len(e.Reasons) != 1 || e.Reasons[0] != "read work/A" {
		t.Errorf("authenticated %q, want once for read work/A", e.Reasons)
	}

	if got, err := readSecret("work", "PLAIN"); err != nil || got != "plain-value" {
		t.Fatalf("readSecret(PLAIN) = %q, %v", got, err)
	}
	if len(e.Reasons) != 1 {
		t.Error("a plain value asked the user")
	}
}
