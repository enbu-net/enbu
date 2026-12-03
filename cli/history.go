package cli

import (
	"strconv"
	"strings"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// msgVersionNumber explains a version argument that is not a number.
const msgVersionNumber = "a version is a number from 'enbu history list'"

func newHistoryCommand(a *app.App) *cobra.Command {
	var env string
	listCmd := newHistoryListCommand(a, &env)
	// `enbu history` alone lists, like `git log`.
	cmd := &cobra.Command{
		Use:   "history",
		Short: "List and restore secret history",
		Args:  appArgs(cobra.NoArgs),
		RunE:  listCmd.RunE,
	}
	cmd.Flags().StringVarP(&env, flagEnv, "e", "", "Environment name")
	subs := []*cobra.Command{
		listCmd,
		newHistoryDiffCommand(a, &env),
		newHistoryRestoreCommand(a, &env),
		newHistoryReviewCommand(a, &env),
		newHistoryCompactCommand(a, &env),
		newHistoryExposedCommand(a, &env),
	}
	for _, sub := range subs {
		sub.Flags().StringVarP(&env, flagEnv, "e", "", "Environment name")
		cmd.AddCommand(sub)
	}
	return cmd
}

func newHistoryListCommand(a *app.App, env *string) *cobra.Command {
	listCmd := &cobra.Command{
		Use:   wordList,
		Short: "List history entries",
		Args:  appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			entries, err := a.ListHistory(cmd.Context(), *env)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				result := make([]historyEntryResponse, 0, len(entries))
				for _, entry := range entries {
					result = append(result, historyEntryResponse{
						Index:     entry.Index,
						Timestamp: entry.Timestamp,
						Tag:       entry.Tag,
						Latest:    entry.Index == len(entries),
					})
				}
				return writeJSON(cmd, map[string]any{
					keyEnvironment: resolvedEnvironmentName(cmd, a, *env),
					"entries":      result,
				})
			}
			if len(entries) == 0 {
				cmd.Println("No history found.")
				return nil
			}
			// The tag is a storage name; people refer to entries by number.
			cmd.Printf("%-4s %s\n", "#", "TIMESTAMP")
			for _, e := range entries {
				latest := ""
				if e.Index == len(entries) {
					latest = "  (latest)"
				}
				cmd.Printf("%-4d %s%s\n", e.Index, e.Timestamp.Local().Format(time.DateTime), latest)
			}
			return nil
		},
	}
	return listCmd
}

func newHistoryDiffCommand(a *app.App, env *string) *cobra.Command {
	diffCmd := &cobra.Command{
		Use:   "diff <from> <to>",
		Short: "Show diff between two history entries",
		Args:  appArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			from, err := strconv.Atoi(args[0])
			if err != nil {
				return invalidArgument(msgVersionNumber, err)
			}
			to, err := strconv.Atoi(args[1])
			if err != nil {
				return invalidArgument(msgVersionNumber, err)
			}

			diff, err := a.DiffHistory(cmd.Context(), *env, from, to)
			if err != nil {
				return err
			}

			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					keyEnvironment: resolvedEnvironmentName(cmd, a, *env),
					"from":         from,
					"to":           to,
					"added":        nonNilStrings(diff.Added),
					keyRemoved:     nonNilStrings(diff.Removed),
					"modified":     nonNilStrings(diff.Modified),
				})
			}

			if len(diff.Added) == 0 && len(diff.Removed) == 0 && len(diff.Modified) == 0 {
				cmd.Println("No differences.")
				return nil
			}

			for _, k := range diff.Added {
				cmd.Printf("+ %s\n", k)
			}
			for _, k := range diff.Removed {
				cmd.Printf("- %s\n", k)
			}
			for _, k := range diff.Modified {
				cmd.Printf("~ %s\n", k)
			}
			return nil
		},
	}
	return diffCmd
}

func newHistoryRestoreCommand(a *app.App, env *string) *cobra.Command {
	restoreCmd := &cobra.Command{
		Use:   "restore <version>",
		Short: "Restore secrets to a previous history entry",
		Args:  appArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			idx, err := strconv.Atoi(args[0])
			if err != nil {
				return invalidArgument(msgVersionNumber, err)
			}
			if err := a.RestoreHistory(cmd.Context(), *env, idx); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					keyEnvironment: resolvedEnvironmentName(cmd, a, *env),
					keyVersion:     idx,
				})
			}
			cmd.Printf("✓ Restored revision %d of '%s' as its newest revision; everyone gets it on their next pull\n", idx, resolvedEnvironmentName(cmd, a, *env))
			return nil
		},
	}
	return restoreCmd
}

func newHistoryReviewCommand(a *app.App, env *string) *cobra.Command {
	var reviewBaseline string
	reviewCmd := &cobra.Command{
		Use:   "review <revision>",
		Short: "Review a set-aside revision after a member was removed (admin only)",
		Args:  appArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("accept") && reviewBaseline == "" {
				return invalidArgument("--accept requires the baseline from a recovery preview", nil)
			}
			review, err := a.ReviewRemovedRevision(cmd.Context(), *env, args[0], reviewBaseline)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					"applied":  reviewBaseline != "",
					"baseline": review.Baseline,
					"kept":     nonNilStrings(review.Kept),
					"added":    nonNilStrings(review.Diff.Added),
					keyRemoved: nonNilStrings(review.Diff.Removed),
					"modified": nonNilStrings(review.Diff.Modified),
				})
			}
			if reviewBaseline != "" {
				cmd.Println("Published the reviewed change for the current members.")
			} else {
				cmd.Println("Changes to current values if this revision is applied:")
			}
			for _, k := range review.Diff.Added {
				cmd.Printf("+ %q\n", k)
			}
			for _, k := range review.Diff.Removed {
				cmd.Printf("- %q\n", k)
			}
			for _, k := range review.Diff.Modified {
				cmd.Printf("~ %q\n", k)
			}
			for _, k := range review.Kept {
				cmd.Printf("= %q (keep current value)\n", k)
			}
			if reviewBaseline == "" {
				cmd.Printf("Apply this preview with --accept %s\n", review.Baseline)
			}
			return nil
		},
	}
	reviewCmd.Flags().StringVar(&reviewBaseline, "accept", "", "Apply the revision using the baseline from its preview")
	return reviewCmd
}

func newHistoryCompactCommand(a *app.App, env *string) *cobra.Command {
	var keep int
	compactCmd := &cobra.Command{
		Use:   "compact --keep N",
		Short: "Delete stored revisions older than the latest N (admin only)",
		Long: "Remove the revisions of an environment older than the latest N from its history, so\n" +
			"storage and reads stop growing with it. Storage deletes them on the next compaction,\n" +
			"which keeps a late write's merge base until then. Other devices accept the removal\n" +
			"through a record the workspace control lists.\n" +
			"Admin only, and only on storage that can delete.",
		Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("keep") {
				return invalidArgument("--keep is required: how many of the latest revisions to keep", nil)
			}
			result, err := a.CompactHistory(cmd.Context(), *env, keep)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{
					keyEnvironment: resolvedEnvironmentName(cmd, a, *env),
					"kept":         result.Kept,
					keyRemoved:     result.Removed,
					"deleted":      result.Deleted,
				})
			}
			cmd.Printf("Removed %d revision(s) from the history, kept %d; deleted %d stored revision(s) earlier compactions removed\n", result.Removed, result.Kept, result.Deleted)
			return nil
		},
	}
	compactCmd.Flags().IntVar(&keep, "keep", 0, "How many of the latest revisions to keep")
	return compactCmd
}

func newHistoryExposedCommand(a *app.App, env *string) *cobra.Command {
	exposedCmd := &cobra.Command{
		Use:   "exposed",
		Short: "List values a device that lost access could read",
		Long: "List the values of an environment, as they are now, that a removed device or a\n" +
			"member who may no longer read the environment could read before. Taking access\n" +
			"away does not make anyone forget: change these values where they come from (a\n" +
			"new API key, a new password), then push. A value leaves the list once it changes.\n" +
			"Only the retained history is checked: values that appeared only in revisions\n" +
			"removed by 'enbu history compact' are not listed.",
		Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			values, err := a.ExposedValues(cmd.Context(), *env)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				if values == nil {
					values = []app.ExposedValue{}
				}
				return writeJSON(cmd, map[string]any{
					keyEnvironment: resolvedEnvironmentName(cmd, a, *env),
					"exposed":      values,
				})
			}
			if len(values) == 0 {
				cmd.Println("No value here was readable by a device that lost access, as far as the retained history shows (revisions removed by compaction are not checked).")
				return nil
			}
			cmd.Println("A device that lost access could read these values. Change them where they come from, then push:")
			for _, v := range values {
				what := v.File
				if v.Variable != "" {
					what += "  " + v.Variable
				}
				devices := make([]string, len(v.Devices))
				for i, d := range v.Devices {
					devices[i] = exposedDeviceText(d)
				}
				cmd.Printf("  %s  (%s)\n", what, strings.Join(devices, ", "))
			}
			cmd.Println("Only the retained history was checked: a value seen only in revisions removed by compaction is not listed.")
			return nil
		},
	}
	return exposedCmd
}

// exposedDeviceText names a device the way the member list does, and says
// why it may no longer read.
func exposedDeviceText(d app.ExposedDevice) string {
	name := d.Fingerprint
	if d.Name != "" {
		name = d.Name + " " + d.Fingerprint
	}
	if d.Member {
		return name + ", may no longer read"
	}
	return name + ", removed"
}

type historyEntryResponse struct {
	Index     int       `json:"index"`
	Timestamp time.Time `json:"timestamp"`
	Tag       string    `json:"tag"`
	Latest    bool      `json:"latest"`
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
