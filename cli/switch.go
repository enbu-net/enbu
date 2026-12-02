package cli

import (
	"sort"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newSwitchCommand(a *app.App) *cobra.Command {
	var (
		create           bool
		remove           bool
		purge            bool
		purgeIncarnation string
		list             bool
		moveOld          string
		moveNew          string
		doMove           bool
		restrict         string
		unrestrict       string
	)

	cmd := &cobra.Command{
		Use:   "switch [env]",
		Short: "Switch, create, or manage environments",
		Args:  appArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case list:
				return runSwitchList(cmd, a)
			case restrict != "":
				return runSwitchRestrict(cmd, a, restrict, true)
			case unrestrict != "":
				return runSwitchRestrict(cmd, a, unrestrict, false)
			case purgeIncarnation != "":
				return runSwitchPurgeIncarnation(cmd, a, purgeIncarnation)
			case doMove:
				return runSwitchRename(cmd, a, moveOld, moveNew)
			case remove:
				if len(args) == 0 {
					return invalidArgument("environment name required for --delete", nil)
				}
				return runSwitchDelete(cmd, a, args[0], purge)
			case len(args) == 0:
				return runSwitchList(cmd, a)
			case create:
				return runSwitchCreate(cmd, a, args[0])
			default:
				return runSwitchTo(cmd, a, args[0])
			}
		},
	}

	cmd.Flags().BoolVarP(&create, "create", "c", false, "Create a new environment and switch to it")
	cmd.Flags().BoolVarP(&remove, "delete", "d", false, "Delete an environment")
	cmd.Flags().StringVar(&purgeIncarnation, "purge-incarnation", "", "Delete the stored revisions of an environment that was deleted without --purge (admin only)")
	cmd.Flags().BoolVar(&purge, "purge", false, "With --delete, also delete the environment's stored revisions (admin only)")
	cmd.Flags().BoolVarP(&list, "list", "l", false, "List all environments")
	cmd.Flags().StringVarP(&moveOld, "move", "m", "", "Rename an environment (old name)")
	cmd.Flags().StringVar(&restrict, "restrict", "", "Let only an environment's viewers and editors read it (admin only)")
	cmd.Flags().StringVar(&unrestrict, "unrestrict", "", "Open a restricted environment to every member again")
	cmd.MarkFlagsMutuallyExclusive("restrict", "unrestrict")

	cmd.PreRunE = func(cmd *cobra.Command, args []string) error {
		if moveOld != "" {
			doMove = true
			if len(args) == 0 {
				return invalidArgument("new name required: enbu switch -m <old> <new>", nil)
			}
			moveNew = args[0]
		}
		return nil
	}

	return cmd
}

func runSwitchRestrict(cmd *cobra.Command, a *app.App, name string, on bool) error {
	if err := a.RestrictEnvironment(cmd.Context(), name, on); err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{"action": "restrict", "environment": name, "restricted": on})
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
		return writeJSON(cmd, map[string]any{"action": "purge", "incarnation": incarnation, "purged": n})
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
			"action":   "rename",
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
		out := map[string]any{"action": "delete", "environment": name, "purged": deleted.Purged}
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
			"action":      "create",
			"environment": name,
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
			"action":      "switch",
			"environment": name,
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
			"action":       "list",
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
