package cli

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"filippo.io/age"
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

const artifactDescriptor = app.ArtifactDescriptor
const artifactStatusCommand = "status"
const artifactHistoryFlag = "history"
const artifactOutboxFlag = "outbox"

type artifactCLI struct {
	app        *app.App
	dir        string
	descriptor string
}

func artifactCommands(a *app.App, dir string) []*cobra.Command {
	root := a.RepositoryDir
	if root == "" {
		root = dir
	}
	c := &artifactCLI{app: a, dir: dir, descriptor: filepath.Join(root, artifactDescriptor)}
	return []*cobra.Command{
		c.memberCommand(), c.historyCommand(), c.controlCommand(),
		{Use: "checkout ID PATH", Short: "Save one Artifact under a distinct local path", Args: appArgs(cobra.ExactArgs(2)), RunE: c.checkout},
		{Use: "sync PATH...", Short: "Send tracked edits, then save selected files", Args: appArgs(cobra.MinimumNArgs(1)), RunE: c.syncFiles},
		c.pullCommand(),
		{Use: "init STORAGE", Short: "Create a workspace at an OCI registry or S3 prefix", Args: appArgs(cobra.ExactArgs(1)), RunE: c.init},
		{Use: artifactStatusCommand, Short: "Show tracked files and current versions", Args: appArgs(cobra.NoArgs), RunE: c.query},
		c.editCommand("add PATH", "Stage a new Artifact for push"),
		c.editCommand("push [ID PATH]", "Publish an edited Artifact from its observed versions"),
		c.editCommand("resolve ID (PATH | --take COMMIT)", "Resolve the versions listed with --base using a file or one reviewed candidate"),
		c.editCommand("rm PATH|ID", "Stop tracking a file and keep its local copy"),
		c.exportCommand(),
		{Use: "retry OUTBOX", Short: "Retry an interrupted publication", Args: appArgs(cobra.ExactArgs(1)), RunE: c.retry},
		c.recoverCommand(),
	}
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
	if view.History.Warning {
		return writeJSON(cmd, view, historyWarning(view.History))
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
	cmd := &cobra.Command{Use: "export ID [COMMIT]", Short: "Write a verified version to stdout", Args: appArgs(cobra.RangeArgs(1, 2)), RunE: c.export}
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
	token, _ := cmd.Flags().GetString(artifactOutboxFlag)
	if token != "" && (history || len(args) != 1) {
		return artifact.ErrInvalid
	}
	temp, err := os.CreateTemp("", "enbu-export-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	return verifiedExport(temp, cmd.OutOrStdout(), func(dst io.Writer) error {
		switch {
		case token != "":
			return c.app.ArtifactExportLocal(cmd.Context(), loc, token, version.Artifact, dst)
		case len(args) == 1:
			return c.app.ArtifactExportView(cmd.Context(), loc, version.Artifact, dst)
		case history:
			return c.app.ArtifactExportHistory(cmd.Context(), loc, version, dst)
		default:
			return c.app.ArtifactExport(cmd.Context(), loc, version, dst)
		}
	})
}

// An export can fail after streaming its last byte, including when saving
// the local pin. Keep only ciphertext on disk and the one-use key in memory.
func verifiedExport(spool io.ReadWriteSeeker, stdout io.Writer, export func(io.Writer) error) error {
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	encrypted, err := age.Encrypt(spool, key.Recipient())
	if err != nil {
		return err
	}
	if err := export(encrypted); err != nil {
		return err
	}
	if err := encrypted.Close(); err != nil {
		return err
	}
	// Authenticate even the final chunk before releasing any plaintext.
	for _, dst := range []io.Writer{io.Discard, stdout} {
		if _, err := spool.Seek(0, io.SeekStart); err != nil {
			return err
		}
		plain, err := age.Decrypt(spool, key)
		if err != nil {
			return err
		}
		if _, err := io.Copy(dst, plain); err != nil {
			return err
		}
	}
	return nil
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
	cmd := &cobra.Command{Use: "recover COMMIT", Short: "Reapply one reviewed change from an earlier epoch", Args: appArgs(cobra.ExactArgs(1)), RunE: c.recoverCommit}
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
	return writePullResult(cmd, written, written, err)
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
	if err != nil {
		return &partialError{error: err, data: result}
	}
	return writeJSON(cmd, result)
}

func historyWarning(h app.ArtifactHistoryUsage) string {
	return fmt.Sprintf("This workspace has recorded %d of the %d file updates a key change can carry. New saves stop shortly before the limit so that an admin can still remove devices; plan to move the files to a new workspace.", h.Updates, h.Limit)
}
