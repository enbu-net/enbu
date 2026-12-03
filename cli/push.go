package cli

import (
	"slices"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newPushCommand(a *app.App) *cobra.Command {
	var envName string
	var force, yes bool

	cmd := &cobra.Command{
		Use:   "push [PATH...]",
		Short: "Send the files you changed here to the environment",
		Long: `Sends the environment's files that you changed in this folder (or only the
PATHs given) after showing the list and asking. Someone else's change to the
same file since your last pull is merged with yours, line by line, and by
variable for a key-value file; the merged file is saved here too. A change that
does not merge sends nothing: 'enbu diff' shows what each side changed,
--force keeps yours where the two disagree (and, in a key-value file, every
variable only the others changed), and 'enbu pull --replace' takes theirs.

Without a terminal, pass --yes to send without asking.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := folderPaths(a, args)
			if err != nil {
				return err
			}
			if !yes {
				list, shared, err := pushList(cmd, a, envName, paths)
				if err != nil {
					return err
				}
				if len(list) == 0 {
					return pushNoFiles(cmd, a, envName, shared)
				}
				if ok, err := confirmPush(cmd, list); err != nil || !ok {
					return err
				}
				paths = list
			}
			result, err := a.PushFiles(cmd.Context(), app.Env(envName), app.PushOptions{Paths: paths, Force: force})
			if err != nil {
				return err
			}
			return printPush(cmd, a, envName, result)
		},
	}

	cmd.Flags().StringVarP(&envName, flagEnv, "e", "", usageEnv)
	cmd.Flags().BoolVar(&force, "force", false, "Keep your version where you and someone else changed the same thing; other changes are kept")
	cmd.Flags().BoolVarP(&yes, flagYes, "y", false, "Send without showing the list and asking")
	return cmd
}

// pushList is what a push of paths sends: the paths given, or the files
// changed here. shared is the file a first `enbu add` would share when the
// environment has no files yet, and "" once it has some.
func pushList(cmd *cobra.Command, a *app.App, envName string, paths []string) (list []string, shared string, err error) {
	if len(paths) > 0 {
		return paths, "", nil
	}
	status, err := a.FileStatus(cmd.Context(), envName)
	if err != nil {
		return nil, "", err
	}
	if len(status.Files) == 0 {
		shared = status.Output
	}
	for _, f := range status.Files {
		if f.Pushable {
			list = append(list, f.Path)
		}
	}
	return list, shared, nil
}

func printPush(cmd *cobra.Command, a *app.App, envName string, result *app.PushResult) error {
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAction:      "push",
			keyEnvironment: resolvedEnvironmentName(cmd, a, envName),
			"pushed":       nonNil(result.Pushed),
			"merged":       nonNil(result.Merged),
			"unmerged":     nonNil(result.Unmerged),
		})
	}
	for _, m := range pushMessages(result) {
		cmd.PrintErrln(m)
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

// confirmPush shows the files a push will send and asks before sending them.
func confirmPush(cmd *cobra.Command, list []string) (bool, error) {
	if !interactive(cmd) {
		return false, invalidArgument("push asks before sending files; pass --yes to send them without a terminal", nil)
	}
	cmd.PrintErrln("These files will be sent to the environment:")
	for _, p := range list {
		cmd.PrintErrf("  %s\n", p)
	}
	return confirm(cmd, "Send them?")
}

// pushNoFiles sends no file, but may still bring the environment up to date for
// the current members.
func pushNoFiles(cmd *cobra.Command, a *app.App, envName, output string) error {
	result, err := a.PushFiles(cmd.Context(), app.Env(envName), app.PushOptions{})
	if err != nil {
		return err
	}
	if output != "" && !result.Updated && !jsonEnabled(cmd) {
		hint := "enbu add " + output
		if envName != "" {
			hint += " --env " + envName
		}
		cmd.PrintErrf("Nothing to push: the environment shares no files yet. Share one with: %s\n", hint)
		return nil
	}
	return printPush(cmd, a, envName, result)
}
