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
	result, err := c.app.ArtifactApply(cmd.Context(), loc, []app.ArtifactInput{in})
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
