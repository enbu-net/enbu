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
	if !allow && len(plan.Pending) > 0 && interactive(cmd) {
		allow, err = confirmOutputs(cmd, plan.Pending)
		if err != nil {
			return err
		}
	}
	written, err := c.app.ApplyArtifactPull(cmd.Context(), loc, plan, allow)
	if allow {
		plan.Pending = nil
	}
	return writePullResult(cmd, written, map[string]any{"written": nonNil(written), "pending": nonNil(plan.Pending)}, err)
}

// A later output can fail after earlier files were installed and recorded.
func writePullResult(cmd *cobra.Command, written []string, data any, err error) error {
	if err != nil {
		if len(written) != 0 {
			return &partialError{error: err, data: data}
		}
		return err
	}
	return writeJSON(cmd, data)
}
