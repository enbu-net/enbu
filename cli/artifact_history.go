package cli

import (
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

func (c *artifactCLI) historyCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "history", Short: "List retained versions and manage Artifact history retention"}
	cmd.AddCommand(
		&cobra.Command{Use: "list ID", Short: "List readable version metadata for one Artifact", Args: appArgs(cobra.ExactArgs(1)), RunE: c.listHistory},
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

func (c *artifactCLI) listHistory(cmd *cobra.Command, args []string) error {
	var id artifact.ID
	if err := parseArtifactHex(id[:], args[0]); err != nil {
		return invalidArgument("ID must be the file ID shown by enbu status (lowercase hexadecimal)", err)
	}
	loc, err := c.location()
	if err != nil {
		return err
	}
	result, err := c.app.ArtifactHistory(cmd.Context(), loc, id)
	if err != nil {
		return err
	}
	return writeJSON(cmd, result)
}
