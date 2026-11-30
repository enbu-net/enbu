package cli

import (
	"errors"
	"strings"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/spf13/cobra"
)

func newMemberCommand(a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Manage who is trusted in this workspace", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error { return renderHelp(cmd) }}
	cmd.AddCommand(newMemberInviteCommand(a), newMemberListCommand(a), newMemberRequestsCommand(a), newMemberApproveCommand(a), newMemberRemoveCommand(a), newMemberAdminCommand(a), newMemberRoleCommand(a), newMemberRolesCommand(a))
	return cmd
}

func newMemberInviteCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "invite", Short: "Print an invite code to send to a new member", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			code, err := a.InviteCode()
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"invite": code})
			}
			cmd.Println(code)
			cmd.PrintErrln("Send this code to the new member. They run 'enbu join CODE' (or paste it in the desktop app) and send back the fingerprint enbu shows them; approve with 'enbu member approve' only when it matches.")
			return nil
		}}
}

func newMemberListCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "list", Short: "List the members of this workspace", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := a.ListMembers(cmd.Context())
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"members": members})
			}
			names := environmentNames(cmd, a)
			for _, m := range members {
				you := ""
				if m.Self {
					you = "  (you)"
				}
				cmd.Printf("%s  %s  %s  %s%s\n", m.Fingerprint, rolesText(m.Roles, names), age.RecipientKind(m.Recipient), m.Name, you)
			}
			return nil
		}}
}

func newMemberRequestsCommand(a *app.App) *cobra.Command {
	return &cobra.Command{Use: "requests", Short: "List devices waiting for approval", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			requests, err := a.ListJoinRequests(cmd.Context())
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"requests": requests})
			}
			if len(requests) == 0 {
				cmd.Println("No pending requests")
				return nil
			}
			for _, r := range requests {
				cmd.Printf("%s  %s  requested %s  %s\n", r.Fingerprint, age.RecipientKind(r.Recipient), r.RequestedAt.Local().Format(time.DateTime), r.Name)
			}
			return nil
		}}
}

// memberTarget is something a member command can act on.
type memberTarget struct {
	deviceID, fingerprint, detail string
}

// choose resolves which device to act on. With --device it is explicit.
// Otherwise one candidate is taken directly and several are offered as a list,
// so nobody has to copy a device id by hand.
func choose(cmd *cobra.Command, device, title string, candidates []memberTarget, self ...memberTarget) (memberTarget, error) {
	if device != "" {
		for _, c := range candidates {
			if c.matches(device) {
				return c, nil
			}
		}
		for _, c := range self {
			if c.matches(device) {
				return memberTarget{}, invalidArgument("that is this device: ask another admin to change your own membership", nil)
			}
		}
		return memberTarget{}, invalidArgument("no such device", nil)
	}
	if len(candidates) == 0 {
		return memberTarget{}, invalidArgument("there is nobody to choose", nil)
	}
	if !interactive(cmd) {
		return memberTarget{}, invalidArgument("not a terminal: pass --device <device-id or fingerprint>", nil)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	items := make([]pickerItem, len(candidates))
	for i, c := range candidates {
		items[i] = pickerItem{Label: c.fingerprint, Detail: c.detail}
	}
	idx, err := pick(cmd, title, items)
	if errors.Is(err, errPickerCancelled) {
		return memberTarget{}, cancelled(cmd)
	}
	if err != nil {
		return memberTarget{}, err
	}
	return candidates[idx], nil
}

// confirmTarget shows what is about to happen. It is skipped by --yes and when
// the device was named explicitly, since naming it is the decision.
func confirmTarget(cmd *cobra.Command, explicit, yes bool, action string, t memberTarget) error {
	if yes || explicit || !interactive(cmd) {
		return nil
	}
	cmd.PrintErrf("%s\n  fingerprint: %s\n  %s\n", action, t.fingerprint, t.detail)
	ok, err := confirm(cmd, "Does the fingerprint match what the person sees on their device?")
	if err != nil {
		return err
	}
	if !ok {
		return cancelled(cmd)
	}
	return nil
}

func newMemberApproveCommand(a *app.App) *cobra.Command {
	var device string
	var yes bool
	var name string
	cmd := &cobra.Command{Use: "approve", Short: "Approve a device that asked to join", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			requests, err := a.ListJoinRequests(cmd.Context())
			if err != nil {
				return err
			}
			candidates := make([]memberTarget, len(requests))
			for i, r := range requests {
				candidates[i] = memberTarget{deviceID: r.DeviceID, fingerprint: r.Fingerprint,
					detail: joinDetail(r.Name, age.RecipientKind(r.Recipient), "requested "+r.RequestedAt.Local().Format(time.DateTime))}
			}
			if len(candidates) == 0 && device == "" {
				if jsonEnabled(cmd) {
					return invalidArgument("no pending requests", nil)
				}
				cmd.Println("No pending requests")
				return nil
			}
			target, err := choose(cmd, device, "Approve which device?", candidates)
			if err != nil {
				return err
			}
			if err := confirmTarget(cmd, device != "", yes, "Approving gives this device access to every secret.", target); err != nil {
				return err
			}
			if err := a.ApproveMember(cmd.Context(), target.deviceID, name); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"action": "approve", "device_id": target.deviceID, "fingerprint": target.fingerprint})
			}
			cmd.Printf("Approved %s and re-encrypted secrets for it\n", target.fingerprint)
			return nil
		}}
	cmd.Flags().StringVar(&device, "device", "", "Device id or fingerprint (skips the list)")
	cmd.Flags().StringVar(&name, "name", "", "Name for the member (default: the name the device asked under, which it chose itself)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the fingerprint confirmation")
	return cmd
}

func (c memberTarget) matches(device string) bool {
	return c.deviceID == device || strings.EqualFold(c.fingerprint, device)
}

// selfTarget is this device among members, so a command can say why it is
// not offered rather than claim it does not exist.
func selfTarget(members []app.MemberInfo) []memberTarget {
	for _, m := range members {
		if m.Self {
			return []memberTarget{{deviceID: m.DeviceID, fingerprint: m.Fingerprint}}
		}
	}
	return nil
}

func memberCandidates(members []app.MemberInfo, includeSelf bool) []memberTarget {
	var out []memberTarget
	for _, m := range members {
		if m.Self && !includeSelf {
			continue
		}
		out = append(out, memberTarget{deviceID: m.DeviceID, fingerprint: m.Fingerprint, detail: joinDetail(m.Name, rolesText(m.Roles, nil), age.RecipientKind(m.Recipient))})
	}
	return out
}

func newMemberRemoveCommand(a *app.App) *cobra.Command {
	var device string
	var yes bool
	cmd := &cobra.Command{Use: "remove", Short: "Remove a member and re-encrypt secrets without them", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := a.ListMembers(cmd.Context())
			if err != nil {
				return err
			}
			target, err := choose(cmd, device, "Remove which member?", memberCandidates(members, false), selfTarget(members)...)
			if err != nil {
				return err
			}
			if err := confirmTarget(cmd, device != "", yes, "Removing re-encrypts every environment without this device. Secrets it already read cannot be revoked; rotate them.", target); err != nil {
				return err
			}
			if err := a.RemoveMember(cmd.Context(), target.deviceID); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"action": "remove", "device_id": target.deviceID, "fingerprint": target.fingerprint})
			}
			cmd.Printf("Removed %s\n", target.fingerprint)
			return nil
		}}
	cmd.Flags().StringVar(&device, "device", "", "Device id or fingerprint (skips the list)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation")
	return cmd
}

func newMemberAdminCommand(a *app.App) *cobra.Command {
	var device string
	var revoke, yes bool
	cmd := &cobra.Command{Use: "admin", Short: "Grant or revoke the right to manage members", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := a.ListMembers(cmd.Context())
			if err != nil {
				return err
			}
			target, err := choose(cmd, device, "Change which member?", memberCandidates(members, false), selfTarget(members)...)
			if err != nil {
				return err
			}
			if !revoke {
				// An admin can approve and remove devices, so granting it is as
				// sensitive as approving a device.
				if err := confirmTarget(cmd, device != "", yes, "An admin can approve and remove devices.", target); err != nil {
					return err
				}
			}
			if err := a.SetAdmin(cmd.Context(), target.deviceID, !revoke); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"action": "admin", "device_id": target.deviceID, "admin": !revoke})
			}
			if revoke {
				cmd.Printf("%s is no longer an admin\n", target.fingerprint)
			} else {
				cmd.Printf("%s is now an admin\n", target.fingerprint)
			}
			return nil
		}}
	cmd.Flags().StringVar(&device, "device", "", "Device id or fingerprint (skips the list)")
	cmd.Flags().BoolVar(&revoke, "revoke", false, "Revoke instead of grant")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation")
	return cmd
}

// joinDetail lists the non-empty parts of a picker entry's detail.
func joinDetail(parts ...string) string {
	kept := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, ", ")
}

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
			target, err := choose(cmd, device, "Change which member?", memberCandidates(members, true))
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
