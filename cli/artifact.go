package cli

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

const artifactDescriptor = app.ArtifactDescriptor
const artifactRepositoryFlag = "repository"
const artifactStatusCommand = "status"
const artifactHistoryFlag = "history"
const artifactOutboxFlag = "outbox"

type artifactCLI struct {
	app        *app.App
	dir        string
	descriptor string
}

func newArtifactCommand(a *app.App, dir string) *cobra.Command {
	c := &artifactCLI{app: a, dir: dir}
	if a.RepositoryDir != "" {
		dir = a.RepositoryDir
	}
	cmd := &cobra.Command{Use: "artifact", Short: "Manage a v2 Artifact repository"}
	cmd.PersistentFlags().StringVar(&c.descriptor, artifactRepositoryFlag, filepath.Join(dir, artifactDescriptor), "Artifact repository descriptor")
	cmd.AddCommand(c.memberCommand(), c.historyCommand(), c.controlCommand(),
		&cobra.Command{Use: "checkout ID PATH", Short: "Save one Artifact under a distinct local path", Args: cobra.ExactArgs(2), RunE: c.checkout},
		&cobra.Command{Use: "sync PATH...", Short: "Send tracked edits, then save selected files", Args: cobra.MinimumNArgs(1), RunE: c.syncFiles},
		c.pullCommand(),
		&cobra.Command{Use: "init STORAGE", Args: cobra.ExactArgs(1), RunE: c.init},
		&cobra.Command{Use: artifactStatusCommand, Args: cobra.NoArgs, RunE: c.query},
		c.editCommand("add PATH", "Stage a new Artifact for push"),
		c.editCommand("push [ID PATH]", "Publish an edited Artifact from its observed versions"),
		c.editCommand("resolve ID (PATH | --take COMMIT)", "Resolve the versions listed with --base using a file or one reviewed candidate"),
		c.editCommand("rm PATH|ID", "Stop tracking a file and keep its local copy"),
		c.exportCommand(),
		&cobra.Command{Use: "retry OUTBOX", Args: cobra.ExactArgs(1), RunE: c.retry},
		c.recoverCommand(),
	)
	return cmd
}

func (c *artifactCLI) init(cmd *cobra.Command, args []string) error {
	loc, err := c.app.InitArtifactRepository(cmd.Context(), c.descriptor, args[0])
	if err != nil {
		return err
	}
	return writeJSON(cmd, loc)
}

func (c *artifactCLI) location() (app.ArtifactLocation, error) {
	return app.ReadArtifactLocation(c.descriptor)
}

func (c *artifactCLI) query(cmd *cobra.Command, _ []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	view, err := c.app.ArtifactQuery(cmd.Context(), loc)
	if err != nil {
		return err
	}
	return writeJSON(cmd, view)
}

func (c *artifactCLI) retry(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	result, err := c.app.ArtifactRetry(cmd.Context(), loc, args[0])
	return artifactResult(cmd, result, err)
}

func (c *artifactCLI) exportCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "export ID [COMMIT]", Args: cobra.RangeArgs(1, 2), RunE: c.export}
	cmd.Flags().String(artifactOutboxFlag, "", "Read a staged edit on this device without contacting storage")
	cmd.Flags().Bool(artifactHistoryFlag, false, "Read the Commit using its historical epoch")
	return cmd
}

func (c *artifactCLI) export(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var version artifact.Version
	if err := parseArtifactHex(version.Artifact[:], args[0]); err != nil {
		return err
	}
	history, _ := cmd.Flags().GetBool(artifactHistoryFlag)
	if len(args) == 2 {
		if err := parseArtifactHex(version.Commit[:], args[1]); err != nil {
			return err
		}
	} else if history {
		return artifact.ErrInvalid
	}
	temp, err := os.CreateTemp("", "enbu-export-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	export := c.app.ArtifactExport
	if history {
		export = c.app.ArtifactExportHistory
	}
	if token, _ := cmd.Flags().GetString(artifactOutboxFlag); token != "" {
		if history || len(args) != 1 {
			return artifact.ErrInvalid
		}
		err = c.app.ArtifactExportLocal(cmd.Context(), loc, token, version.Artifact, temp)
	} else if len(args) == 1 {
		err = c.app.ArtifactExportView(cmd.Context(), loc, version.Artifact, temp)
	} else {
		err = export(cmd.Context(), loc, version, temp)
	}
	if err != nil {
		return err
	}
	if _, err := temp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = io.Copy(cmd.OutOrStdout(), temp)
	return err
}

func parseArtifactHex(out []byte, text string) error {
	if len(text) != len(out)*2 {
		return artifact.ErrInvalid
	}
	if _, err := hex.Decode(out, []byte(text)); err != nil {
		return fmt.Errorf("%w: %w", artifact.ErrInvalid, err)
	}
	if hex.EncodeToString(out) != text {
		return artifact.ErrInvalid
	}
	return nil
}

func artifactResult(cmd *cobra.Command, out app.ArtifactApplyResult, err error) error {
	if err != nil {
		if out.Commit != "" {
			return fmt.Errorf("outbox %s, commit %s: %w", out.Outbox, out.Commit, err)
		}
		return err
	}
	return writeJSON(cmd, out)
}

const artifactPreviewFlag = "preview"

func (c *artifactCLI) recoverCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "recover COMMIT", Short: "Reapply one reviewed change from an earlier epoch", Args: cobra.ExactArgs(1), RunE: c.recoverCommit}
	cmd.Flags().Bool(artifactPreviewFlag, false, "Verify the complete edit and list its effects without publishing")
	return cmd
}

func (c *artifactCLI) recoverCommit(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var id artifact.Digest
	if err := parseArtifactHex(id[:], args[0]); err != nil {
		return err
	}
	if preview, _ := cmd.Flags().GetBool(artifactPreviewFlag); preview {
		plan, err := c.app.PreviewArtifactRecovery(cmd.Context(), loc, id)
		if err != nil {
			return err
		}
		return writeJSON(cmd, plan)
	}
	out, err := c.app.ArtifactRecover(cmd.Context(), loc, id)
	return artifactResult(cmd, out, err)
}

func (c *artifactCLI) pull(cmd *cobra.Command, paths []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return c.pullAll(cmd, loc)
	}
	paths, err = folderPaths(c.app, c.dir, paths)
	if err != nil {
		return err
	}
	written, err := c.app.ArtifactPull(cmd.Context(), loc, paths)
	if err != nil {
		return err
	}
	return writeJSON(cmd, written)
}

func (c *artifactCLI) checkout(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var id artifact.ID
	if err := parseArtifactHex(id[:], args[0]); err != nil {
		return err
	}
	paths, err := folderPaths(c.app, c.dir, args[1:])
	if err != nil {
		return err
	}
	return c.app.ArtifactCheckout(cmd.Context(), loc, id, paths[0])
}

func (c *artifactCLI) syncFiles(cmd *cobra.Command, paths []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	paths, err = folderPaths(c.app, c.dir, paths)
	if err != nil {
		return err
	}
	result, err := c.app.ArtifactSync(cmd.Context(), loc, paths)
	if writeErr := writeJSON(cmd, result); writeErr != nil {
		return errors.Join(err, writeErr)
	}
	return err
}

func artifactRootCommands(version string, a *app.App, root *cobra.Command, p Process) []*cobra.Command {
	group := newArtifactCommand(a, p.Dir)
	direct := group.Commands()
	group.RemoveCommand(direct...)
	return append(direct, newArtifactRunCommand(a, p), newAuthCommand(a), newIdentityCommand(version, a), newRPCCommand(version, a), newCompletionCommand(root), newArtifactCommand(a, p.Dir))
}
func inArtifactProject(a *app.App) bool {
	if a.RepositoryDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(a.RepositoryDir, artifactDescriptor))
	return err == nil
}
