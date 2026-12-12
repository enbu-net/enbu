package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func (c *artifactCLI) pullCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "pull [PATH...]", Short: "Save confirmed files without overwriting local edits", RunE: c.pull}
	cmd.Flags().BoolP(flagYes, "y", false, "Save new paths without asking")
	return cmd
}
func (c *artifactCLI) pullAll(cmd *cobra.Command, loc app.ArtifactLocation) error {
	plan, err := c.app.PreviewArtifactPull(cmd.Context(), loc)
	if err != nil {
		return err
	}
	allow, _ := cmd.Flags().GetBool(flagYes)
	if !allow && len(plan.Pending) > 0 && interactive(cmd) && !jsonEnabled(cmd) {
		allow, err = confirmOutputs(cmd, plan.Pending)
		if err != nil {
			return err
		}
	}
	written, err := c.app.ApplyArtifactPull(cmd.Context(), loc, plan, allow)
	if err != nil {
		return err
	}
	if allow {
		plan.Pending = nil
	}
	return writeJSON(cmd, map[string]any{"written": nonNil(written), "pending": nonNil(plan.Pending)})
}
