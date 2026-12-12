package cli

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/spf13/cobra"
)

// folderPaths turns paths given on the command line, relative to the working
// folder dir (the process's own when empty), into environment paths:
// slash-separated and relative to the workspace folder, which they must be
// inside.
func folderPaths(a *app.App, dir string, args []string) ([]string, error) {
	folder := a.RepositoryDir
	if folder == "" {
		folder = "."
	}
	// Both sides are spelled the same way, so a folder reached through a
	// symbolic link (macOS /var is /private/var) is still the workspace. The
	// file itself is not resolved: a link out of the folder stays outside.
	root := fsutil.Canonical(folder)
	out := make([]string, 0, len(args))
	for _, local := range args {
		if !filepath.IsAbs(local) {
			local = filepath.Join(dir, local)
		}
		abs, err := filepath.Abs(local)
		if err != nil {
			return nil, err
		}
		abs = filepath.Join(fsutil.Canonical(filepath.Dir(abs)), filepath.Base(abs))
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil, invalidArgument("a path is outside the workspace folder "+root+": give paths inside it", nil)
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out, nil
}

func confirmOutputs(cmd *cobra.Command, pending []string) (bool, error) {
	cmd.PrintErrln("This workspace has files this computer has not saved before:")
	for _, p := range pending {
		cmd.PrintErrf("  %s\n", p)
	}
	cmd.PrintErrln("Save them only if you expect these files from your team.")
	return confirm(cmd, "Save these files in this folder?")
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}
