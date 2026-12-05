package cli

import (
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newDiffCommand(a *app.App, dir string) *cobra.Command {
	var envName string

	cmd := &cobra.Command{
		Use:   "diff [PATH...]",
		Short: "Show what changed here and in the environment, without values",
		Long: `Shows, for each file that is not up to date (or only the PATHs given), what
you changed here and what others changed in the environment since your last
pull. A key-value file is compared by variable name; any other file by line.
Values are never shown.

A variable marked "both" was changed on both sides differently: push stops
on it, and 'enbu push --force' keeps yours for those variables only, keeping
everything else the others changed.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := folderPaths(a, dir, args)
			if err != nil {
				return err
			}
			diffs, err := a.DiffFiles(cmd.Context(), envName, paths)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, diffs)
			}
			if len(diffs) == 0 {
				cmd.Println("Every file is up to date.")
				return nil
			}
			for _, d := range diffs {
				printFileDiff(cmd, d)
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&envName, flagEnv, "e", "", usageEnv)
	return cmd
}

func printFileDiff(cmd *cobra.Command, d app.FileDiff) {
	cmd.Printf("%s: %s\n", d.Path, fileStateText[d.State])
	if !d.KeyValue {
		if d.HereLines+d.ThereLines > 0 {
			cmd.Printf("  %d line(s) changed here, %d in the environment\n", d.HereLines, d.ThereLines)
		}
		return
	}
	width := 0
	for _, v := range d.Variables {
		width = max(width, len(v.Name))
	}
	for _, v := range d.Variables {
		cmd.Printf("  %-*s  %s\n", width, v.Name, variableChangeText(v))
	}
}

func variableChangeText(v app.VariableChange) string {
	if v.Here == app.ChangeDiffers {
		return "differs (no earlier version to compare with)"
	}
	var parts []string
	if v.Here != app.ChangeNone {
		parts = append(parts, string(v.Here)+" here")
	}
	if v.There != app.ChangeNone {
		parts = append(parts, string(v.There)+" in the environment")
	}
	text := strings.Join(parts, ", ")
	if v.Conflict {
		text += " (both: push --force keeps yours)"
	}
	return text
}
