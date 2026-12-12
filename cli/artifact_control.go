package cli

import (
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

func (c *artifactCLI) controlCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "control", Short: "Review management changes"}
	cmd.AddCommand(&cobra.Command{Use: "heads", Short: "Compare current memberships, role bindings, grants and policies", Args: appArgs(cobra.NoArgs), RunE: c.heads},
		&cobra.Command{Use: "retry CONTROL", Short: "Resume the pending management publication shown in status", Args: appArgs(cobra.ExactArgs(1)), RunE: c.retryControl},
		&cobra.Command{Use: "resolve SELECTED OTHER...", Short: "Adopt the selected authority settings, keeping edits from all reviewed branches", Args: appArgs(cobra.MinimumNArgs(2)), RunE: c.resolveHeads})
	return cmd
}

func (c *artifactCLI) heads(cmd *cobra.Command, _ []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	branches, err := c.app.ArtifactBranches(cmd.Context(), loc)
	if err != nil {
		return err
	}
	return writeJSON(cmd, branches)
}

func (c *artifactCLI) resolveHeads(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	heads := make([]artifact.Digest, len(args))
	for i, raw := range args {
		if err := parseArtifactHex(heads[i][:], raw); err != nil {
			return err
		}
	}
	id, err := c.app.ArtifactResolveControl(cmd.Context(), loc, heads[0], heads)
	if err != nil {
		return err
	}
	return writeJSON(cmd, hex.EncodeToString(id[:]))
}

func (c *artifactCLI) retryControl(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	return c.app.RetryArtifactControl(cmd.Context(), loc, args[0])
}
