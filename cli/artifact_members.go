package cli

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

func (c *artifactCLI) memberCommand() *cobra.Command {
	root := &cobra.Command{Use: "member", Short: "Manage Artifact repository members"}
	root.AddCommand(
		&cobra.Command{Use: "request", Short: "Print a signed request to share with an administrator", Args: appArgs(cobra.NoArgs), RunE: c.enroll},
		&cobra.Command{Use: "inspect-request REQUEST", Short: "Show the request comparison code and deadline without approving it", Args: appArgs(cobra.ExactArgs(1)), RunE: c.inspectEnrollment},
		c.approveMemberCommand(),
		&cobra.Command{Use: "remove DEVICE", Short: "Revoke a device's access to future changes", Args: appArgs(cobra.ExactArgs(1)), RunE: c.removeMember},
		&cobra.Command{Use: "grant-history DEVICE KEYS", Short: "Grant a device access to a previous key generation", Args: appArgs(cobra.ExactArgs(2)), RunE: c.grantHistory},
	)
	return root
}

func (c *artifactCLI) enroll(cmd *cobra.Command, _ []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	out, err := c.app.ArtifactEnroll(cmd.Context(), loc)
	if err != nil {
		return err
	}
	if !jsonEnabled(cmd) {
		cmd.PrintErrf("Comparison code (also verify the full device ID): %s\nExpires: %s\n", out.Review.ComparisonCode, out.Review.ExpiresAt)
	}
	return encodeJSON(cmd.OutOrStdout(), out)
}

func (c *artifactCLI) inspectEnrollment(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	request, err := readEnrollmentRequest(args[0])
	if err != nil {
		return err
	}
	review, err := c.app.InspectArtifactEnrollment(loc, request)
	if err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, review)
	}
	out := cmd.OutOrStdout()
	if review.ExpiresAt == "" {
		_, err := fmt.Fprintln(out, "Legacy request without an expiry. Ask for a fresh request if possible; always verify the full device ID independently.")
		return err
	}
	_, err = fmt.Fprintf(out, "Comparison code (also verify the full device ID): %s\nExpires: %s\n", review.ComparisonCode, review.ExpiresAt)
	return err
}

func (c *artifactCLI) approveMemberCommand() *cobra.Command {
	const scopeFlag, roleFlag = "scope", "role"
	var scope, role string
	cmd := &cobra.Command{
		Use:   "approve REQUEST DEVICE",
		Short: "Approve a request file after verifying the device ID",
		Long: "Approve a signed join request. By default, assign a workspace member role. " +
			"To grant access only to the active scope with the built-in policy, specify both --scope and --role.",
		Args: appArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.admit(cmd, args, scope, role, cmd.Flags().Changed(roleFlag))
		},
	}
	cmd.Flags().StringVar(&scope, scopeFlag, "", "Active scope ID from enbu.artifact.json")
	cmd.Flags().StringVar(&role, roleFlag, "", "Role in the specified scope: viewer or editor")
	cmd.MarkFlagsRequiredTogether(scopeFlag, roleFlag)
	return cmd
}

func (c *artifactCLI) admit(cmd *cobra.Command, args []string, scope, role string, scoped bool) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	request, err := readEnrollmentRequest(args[0])
	if err != nil {
		return err
	}
	if scoped {
		id, err := c.app.AdmitScopedArtifactRequest(cmd.Context(), loc, request, args[1], scope, role)
		return writeControlID(cmd, id, err)
	}
	id, err := c.app.AdmitArtifactRequest(cmd.Context(), loc, request, args[1])
	return writeControlID(cmd, id, err)
}

func readEnrollmentRequest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	request, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	return string(request), err
}

func (c *artifactCLI) removeMember(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var device artifact.Digest
	if err := parseArtifactHex(device[:], args[0]); err != nil {
		return err
	}
	id, err := c.app.ArtifactRemoveMember(cmd.Context(), loc, device)
	return writeControlID(cmd, id, err)
}

func writeControlID(cmd *cobra.Command, id artifact.Digest, err error) error {
	if err != nil {
		if id != (artifact.Digest{}) {
			return fmt.Errorf("control %x: %w", id, err)
		}
		return err
	}
	return writeJSON(cmd, struct {
		Control string `json:"control"`
	}{Control: hex.EncodeToString(id[:])})
}

func (c *artifactCLI) grantHistory(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var device, key artifact.Digest
	if err := parseArtifactHex(device[:], args[0]); err != nil {
		return err
	}
	if err := parseArtifactHex(key[:], args[1]); err != nil {
		return err
	}
	id, err := c.app.ArtifactGrantHistory(cmd.Context(), loc, device, key)
	return writeControlID(cmd, id, err)
}
