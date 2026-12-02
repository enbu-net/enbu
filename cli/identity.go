package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/spf13/cobra"
)

func printIdentity(cmd *cobra.Command, info identity.PublicInfo, warning string) error {
	if jsonEnabled(cmd) {
		if warning != "" {
			return writeJSON(cmd, info, warning)
		}
		return writeJSON(cmd, info)
	}
	cmd.Printf("Backend: %s\nAlgorithm: %s\nRecipient: %s\n", info.Backend, info.Algorithm, info.Recipient)
	if info.Device != "" {
		cmd.Printf("Device: %s\n", info.Device)
	}
	if warning != "" {
		cmd.PrintErrln(warning)
	}
	return nil
}

func newIdentityCommand(version string, a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "identity", Short: "Manage this repository's local Identity"}
	cmd.AddCommand(newIdentityBridgeCommand(version, a))
	// init creates the identity; create stays as a hidden way to exercise the
	// identity backends without storage (test/identitye2e).
	cmd.AddCommand(&cobra.Command{Use: "create", Short: "Create or reuse a local Identity without registration", Args: appArgs(cobra.NoArgs), Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info, warning, err := a.CreateIdentity()
			if err != nil {
				return err
			}
			return printIdentity(cmd, info, warning)
		}})
	cmd.AddCommand(&cobra.Command{Use: "show", Short: "Show validated Identity public information", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			info, err := a.IdentityInfo()
			if err != nil {
				return err
			}
			return printIdentity(cmd, info, "")
		}})
	return cmd
}

func newDoctorCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "doctor", Short: "Diagnose identity backends, configuration, authentication, storage and workspace integrity", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			d := a.Diagnose(cmd.Context())
			if jsonEnabled(cmd) {
				return writeJSON(cmd, d)
			}
			printWSL(cmd, &d)
			printBackends(cmd, &d)
			printCredentials(cmd, &d)
			for _, check := range d.Checks {
				name := check.Name
				if check.Environment != "" {
					name += " [" + check.Environment + "]"
				}
				cmd.Printf("%s: %s — %s", name, check.Status, check.Message)
				if check.Code != "" {
					cmd.Printf(" (%s)", check.Code)
				}
				cmd.Println()
			}
			cmd.Printf("Healthy: %t\n", d.Healthy)
			return nil
		}}
}

// printWSL says, inside WSL, which Windows enbu.exe keeps the keys.
func printWSL(cmd *cobra.Command, d *app.DoctorReport) {
	if d.WSL == nil {
		return
	}
	exe := d.WSL.Exe
	if exe == "" {
		exe = "(not found)"
	}
	cmd.Println("WSL: keys are kept in Windows")
	cmd.Printf("Windows enbu: %s", exe)
	if d.WSL.Version != "" {
		cmd.Printf(" (%s)", d.WSL.Version)
	}
	cmd.Println()
	if d.WSL.Error != "" {
		cmd.Printf("Windows enbu error: %s\n", d.WSL.Error)
	}
}

// printBackends describes the hardware, the OS keyring and the fallback.
func printBackends(cmd *cobra.Command, d *app.DoctorReport) {
	cmd.Printf("Hardware: %s\nDevice: %s\nAvailable: %t\n", d.Backend, d.Device, d.Available)
	if d.Reason != "" {
		cmd.Printf("Reason: %s\n", d.Reason)
	}
	cmd.Printf("OS keyring available: %t\n", d.KeyringAvailable)
	if d.KeyringReason != "" {
		cmd.Printf("OS keyring reason: %s\n", d.KeyringReason)
	}
	if d.KeyringLocked {
		cmd.Printf("OS keyring locked: true\n")
	}
	if d.Denied {
		cmd.Printf("Hardware access denied: true\n")
	}
	cmd.Printf("Software fallback available: %t\n", d.FallbackAvailable)
	if d.FallbackReason != "" {
		cmd.Printf("Fallback: %s\n", d.FallbackReason)
	}
}

// printCredentials describes where the GitHub credentials are kept.
func printCredentials(cmd *cobra.Command, d *app.DoctorReport) {
	auth := d.GitHubCredentials
	cmd.Printf("GitHub credentials: %s (%s)\n", auth.Backend, auth.State)
	if auth.TPM != "" {
		cmd.Printf("GitHub credential TPM: %s\n", auth.TPM)
	}
	if auth.Environment {
		cmd.Println("GitHub authentication: using GITHUB_TOKEN")
	}
	if auth.Migration != "" {
		cmd.Printf("GitHub credential migration: %s\n", auth.Migration)
	}
}
