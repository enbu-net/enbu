package cli

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

const artifactDescriptor = "enbu.artifact.json"
const artifactRepositoryFlag = "repository"
const artifactStatusCommand = "status"
const artifactHistoryFlag = "history"

type artifactCLI struct {
	app        *app.App
	descriptor string
}

func newArtifactCommand(a *app.App, dir string) *cobra.Command {
	c := &artifactCLI{app: a}
	cmd := &cobra.Command{Use: "artifact", Short: "Manage a v2 Artifact repository"}
	cmd.PersistentFlags().StringVar(&c.descriptor, artifactRepositoryFlag, filepath.Join(dir, artifactDescriptor), "Artifact repository descriptor")
	cmd.AddCommand(c.memberCommand(), c.historyCommand(),
		&cobra.Command{Use: "init STORAGE", Args: cobra.ExactArgs(1), RunE: c.init},
		&cobra.Command{Use: artifactStatusCommand, Args: cobra.NoArgs, RunE: c.query},
		c.editCommand("add PATH", "Stage a new Artifact for push"),
		c.editCommand("push [ID PATH]", "Publish an edited Artifact from its observed versions"),
		c.editCommand("resolve ID PATH", "Publish a resolution of confirmed versions"),
		c.editCommand("rm ID", "Publish a tombstone for the observed versions"),
		c.exportCommand(),
		&cobra.Command{Use: "retry OUTBOX", Args: cobra.ExactArgs(1), RunE: c.retry},
		&cobra.Command{Use: "recover COMMIT", Args: cobra.ExactArgs(1), RunE: c.recoverCommit},
	)
	return cmd
}

func (c *artifactCLI) init(cmd *cobra.Command, args []string) error {
	f, err := os.OpenFile(c.descriptor, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		_ = f.Close()
		if !saved {
			_ = os.Remove(c.descriptor)
		}
	}()
	loc, err := c.app.ArtifactInit(cmd.Context(), args[0])
	if err != nil {
		return err
	}
	if err := json.NewEncoder(f).Encode(&loc); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	saved = true
	return writeJSON(cmd, loc)
}

func (c *artifactCLI) location() (app.ArtifactLocation, error) {
	var loc app.ArtifactLocation
	f, err := os.Open(c.descriptor)
	if err != nil {
		return loc, err
	}
	defer f.Close()
	dec := json.NewDecoder(io.LimitReader(f, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&loc); err != nil {
		return loc, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return loc, artifact.ErrInvalid
	}
	return loc, nil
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
	cmd := &cobra.Command{Use: "export ID COMMIT", Args: cobra.ExactArgs(2), RunE: c.export}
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
	if err := parseArtifactHex(version.Commit[:], args[1]); err != nil {
		return err
	}
	temp, err := os.CreateTemp("", "enbu-export-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	export := c.app.ArtifactExport
	if history, _ := cmd.Flags().GetBool(artifactHistoryFlag); history {
		export = c.app.ArtifactExportHistory
	}
	if err := export(cmd.Context(), loc, version, temp); err != nil {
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

func (c *artifactCLI) recoverCommit(cmd *cobra.Command, args []string) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	var id artifact.Digest
	if err := parseArtifactHex(id[:], args[0]); err != nil {
		return err
	}
	out, err := c.app.ArtifactRecover(cmd.Context(), loc, id)
	return artifactResult(cmd, out, err)
}
