package cli

import (
	"bytes"
	"crypto/rand"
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

type artifactEdit struct {
	mode  string
	name  string
	media string
	base  []string
}

func (c *artifactCLI) editCommand(use, description string) *cobra.Command {
	var opts artifactEdit
	name, _, _ := strings.Cut(use, " ")
	argc := 2
	if name == artifactAddCommand || name == artifactRemoveCommand {
		argc = 1
	}
	cmd := &cobra.Command{
		Use: use, Short: description, Args: cobra.ExactArgs(argc),
		RunE: func(cmd *cobra.Command, args []string) error { return c.edit(cmd, args, &opts) },
	}
	if name == artifactPushCommand {
		cmd.Args = cobra.MatchAll(cobra.RangeArgs(0, 2), func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				return artifact.ErrInvalid
			}
			return nil
		})
	}
	if name != artifactAddCommand {
		cmd.Flags().StringSliceVar(&opts.base, "base", nil, "Observed Commit digests, one per candidate")
	}
	if name != artifactRemoveCommand {
		cmd.Flags().StringVar(&opts.mode, "merge-mode", "", "Artifact merge mode")
		cmd.Flags().StringVar(&opts.name, "name", "", "Artifact name")
		cmd.Flags().StringVar(&opts.media, "media-type", "", "Artifact media type")
	}
	return cmd
}

func (c *artifactCLI) edit(cmd *cobra.Command, args []string, opts *artifactEdit) error {
	loc, err := c.location()
	if err != nil {
		return err
	}
	if cmd.Name() == artifactPushCommand && len(args) == 0 {
		return c.flush(cmd, loc)
	}
	in, path, err := opts.input(cmd.Name(), args)
	if err != nil {
		return err
	}
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		in.Source = f
	}
	apply := c.app.ArtifactApply
	if cmd.Name() == artifactAddCommand {
		apply = c.app.ArtifactQueue
	}
	result, err := apply(cmd.Context(), loc, []app.ArtifactInput{in})
	return artifactResult(cmd, result, err)
}

func (o *artifactEdit) input(command string, args []string) (app.ArtifactInput, string, error) {
	var in app.ArtifactInput
	path := args[len(args)-1]
	if command == artifactAddCommand {
		rand.Read(in.ID[:])
	} else {
		if err := parseArtifactHex(in.ID[:], args[0]); err != nil {
			return in, "", err
		}
		if len(o.base) == 0 {
			return in, "", artifact.ErrDependency
		}
		for _, id := range o.base {
			v := artifact.Version{Artifact: in.ID}
			if err := parseArtifactHex(v.Commit[:], id); err != nil {
				return in, "", err
			}
			in.Observed = append(in.Observed, v)
		}
		slices.SortFunc(in.Observed, func(a, b artifact.Version) int { return bytes.Compare(a.Commit[:], b.Commit[:]) })
	}
	if command == artifactRemoveCommand {
		return in, "", nil
	}
	in.Metadata = artifact.Metadata{Name: o.name, Mode: o.mode, MediaType: o.media}
	if command == artifactAddCommand {
		if in.Metadata.Name == "" {
			in.Metadata.Name = filepath.Base(path)
		}
		if in.Metadata.Mode == "" {
			in.Metadata.Mode = artifact.Opaque
		}
		if in.Metadata.MediaType == "" {
			in.Metadata.MediaType = "application/octet-stream"
		}
		in.Metadata.Tags = []string{}
		in.Metadata.Annotations = map[string]string{}
	}
	return in, path, nil
}

func (c *artifactCLI) flush(cmd *cobra.Command, loc app.ArtifactLocation) error {
	q, err := c.app.ArtifactQuery(cmd.Context(), loc)
	if err != nil {
		return err
	}
	results := make([]app.ArtifactApplyResult, 0, len(q.Outbox))
	for _, token := range q.Outbox {
		out, err := c.app.ArtifactRetry(cmd.Context(), loc, token)
		if err != nil {
			return artifactResult(cmd, out, err)
		}
		results = append(results, out)
	}
	return writeJSON(cmd, results)
}
