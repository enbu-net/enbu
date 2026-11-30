package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// readEnvironmentFile reads the file at local for add --file, at most one byte
// more than an environment holds so the app refuses it with file_too_large.
func readEnvironmentFile(local string) ([]byte, error) {
	f, err := os.Open(local)
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("reading %s", local), err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("reading %s", local), err)
	}
	if !info.Mode().IsRegular() {
		return nil, invalidArgument(fmt.Sprintf("%s is not a regular file", local), nil)
	}
	data, err := io.ReadAll(io.LimitReader(f, app.MaxFileBytes+1))
	if err != nil {
		return nil, invalidArgument(fmt.Sprintf("reading %s", local), err)
	}
	return data, nil
}

// environmentFilePath is where a pull writes the file added from local: its
// path inside the workspace's folder, unless as names one.
func environmentFilePath(a *app.App, local, as string) (string, error) {
	if as != "" {
		return filepath.ToSlash(as), nil
	}
	folder := a.RepositoryDir
	if folder == "" {
		folder = "."
	}
	root, err := filepath.Abs(folder)
	if err != nil {
		return "", err
	}
	abs, err := filepath.Abs(local)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", invalidArgument(fmt.Sprintf("%s is outside the workspace folder; pass --as to choose where a pull saves it", local), nil)
	}
	return filepath.ToSlash(rel), nil
}

// confirmPendingFiles asks on a terminal whether a pull may save files at
// paths this device has not written before, and pulls again to save the ones
// agreed to. Without a terminal it leaves them for pull --yes.
func confirmPendingFiles(cmd *cobra.Command, a *app.App, env string, replace bool, written *app.WrittenFile) (*app.WrittenFile, error) {
	pending := written.Files.Pending
	if len(pending) == 0 || !interactive(cmd) {
		return written, nil
	}
	cmd.PrintErrln("This environment has files this computer has not saved before:")
	for _, p := range pending {
		cmd.PrintErrf("  %s\n", p)
	}
	cmd.PrintErrln("Save them only if you expect these files from your team.")
	ok, err := confirm(cmd, "Save these files in this folder?")
	if err != nil || !ok {
		return written, err
	}
	again, err := a.PullToFolder(cmd.Context(), env, app.PullOptions{Replace: replace, Confirm: pending})
	if err != nil {
		return nil, err
	}
	// The first pull already removed the files the environment dropped; the
	// second finds nothing left to remove.
	again.Files.Removed = append(slices.Clone(written.Files.Removed), again.Files.Removed...)
	return again, nil
}
