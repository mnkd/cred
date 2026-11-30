package cmd

import (
	"bytes"
	"errors"
	"testing"

	"github.com/mnkd/cred/internal/protect"
)

func TestReportSecureEnclave(t *testing.T) {
	tests := []struct {
		name      string
		available bool
		keyErr    error
		protected bool
		want      string
		wantIssue bool
	}{
		{
			name:      "key readable",
			available: true,
			protected: true,
			want:      "Checking Secure Enclave...\n  ✓ Secure Enclave: available\n  ✓ Key: readable\n",
		},
		{
			name:      "not available and nothing protected is not an issue",
			available: false,
			keyErr:    protect.ErrUnavailable,
			want:      "Checking Secure Enclave...\n  - Secure Enclave: not available on this Mac\n",
		},
		{
			name:      "not available with protected namespaces",
			available: false,
			keyErr:    protect.ErrUnavailable,
			protected: true,
			want:      "Checking Secure Enclave...\n  ✗ Secure Enclave: not available on this Mac, but protected values exist\n",
			wantIssue: true,
		},
		{
			name:      "nothing protected, so the key is not checked",
			available: true,
			keyErr:    protect.ErrUnavailable,
			want:      "Checking Secure Enclave...\n  ✓ Secure Enclave: available\n  - Key: not checked (no namespace is protected)\n",
		},
		{
			name:      "key missing with protected namespaces",
			available: true,
			keyErr:    protect.ErrKeyMissing,
			protected: true,
			want:      "Checking Secure Enclave...\n  ✓ Secure Enclave: available\n  ✗ Key: " + protect.ErrKeyMissing.Error() + "\n",
			wantIssue: true,
		},
		{
			name:      "key unreadable",
			available: true,
			keyErr:    errors.New("cannot be read"),
			protected: true,
			want:      "Checking Secure Enclave...\n  ✓ Secure Enclave: available\n  ✗ Key: cannot be read\n",
			wantIssue: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			issue := reportSecureEnclave(&buf, tt.available, tt.keyErr, tt.protected)
			if got := buf.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if issue != tt.wantIssue {
				t.Errorf("issue = %v, want %v", issue, tt.wantIssue)
			}
		})
	}
}
