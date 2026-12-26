//go:build enbu_next_candidate

package cli

import (
	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// NewNextCandidateWorkspaceCommand is deliberately not in subcommands()
// or main. An experimental runtime must explicitly construct this root
// with a verified candidate workspace. No locators or keys on argv.
func NewNextCandidateWorkspaceCommand(w *app.NextCandidateWorkspace) *cobra.Command {
	root := &cobra.Command{Use: "enbu-next-candidate", SilenceErrors: true, SilenceUsage: true}
	root.AddCommand(&cobra.Command{Use: "status", Args: appArgs(cobra.NoArgs), RunE: func(cmd *cobra.Command, _ []string) error {
		v, err := w.Status(cmd.Context())
		if err != nil {
			return err
		}
		return writeJSON(cmd, v)
	}})
	return root
}
