package cli

import (
	"sort"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// switchFlags are the options of one `enbu switch`; at most one action.
type switchFlags struct {
	create, remove, purge, list bool
	purgeIncarnation, moveOld   string
	restrict, unrestrict        string
}

func newSwitchCommand(a *app.App) *cobra.Command {
	var f switchFlags
	cmd := &cobra.Command{
		Use:   "switch [env]",
		Short: "Switch, create, or manage environments",
		Args:  appArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			return f.run(cmd, a, args)
		},
	}
	cmd.Flags().BoolVarP(&f.create, flagCreate, "c", false, "Create a new environment and switch to it")
	cmd.Flags().BoolVarP(&f.remove, flagDelete, "d", false, "Delete an environment")
	cmd.Flags().StringVar(&f.purgeIncarnation, "purge-incarnation", "", "Delete the stored revisions of an environment that was deleted without --purge (admin only)")
	cmd.Flags().BoolVar(&f.purge, "purge", false, "With --delete, also delete the environment's stored revisions (admin only)")
	cmd.Flags().BoolVarP(&f.list, wordList, "l", false, "List all environments")
	cmd.Flags().StringVarP(&f.moveOld, "move", "m", "", "Rename an environment (old name)")
	cmd.Flags().StringVar(&f.restrict, flagRestrict, "", "Let only an environment's viewers and editors read it (admin only)")
	cmd.Flags().StringVar(&f.unrestrict, "unrestrict", "", "Open a restricted environment to every member again")
	cmd.MarkFlagsMutuallyExclusive(flagRestrict, "unrestrict")
	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if f.moveOld != "" && len(args) == 0 {
			return invalidArgument("new name required: enbu switch -m <old> <new>", nil)
		}
		return nil
	}
	return cmd
}

func (f *switchFlags) run(cmd *cobra.Command, a *app.App, args []string) error {
	switch {
	case f.list:
		return runSwitchList(cmd, a)
	case f.restrict != "":
		return runSwitchRestrict(cmd, a, f.restrict, true)
	case f.unrestrict != "":
		return runSwitchRestrict(cmd, a, f.unrestrict, false)
	case f.purgeIncarnation != "":
		return runSwitchPurgeIncarnation(cmd, a, f.purgeIncarnation)
	case f.moveOld != "":
		return runSwitchRename(cmd, a, f.moveOld, args[0])
	case f.remove:
		if len(args) == 0 {
			return invalidArgument("environment name required for --delete", nil)
		}
		return runSwitchDelete(cmd, a, args[0], f.purge)
	case len(args) == 0:
		return runSwitchList(cmd, a)
	case f.create:
		return runSwitchCreate(cmd, a, args[0])
	default:
		return runSwitchTo(cmd, a, args[0])
	}
}

func runSwitchRestrict(cmd *cobra.Command, a *app.App, name string, on bool) error {
	if err := a.RestrictEnvironment(cmd.Context(), name, on); err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{keyAction: "restrict", keyEnvironment: name, "restricted": on})
	}
	if on {
		cmd.Printf("Restricted '%s': only its viewers and editors may read it. You are its editor; give others access with 'enbu member role viewer --env %s'\n", name, name)
		cmd.Printf("Members who could read it keep what they read: 'enbu history exposed --env %s' lists the values to change that its retained history shows.\n", name)
	} else {
		cmd.Printf("'%s' is open to every member again\n", name)
	}
	return nil
}

func runSwitchPurgeIncarnation(cmd *cobra.Command, a *app.App, incarnation string) error {
	n, err := a.PurgeIncarnation(cmd.Context(), incarnation)
	if err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{keyAction: "purge", "incarnation": incarnation, "purged": n})
	}
	cmd.Printf("Deleted %d stored revision(s)\n", n)
	return nil
}

func runSwitchRename(cmd *cobra.Command, a *app.App, oldName, newName string) error {
	if err := a.RenameEnvironment(cmd.Context(), oldName, newName); err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAction:  "rename",
			"old_name": oldName,
			"new_name": newName,
		})
	}
	cmd.Printf("Renamed '%s' to '%s'\n", oldName, newName)
	return nil
}

func runSwitchDelete(cmd *cobra.Command, a *app.App, name string, purge bool) error {
	deleted, err := a.DeleteEnvironment(cmd.Context(), name, purge)
	if err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		out := map[string]any{keyAction: "delete", keyEnvironment: name, "purged": deleted.Purged}
		if deleted.Incarnation != "" {
			out["incarnation"] = deleted.Incarnation
		}
		return writeJSON(cmd, out)
	}
	cmd.Printf("Deleted environment '%s'\n", name)
	if purge {
		cmd.Printf("Deleted %d stored revision(s)\n", deleted.Purged)
	} else if deleted.Incarnation != "" {
		cmd.Printf("Its stored revisions remain. To delete them later (admin only): enbu switch --purge-incarnation %s\n", deleted.Incarnation)
	}
	return nil
}

func runSwitchCreate(cmd *cobra.Command, a *app.App, name string) error {
	if err := a.CreateEnvironment(cmd.Context(), name); err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAction:      "create",
			keyEnvironment: name,
		})
	}
	cmd.Printf("Created and switched to '%s'\n", name)
	return nil
}

// runSwitchTo switches to name, or to the previous environment for "-".
func runSwitchTo(cmd *cobra.Command, a *app.App, name string) error {
	if name == "-" {
		target, err := a.SwitchPrevious(cmd.Context())
		if err != nil {
			return err
		}
		name = target
	} else if err := a.SwitchEnvironment(cmd.Context(), name); err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAction:      "switch",
			keyEnvironment: name,
		})
	}
	cmd.Printf("Switched to '%s'\n", name)
	return nil
}

func runSwitchList(cmd *cobra.Command, a *app.App) error {
	catalog, err := a.EnvironmentCatalog(cmd.Context())
	if err != nil {
		return err
	}
	envs := catalog.Environments

	sort.Slice(envs, func(i, j int) bool { return envs[i].Name < envs[j].Name })

	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{
			keyAction:      wordList,
			"environments": envs,
			"hidden":       catalog.Hidden,
		})
	}

	for _, env := range envs {
		if env.IsCurrent {
			cmd.Printf("* %s\n", env.Name)
		} else {
			cmd.Printf("  %s\n", env.Name)
		}
	}
	switch catalog.Hidden {
	case 0:
	case 1:
		cmd.Println("1 more environment is hidden: you may not read it. An admin can give you access.")
	default:
		cmd.Printf("%d more environments are hidden: you may not read them. An admin can give you access.\n", catalog.Hidden)
	}
	return nil
}
