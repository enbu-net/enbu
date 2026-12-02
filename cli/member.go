package cli

import (
	"slices"
	"strings"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/spf13/cobra"
)

func newMemberCommand(a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "member", Short: "Manage who is trusted in this workspace", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error { return renderHelp(cmd) }}
	cmd.AddCommand(newMemberInviteCommand(a), newMemberListCommand(a), newMemberRequestsCommand(a), newMemberApproveCommand(a), newMemberRemoveCommand(a), newMemberRoleCommand(a), newMemberRolesCommand(a))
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
			if device != "" && !slices.ContainsFunc(candidates, func(c memberTarget) bool { return c.matches(device) }) {
				// Approving a member again finishes a re-encryption that
				// stopped part way; it gives nobody new access.
				members, err := a.ListMembers(cmd.Context())
				if err != nil {
					return err
				}
				if i := slices.IndexFunc(memberCandidates(members, false), func(c memberTarget) bool { return c.matches(device) }); i >= 0 {
					target := memberCandidates(members, false)[i]
					if err := finishMemberChange(cmd, "approve", target.deviceID, a.ApproveMember(cmd.Context(), target.deviceID, "")); err != nil {
						return err
					}
					if jsonEnabled(cmd) {
						return writeJSON(cmd, map[string]any{"action": "approve", "device_id": target.deviceID, "fingerprint": target.fingerprint})
					}
					cmd.Printf("%s is already a member; its secrets are re-encrypted\n", target.fingerprint)
					return nil
				}
			}
			target, err := choose(cmd, device, "Approve which device?", candidates)
			if err != nil {
				return err
			}
			if err := confirmTarget(cmd, device != "", yes, "Approving gives this device access to every secret.", target); err != nil {
				return err
			}
			if err := finishMemberChange(cmd, "approve", target.deviceID, a.ApproveMember(cmd.Context(), target.deviceID, name)); err != nil {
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

func newMemberRemoveCommand(a *app.App) *cobra.Command {
	var device string
	var yes bool
	cmd := &cobra.Command{Use: "remove", Short: "Remove a member and replace the keys they could read", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := a.ListMembers(cmd.Context())
			if err != nil {
				return err
			}
			candidates := memberCandidates(members, false)
			if device != "" && signing.DeviceID(device).Validate() == nil &&
				!slices.ContainsFunc(append(candidates, selfTarget(members)...), func(c memberTarget) bool { return c.matches(device) }) {
				// A device already removed: running the removal again
				// finishes a re-encryption that stopped part way.
				if err := finishMemberChange(cmd, "remove", device, a.RemoveMember(cmd.Context(), device)); err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]any{"action": "remove", "device_id": device, "fingerprint": signing.DeviceID(device).Fingerprint()})
				}
				cmd.Printf("%s was already removed; the environments you read now have keys it cannot open\n", signing.DeviceID(device).Fingerprint())
				return nil
			}
			target, err := choose(cmd, device, "Remove which member?", candidates, selfTarget(members)...)
			if err != nil {
				return err
			}
			if err := confirmTarget(cmd, device != "", yes, "Removing replaces the key of each environment this device could read: now for those you read, and for the others when their readers next write. Secrets it already read cannot be revoked; rotate them.", target); err != nil {
				return err
			}
			if err := finishMemberChange(cmd, "remove", target.deviceID, a.RemoveMember(cmd.Context(), target.deviceID)); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"action": "remove", "device_id": target.deviceID, "fingerprint": target.fingerprint})
			}
			cmd.Printf("Removed %s\n", target.fingerprint)
			cmd.Println(exposedHint)
			return nil
		}}
	cmd.Flags().StringVar(&device, "device", "", "Device id or fingerprint (skips the list)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation")
	return cmd
}

// finishMemberChange passes err on and, when the member change was published
// but its re-encryption stopped part way, tells the person the command that
// finishes it: the same change again, for the device by its full id.
func finishMemberChange(cmd *cobra.Command, verb, deviceID string, err error) error {
	if apperr.Is(err, apperr.CodeReencryptIncomplete) {
		cmd.PrintErrf("To finish, run: enbu member %s --device %s\n", verb, deviceID)
	}
	return err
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
