package cli

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

func (c *artifactCLI) historyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "Prepare and apply Artifact history retention"}
	cmd.AddCommand(
		&cobra.Command{Use: "prepare-prune", Short: "Publish the retention boundary for review", Args: appArgs(cobra.NoArgs), RunE: c.preparePrune},
		&cobra.Command{Use: "prune CONTROL", Short: "Remove obsolete history at the reviewed boundary", Args: appArgs(cobra.ExactArgs(1)), RunE: c.prune},
	)
	return cmd
}

func (c *artifactCLI) preparePrune(cmd *cobra.Command, _ []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	id, err := c.app.ArtifactPreparePrune(cmd.Context(), loc)
	return writeControlID(cmd, id, err)
}

func (c *artifactCLI) prune(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var id artifact.Digest
	if err := parseArtifactHex(id[:], args[0]); err != nil {
		return err
	}
	n, err := c.app.ArtifactPrune(cmd.Context(), loc, id)
	if err != nil {
		return err
	}
	return writeJSON(cmd, struct {
		Removed int `json:"removed"`
	}{Removed: n})
}
