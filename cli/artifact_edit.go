package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/spf13/cobra"
)

const artifactAddCommand = "add"
const artifactRemoveCommand = "rm"
const artifactPushCommand = "push"
const artifactResolveCommand = "resolve"
const artifactBaseFlag = "base"

type artifactEdit struct {
	mode  string
	name  string
	media string
	base  []string
	take  []string
}

func (c *artifactCLI) editCommand(use, description string) *cobra.Command {
	var opts artifactEdit
	name, _, _ := strings.Cut(use, " ")
	cmd := &cobra.Command{
		Use: use, Short: description, Args: appArgs(opts.validateArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return c.edit(cmd, args, &opts) },
	}
	if name == artifactResolveCommand {
		cmd.Flags().StringArrayVar(&opts.take, "take", nil, "Keep one reviewed Commit, including its metadata or deletion")
	}
	if name != artifactAddCommand {
		cmd.Flags().StringSliceVar(&opts.base, artifactBaseFlag, nil, "Observed Commit digests, one per candidate")
	}
	if name != artifactRemoveCommand {
		cmd.Flags().StringVar(&opts.mode, "merge-mode", "", "Artifact merge mode")
		cmd.Flags().StringVar(&opts.name, "name", "", "Artifact name")
		cmd.Flags().StringVar(&opts.media, "media-type", "", "Artifact media type")
	}
	return cmd
}

func (o *artifactEdit) validateArgs(cmd *cobra.Command, args []string) error {
	if slices.Contains(args, "") {
		return artifact.ErrInvalid
	}
	switch cmd.Name() {
	case artifactPushCommand:
		if len(args) == 0 && !cmd.Flags().Changed(artifactBaseFlag) {
			return nil
		}
		return cobra.ExactArgs(2)(cmd, args)
	case artifactResolveCommand:
		if len(o.take) == 0 {
			return cobra.ExactArgs(2)(cmd, args)
		}
		if len(o.take) != 1 || o.take[0] == "" || o.mode != "" || o.name != "" || o.media != "" {
			return artifact.ErrInvalid
		}
	}
	return cobra.ExactArgs(1)(cmd, args)
}

func (c *artifactCLI) edit(cmd *cobra.Command, args []string, opts *artifactEdit) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	if cmd.Name() == artifactPushCommand && len(args) == 0 {
		out, err := c.app.ArtifactPush(cmd.Context(), loc)
		return artifactResult(cmd, out, err)
	}
	if len(opts.take) == 1 {
		return c.app.ResolveArtifactCandidate(cmd.Context(), loc, args[0], opts.take[0], opts.base)
	}
	if cmd.Name() == artifactRemoveCommand && !cmd.Flags().Changed(artifactBaseFlag) {
		paths, err := folderPaths(c.app, c.dir, args)
		if err != nil {
			return err
		}
		result, err := c.app.ArtifactRemove(cmd.Context(), loc, paths[0])
		return artifactResult(cmd, result, err)
	}
	in, path, err := opts.input(cmd.Name(), args)
	if err != nil {
		return err
	}
	if cmd.Name() == artifactAddCommand {
		paths, err := folderPaths(c.app, c.dir, []string{path})
		if err != nil {
			return err
		}
		file, err := c.app.ArtifactTrack(cmd.Context(), loc, paths[0], in.Metadata)
		if err != nil {
			return err
		}
		return writeJSON(cmd, file)
	}
	if cmd.Name() != artifactRemoveCommand {
		if !filepath.IsAbs(path) {
			path = filepath.Join(c.dir, path)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		in.Source = f
	}
	result, err := c.app.ArtifactApply(cmd.Context(), loc, []app.ArtifactInput{in})
	return artifactResult(cmd, result, err)
}

func (o *artifactEdit) input(command string, args []string) (app.ArtifactInput, string, error) {
	var in app.ArtifactInput
	path := args[len(args)-1]
	if command != artifactAddCommand {
		var err error
		in, err = app.ObservedEdit(args[0], o.base, command == artifactResolveCommand || command == artifactRemoveCommand && len(o.base) > 1)
		if err != nil {
			return in, "", err
		}
	}
	if command == artifactRemoveCommand {
		return in, "", nil
	}
	in.Metadata = artifact.Metadata{Name: o.name, Mode: o.mode, MediaType: o.media}
	return in, path, nil
}
