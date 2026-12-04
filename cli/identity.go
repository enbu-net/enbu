package cli

import (
	"slices"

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
				name := string(check.Name)
				if check.Environment != "" {
					name += " [" + check.Environment + "]"
				}
				cmd.Printf("%s: %s — %s\n", name, check.Status, check.Message)
			}
			warned := slices.ContainsFunc(d.Checks, func(c app.DiagnosticCheck) bool { return c.Status == app.CheckWarn })
			if d.Healthy && !warned {
				cmd.Println("✓ Everything works.")
			} else {
				cmd.Println("Something needs attention: see above. 'enbu doctor --json' has the details for a bug report.")
			}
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

// printBackends describes, in words, where keys can be kept on this device:
// hardware, the OS keyring, and whether a new key falls back to the keyring.
func printBackends(cmd *cobra.Command, d *app.DoctorReport) {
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

// wordAvailable is a store that works.
const wordAvailable = "available"

// keyStorageText names where an identity's keys are kept.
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

// credentialStateText says what a credential store's state means.
var credentialStateText = map[string]string{
	"keyring_locked":         "the OS keyring is locked: unlock it and try again",
	"keyring_missing":        "not signed in",
	"tpm_absent":             "no TPM",
	"tpm_unsupported":        "the TPM cannot keep it",
	"bridge_unavailable":     "the Windows enbu.exe did not answer",
	"configuration_conflict": "ENBU_AUTH_BACKEND conflicts with what is saved",
	"invalid_configuration":  "ENBU_AUTH_BACKEND has an unknown value",
	"unavailable":            "cannot be read: 'enbu auth reset --yes' starts over",
}

// printCredentials describes where the GitHub sign-in is kept.
func printCredentials(cmd *cobra.Command, d *app.DoctorReport) {
	auth := d.GitHubCredentials
	where := keyStorageText(auth.Backend)
	switch {
	case auth.Environment:
		cmd.Println("GitHub sign-in: using GITHUB_TOKEN")
	case auth.SignedIn:
		cmd.Printf("GitHub sign-in: saved in %s\n", where)
	case credentialStateText[auth.State] != "":
		state := credentialStateText[auth.State]
		if auth.Reason != "" {
			state += " (" + auth.Reason + ")"
		}
		cmd.Printf("GitHub sign-in: %s, kept in %s\n", state, where)
	default:
		cmd.Printf("GitHub sign-in: not signed in, would be kept in %s\n", where)
	}
}
