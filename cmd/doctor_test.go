package cmd

import (
	"bytes"
	"testing"
)

func TestReportSecureEnclave(t *testing.T) {
	tests := []struct {
		name      string
		available bool
		want      string
	}{
		{
			name:      "available",
			available: true,
			want:      "Checking Secure Enclave...\n  ✓ Secure Enclave: available\n",
		},
		{
			name:      "not available is not an error",
			available: false,
			want:      "Checking Secure Enclave...\n  - Secure Enclave: not available on this Mac\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			reportSecureEnclave(&buf, tt.available)
			if got := buf.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
