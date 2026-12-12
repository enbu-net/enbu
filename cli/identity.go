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
	// The recipient is long and nobody compares it by eye: --json has it.
	if info.Device != "" {
		cmd.Printf("Device: %s\n", info.Device)
	}
	cmd.Printf("Fingerprint: %s\nKeys kept in: %s (%s)\n", info.Fingerprint, keyStorageText(info.Backend), info.Algorithm)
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
			info, warning, err := a.CreateIdentity(cmd.Context())
			if err != nil {
				return err
			}
			return printIdentity(cmd, info, warning)
		}})
	cmd.AddCommand(&cobra.Command{Use: "show", Short: "Show validated Identity public information", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			info, err := a.IdentityInfo(cmd.Context())
			if err != nil {
				return err
			}
			return printIdentity(cmd, info, "")
		}})
	return cmd
}

func newDoctorCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "doctor", Short: "Diagnose device key storage", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			d := a.DiagnoseIdentity(cmd.Context())
			if jsonEnabled(cmd) {
				return writeJSON(cmd, d)
			}
			printWSL(cmd, &d)
			printBackends(cmd, &d)
			return nil
		}}
}

// printWSL says, inside WSL, which Windows enbu.exe keeps the keys.
func printWSL(cmd *cobra.Command, d *identity.Diagnosis) {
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

// printBackends describes, in words, where keys can be kept on this device:
// hardware, the OS keyring, and whether a new key falls back to the keyring.
func printBackends(cmd *cobra.Command, d *identity.Diagnosis) {
	hardware := "none found"
	switch {
	case d.Denied:
		hardware = "present, but this user may not use it"
	case d.Available:
		hardware = wordAvailable
	}
	if d.Device != "" {
		hardware = d.Device + ": " + hardware
	}
	if d.Reason != "" && !d.Available {
		hardware += " (" + d.Reason + ")"
	}
	cmd.Printf("Hardware key: %s\n", hardware)
	keyring := wordAvailable
	switch {
	case d.KeyringLocked:
		keyring = "locked: unlock it (log in to the desktop) and try again"
	case !d.KeyringAvailable:
		keyring = "not available"
		if d.KeyringReason != "" {
			keyring += " (" + d.KeyringReason + ")"
		}
	}
	cmd.Printf("OS keyring: %s\n", keyring)
	if d.FallbackReason != "" {
		cmd.Printf("Note: %s\n", d.FallbackReason)
	}
}

const wordAvailable = "available"

func keyStorageText(backend string) string {
	switch backend {
	case "tpm":
		return "TPM (hardware)"
	case "secure-enclave":
		return "Secure Enclave (hardware)"
	case "keyring":
		return "OS keyring (software)"
	case "windows":
		return "Windows, through enbu.exe"
	}
	return backend
}
