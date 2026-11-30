package cli

import (
	"sort"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func newSwitchCommand(a *app.App) *cobra.Command {
	var (
		create           bool
		delete           bool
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
			if list {
				return runSwitchList(cmd, a)
			}

			if restrict != "" || unrestrict != "" {
				name, on := restrict, true
				if unrestrict != "" {
					name, on = unrestrict, false
				}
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

			if purgeIncarnation != "" {
				n, err := a.PurgeIncarnation(cmd.Context(), purgeIncarnation)
				if err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]any{"action": "purge", "incarnation": purgeIncarnation, "purged": n})
				}
				cmd.Printf("Deleted %d stored revision(s)\n", n)
				return nil
			}

			if doMove {
				if err := a.RenameEnvironment(cmd.Context(), moveOld, moveNew); err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]any{
						"action":   "rename",
						"old_name": moveOld,
						"new_name": moveNew,
					})
				}
				cmd.Printf("Renamed '%s' to '%s'\n", moveOld, moveNew)
				return nil
			}

			if delete {
				if len(args) == 0 {
					return invalidArgument("environment name required for --delete", nil)
				}
				deleted, err := a.DeleteEnvironment(cmd.Context(), args[0], purge)
				if err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					out := map[string]any{"action": "delete", "environment": args[0], "purged": deleted.Purged}
					if deleted.Incarnation != "" {
						out["incarnation"] = deleted.Incarnation
					}
					return writeJSON(cmd, out)
				}
				cmd.Printf("Deleted environment '%s'\n", args[0])
				if purge {
					cmd.Printf("Deleted %d stored revision(s)\n", deleted.Purged)
				} else if deleted.Incarnation != "" {
					cmd.Printf("Its stored revisions remain. To delete them later (admin only): enbu switch --purge-incarnation %s\n", deleted.Incarnation)
				}
				return nil
			}

			if len(args) == 0 {
				return runSwitchList(cmd, a)
			}

			name := args[0]

			if create {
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

			if name == "-" {
				target, err := a.SwitchPrevious(cmd.Context())
				if err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]any{
						"action":      "switch",
						"environment": target,
					})
				}
				cmd.Printf("Switched to '%s'\n", target)
				return nil
			}

			if err := a.SwitchEnvironment(cmd.Context(), name); err != nil {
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
		},
	}

	cmd.Flags().BoolVarP(&create, "create", "c", false, "Create a new environment and switch to it")
	cmd.Flags().BoolVarP(&delete, "delete", "d", false, "Delete an environment")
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
