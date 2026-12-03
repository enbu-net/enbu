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
	return &cobra.Command{Use: wordList, Short: "List the members of this workspace", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			members, err := a.ListMembers(cmd.Context())
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"members": members})
			}
			names := environmentNames(cmd, a)
			width := 0
			for _, m := range members {
				width = max(width, len(memberName(m)))
			}
			for _, m := range members {
				cmd.Printf("%-*s  %s  %s\n", width, memberName(m), rolesText(m.Roles, names), m.Fingerprint)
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
				cmd.Printf("%s  requested %s  %s\n", r.Name, r.RequestedAt.Local().Format(time.DateTime), r.Fingerprint)
			}
			return nil
		}}
}

// approveFlags are the options of one `enbu member approve`.
type approveFlags struct {
	device, name string
	yes          bool
}

func newMemberApproveCommand(a *app.App) *cobra.Command {
	var f approveFlags
	cmd := &cobra.Command{Use: "approve", Short: "Approve a device that asked to join", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return f.run(cmd, a)
		}}
	cmd.Flags().StringVar(&f.device, flagDevice, "", usageDevice)
	cmd.Flags().StringVar(&f.name, flagName, "", "Name for the member (default: the name the device asked under, which it chose itself)")
	cmd.Flags().BoolVarP(&f.yes, flagYes, "y", false, "Skip the fingerprint confirmation")
	return cmd
}

func (f *approveFlags) run(cmd *cobra.Command, a *app.App) error {
	candidates, err := joinCandidates(cmd, a)
	if err != nil {
		return err
	}
	if len(candidates) == 0 && f.device == "" {
		if jsonEnabled(cmd) {
			return invalidArgument("no pending requests", nil)
		}
		cmd.Println("No pending requests")
		return nil
	}
	if f.device != "" && !slices.ContainsFunc(candidates, func(c memberTarget) bool { return c.matches(f.device) }) {
		if done, err := f.reapprove(cmd, a); done || err != nil {
			return err
		}
	}
	target, err := choose(cmd, f.device, "Approve which device?", candidates)
	if err != nil {
		return err
	}
	if err := confirmPasted(cmd, f.device != "", f.yes, "Approving lets this device read every environment the policy lets members read.", target); err != nil {
		return err
	}
	if err := finishMemberChange(cmd, actionApprove, target.deviceID, a.ApproveMember(cmd.Context(), target.deviceID, f.name)); err != nil {
		return err
	}
	return reportApproved(cmd, target, "Approved %s and re-encrypted secrets for it\n")
}

// joinCandidates lists the devices that asked to join.
func joinCandidates(cmd *cobra.Command, a *app.App) ([]memberTarget, error) {
	requests, err := a.ListJoinRequests(cmd.Context())
	if err != nil {
		return nil, err
	}
	candidates := make([]memberTarget, len(requests))
	for i, r := range requests {
		candidates[i] = memberTarget{deviceID: r.DeviceID, fingerprint: r.Fingerprint,
			detail: joinDetail(r.Name, age.RecipientKind(r.Recipient), "requested "+r.RequestedAt.Local().Format(time.DateTime))}
	}
	return candidates, nil
}

// reapprove approves f.device again when it is already a member, which
// finishes a re-encryption that stopped part way and gives nobody new
// access. It reports whether f.device was a member.
func (f *approveFlags) reapprove(cmd *cobra.Command, a *app.App) (bool, error) {
	members, err := a.ListMembers(cmd.Context())
	if err != nil {
		return true, err
	}
	current := memberCandidates(members, false)
	if !slices.ContainsFunc(current, func(c memberTarget) bool { return c.matches(f.device) }) {
		return false, nil
	}
	// choose refuses a fingerprint two members share, as for requests.
	target, err := choose(cmd, f.device, "", current)
	if err != nil {
		return true, err
	}
	if err := finishMemberChange(cmd, actionApprove, target.deviceID, a.ApproveMember(cmd.Context(), target.deviceID, "")); err != nil {
		return true, err
	}
	return true, reportApproved(cmd, target, "%s is already a member; its secrets are re-encrypted\n")
}

func reportApproved(cmd *cobra.Command, target memberTarget, message string) error {
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{keyAction: actionApprove, keyDeviceID: target.deviceID, keyFingerprint: target.fingerprint})
	}
	cmd.Printf(message, target.fingerprint)
	return nil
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
				if err := finishMemberChange(cmd, actionRemove, device, a.RemoveMember(cmd.Context(), device)); err != nil {
					return err
				}
				if jsonEnabled(cmd) {
					return writeJSON(cmd, map[string]any{keyAction: actionRemove, keyDeviceID: device, keyFingerprint: signing.DeviceID(device).Fingerprint()})
				}
				cmd.Printf("%s was already removed; the environments you read now have keys it cannot open\n", signing.DeviceID(device).Fingerprint())
				return nil
			}
			target, err := choose(cmd, device, "Remove which member?", candidates, selfTarget(members)...)
			if err != nil {
				return err
			}
			if err := confirmTarget(cmd, device != "", yes, "Removing replaces the key of each environment this device could read: now for those you read, and for the others when their readers next write. Secrets it already read cannot be revoked; rotate them.", "Remove this device?", target); err != nil {
				return err
			}
			if err := finishMemberChange(cmd, actionRemove, target.deviceID, a.RemoveMember(cmd.Context(), target.deviceID)); err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{keyAction: actionRemove, keyDeviceID: target.deviceID, keyFingerprint: target.fingerprint})
			}
			cmd.Printf("Removed %s\n", target.fingerprint)
			cmd.Println(exposedHint)
			return nil
		}}
	cmd.Flags().StringVar(&device, flagDevice, "", usageDevice)
	cmd.Flags().BoolVarP(&yes, flagYes, "y", false, "Skip the confirmation")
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

// memberName is a member's name as a list shows it, marking this device.
func memberName(m app.MemberInfo) string {
	if m.Self {
		return m.Name + " (you)"
	}
	return m.Name
}
