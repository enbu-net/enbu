package cli

import (
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/spf13/cobra"
)

func newMemberRolesCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "roles", Short: "List the roles the workspace policy declares", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			roles, err := a.ListRoles(cmd.Context())
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"roles": roles})
			}
			for _, r := range roles {
				scope := ""
				if r.Scope == "env" {
					scope = "  (per environment)"
				}
				cmd.Printf("%-10s  %s%s\n", r.Name, r.Description["en"], scope)
			}
			return nil
		}}
}

func newMemberRoleCommand(a *app.App) *cobra.Command {
	var device, env string
	var remove, yes bool
	cmd := &cobra.Command{Use: "role ROLE", Short: "Give a member a role, or take it away with --remove", Args: appArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			role := args[0]
			members, err := a.ListMembers(cmd.Context())
			if err != nil {
				return err
			}
			// The list leaves this device out; --device can still name it, to
			// take a role on an environment, say.
			target, err := choose(cmd, device, "Change which member?", memberCandidates(members, device != ""))
			if err != nil {
				return err
			}
			if !remove {
				if err := confirmTarget(cmd, device != "", yes, "Giving "+role+" to this device.", target); err != nil {
					return err
				}
			}
			if err := a.SetRole(cmd.Context(), target.deviceID, role, env, !remove); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"action": "role", "device_id": target.deviceID, "role": role, "env": env, "given": !remove})
			}
			where := ""
			if env != "" {
				where = " on " + env
			}
			if remove {
				cmd.Printf("%s no longer has %s%s\n", target.fingerprint, role, where)
				if env != "" {
					cmd.Printf("It keeps what it already read: `enbu history exposed --env %s` lists the values to change.\n", env)
				} else {
					cmd.Println(exposedHint)
				}
			} else {
				cmd.Printf("%s now has %s%s\n", target.fingerprint, role, where)
			}
			return nil
		}}
	cmd.Flags().StringVar(&device, "device", "", "Device id or fingerprint (skips the list)")
	cmd.Flags().StringVar(&env, "env", "", "The environment, for a role given per environment")
	cmd.Flags().BoolVar(&remove, "remove", false, "Take the role away instead of giving it")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation")
	return cmd
}

// exposedHint follows a change that can take access away: what the device
// read stays known to whoever holds it.
const exposedHint = "It keeps what it already read: `enbu history exposed --env <environment>` lists, for each environment it could read, the values to change."

// environmentNames maps environment resources to their names, for showing
// roles; without access to them it is empty and roles show the resource.
func environmentNames(cmd *cobra.Command, a *app.App) map[string]string {
	names := map[string]string{}
	envs, err := a.ListEnvironments(cmd.Context())
	if err != nil {
		return names
	}
	for _, e := range envs {
		names[config.ResourcePrefix+e.Incarnation] = e.Name
	}
	return names
}

// rolesText lists roles as "admin, member, editor(prod)".
func rolesText(roles []app.RoleBinding, names map[string]string) string {
	parts := make([]string, len(roles))
	for i, r := range roles {
		parts[i] = r.Role
		if r.Env != "" {
			env := r.Env
			if name, ok := names[env]; ok {
				env = name
			}
			parts[i] += "(" + env + ")"
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ",")
}
