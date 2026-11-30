package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/mnkd/cred/internal/config"
	"github.com/mnkd/cred/internal/keyring"
	"github.com/spf13/cobra"
)

var getCmd = &cobra.Command{
	Use:   "get KEY",
	Short: "Retrieve a credential from the OS keyring",
	Long: `Retrieve a secret value from the OS keyring and print it to stdout.

The value is printed without a trailing newline, making it safe for
command substitution and piping.

A value of a protected namespace (see cred namespace protect) asks for
Touch ID or your login password first.

Examples:
  cred get OPENAI_API_KEY                                    # Print to stdout
  cred get DB_PASSWORD -n production                         # From namespace
  export OPENAI_API_KEY=$(cred get OPENAI_API_KEY)           # Shell export
  cred get OPENAI_API_KEY | pbcopy                           # Copy to clipboard (macOS)
  cred get OPENAI_API_KEY | xclip                            # Copy to clipboard (Linux)
  curl -H "Authorization: Bearer $(cred get TOKEN)" URL      # Use in curl`,
	Args: cobra.ExactArgs(1),
	// An error here is about the value, not about how the command was used.
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		key := args[0]

		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}

		ns := cfg.ActiveNamespace(namespace)

		value, err := readSecret(ns, key)
		if err != nil {
			if errors.Is(err, keyring.ErrNotFound) {
				return fmt.Errorf("credential %q not found in namespace %q", key, ns)
			}
			return fmt.Errorf("failed to retrieve %s: %w", key, err)
		}

		// No trailing newline (safe for $() substitution)
		fmt.Fprint(os.Stdout, value)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(getCmd)
}
