package cli

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

func (c *artifactCLI) memberCommand() *cobra.Command {
	root := &cobra.Command{Use: "member", Short: "Manage Artifact repository members"}
	root.AddCommand(
		&cobra.Command{Use: "request", Args: cobra.NoArgs, RunE: c.enroll},
		&cobra.Command{Use: "approve REQUEST DEVICE", Args: cobra.ExactArgs(2), RunE: c.admit},
		&cobra.Command{Use: "remove DEVICE", Args: cobra.ExactArgs(1), RunE: c.removeMember},
		&cobra.Command{Use: "grant-history DEVICE KEYS", Args: cobra.ExactArgs(2), RunE: c.grantHistory},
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
	return encodeJSON(cmd.OutOrStdout(), out)
}

func (c *artifactCLI) admit(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var device artifact.Digest
	if err := parseArtifactHex(device[:], args[1]); err != nil {
		return err
	}
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	var request app.ArtifactEnrollment
	if err := json.NewDecoder(io.LimitReader(f, 64<<10)).Decode(&request); err != nil {
		return err
	}
	id, err := c.app.ArtifactAdmit(cmd.Context(), loc, request.Request, device)
	return writeControlID(cmd, id, err)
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
