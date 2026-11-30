package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/mnkd/cred/internal/config"
	"github.com/mnkd/cred/internal/keyring"
	"github.com/spf13/cobra"
)

var nsCmd = &cobra.Command{
	Use:     "namespace",
	Aliases: []string{"ns"},
	Short:   "Manage namespaces",
}

var nsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all namespaces",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		active := cfg.ActiveNamespace("")

		for name, ns := range cfg.Namespaces {
			marker := "  "
			if name == active {
				marker = "* "
			}
			desc := ""
			if ns.Description != "" {
				desc = " - " + ns.Description
			}
			protected := ""
			if ns.Protected {
				protected = ", protected"
			}
			fmt.Fprintf(os.Stdout, "%s%s (%d keys%s)%s\n", marker, name, len(ns.Keys), protected, desc)
		}
		return nil
	},
}

var nsCreateCmd = &cobra.Command{
	Use:   "create NAME",
	Short: "Create a new namespace",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if _, exists := cfg.Namespaces[name]; exists {
			return fmt.Errorf("namespace %q already exists", name)
		}
		cfg.EnsureNamespace(name)
		desc, _ := cmd.Flags().GetString("description")
		if desc != "" {
			ns := cfg.Namespaces[name]
			ns.Description = desc
			cfg.Namespaces[name] = ns
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "✓ Created namespace %q\n", name)
		return nil
	},
}

var nsDefaultCmd = &cobra.Command{
	Use:   "default [NAME]",
	Short: "Get or set the default namespace",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if len(args) == 0 {
			fmt.Println(cfg.ActiveNamespace(""))
			return nil
		}
		name := args[0]
		if _, exists := cfg.Namespaces[name]; !exists {
			return fmt.Errorf("namespace %q does not exist", name)
		}
		cfg.Default = name
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "✓ Default namespace set to %q\n", name)
		return nil
	},
}

var nsProtectCmd = &cobra.Command{
	Use:   "protect NAME",
	Short: "Encrypt a namespace's values with the Secure Enclave",
	Long: `Encrypt every value of a namespace with a Secure Enclave key, so that
reading them needs Touch ID or your login password. New values of the
namespace are encrypted too.

The first run creates the key. It asks once, to confirm the key before any
value is encrypted with it; cred get and cred run then ask once per
invocation. Running it again after an interruption skips values that are
already encrypted.

Protection cannot be turned off. To stop protecting a namespace, delete it,
create it again, and register its values again.

Requires a Mac with a Secure Enclave and a signed build of cred.

Examples:
  cred ns protect work`,
	Args: cobra.ExactArgs(1),
	// An error here is about the key or the values, not about usage.
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		name := args[0]
		encrypted, skipped, err := protectNamespace(cfg, name, os.Stderr)
		if err != nil {
			return err
		}
		if err := cfg.Save(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "✓ Protected namespace %q: %d encrypted", name, encrypted)
		if skipped > 0 {
			fmt.Fprintf(os.Stderr, ", %d already encrypted", skipped)
		}
		fmt.Fprintln(os.Stderr)
		return nil
	},
}

var nsForce bool

var nsDeleteCmd = &cobra.Command{
	Use:   "delete NAME",
	Short: "Delete a namespace and all its credentials",
	Long: `Delete a namespace, removing all its credentials from the keyring
and metadata from config.

Examples:
  cred ns delete work
  cred ns delete staging --force    # Skip confirmation`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := args[0]

		cfg, err := config.Load()
		if err != nil {
			return err
		}

		// Prevent deletion of the default namespace
		if name == cfg.ActiveNamespace("") {
			return fmt.Errorf("cannot delete the default namespace %q", name)
		}

		nsConfig, exists := cfg.Namespaces[name]
		if !exists {
			return fmt.Errorf("namespace %q does not exist", name)
		}

		// Confirmation prompt
		if !nsForce {
			fmt.Fprintf(os.Stderr, "Delete namespace %q and its %d credential(s)? [y/N] ", name, len(nsConfig.Keys))
			scanner := bufio.NewScanner(os.Stdin)
			if scanner.Scan() {
				answer := strings.TrimSpace(strings.ToLower(scanner.Text()))
				if answer != "y" && answer != "yes" {
					fmt.Fprintln(os.Stderr, "Cancelled")
					return nil
				}
			}
		}

		// Delete entries from keyring
		service := keyring.ServiceName(name)
		for key := range nsConfig.Keys {
			if err := keyring.Delete(service, key); err != nil {
				fmt.Fprintf(os.Stderr, "⚠ Failed to delete %s from keyring: %v\n", key, err)
			}
		}

		// Delete namespace from config file
		delete(cfg.Namespaces, name)
		if err := cfg.Save(); err != nil {
			return err
		}

		fmt.Fprintf(os.Stderr, "✓ Deleted namespace %q\n", name)
		return nil
	},
}

func init() {
	nsCreateCmd.Flags().StringP("description", "d", "", "namespace description")
	nsDeleteCmd.Flags().BoolVar(&nsForce, "force", false, "skip confirmation prompt")
	nsCmd.AddCommand(nsListCmd)
	nsCmd.AddCommand(nsCreateCmd)
	nsCmd.AddCommand(nsDefaultCmd)
	nsCmd.AddCommand(nsDeleteCmd)
	nsCmd.AddCommand(nsProtectCmd)
	rootCmd.AddCommand(nsCmd)
}
