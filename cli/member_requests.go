package cli

import (
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

const (
	flagDeleteOlderThan  = "delete-older-than"
	keyDeleted           = "deleted"
	msgNoPendingRequests = "No pending requests"
)

func newMemberRequestsCommand(a *app.App) *cobra.Command {
	var olderThan int
	cmd := &cobra.Command{Use: "requests", Short: "List devices waiting for approval", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed(flagDeleteOlderThan) {
				return deleteOldRequests(cmd, a, olderThan)
			}
			requests, err := a.ListJoinRequests(cmd.Context())
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{"requests": requests})
			}
			if len(requests) == 0 {
				cmd.Println(msgNoPendingRequests)
				return nil
			}
			for _, r := range requests {
				cmd.Printf("%s  requested %s  %s\n", r.Name, r.RequestedAt.Local().Format(time.DateTime), r.Fingerprint)
			}
			return nil
		}}
	cmd.Flags().IntVar(&olderThan, flagDeleteOlderThan, 0, "Delete the requests filed more than this many days ago, and those dated ahead, instead of listing")
	return cmd
}

func deleteOldRequests(cmd *cobra.Command, a *app.App, days int) error {
	if days <= 0 {
		return invalidArgument("--"+flagDeleteOlderThan+" takes a number of days above 0", nil)
	}
	n, err := a.DeleteOldJoinRequests(cmd.Context(), days)
	if err != nil {
		return err
	}
	if jsonEnabled(cmd) {
		return writeJSON(cmd, map[string]any{keyDeleted: n})
	}
	cmd.Printf("Deleted %d join requests\n", n)
	return nil
}

func newMemberRejectCommand(a *app.App) *cobra.Command {
	var device string
	var yes bool
	cmd := &cobra.Command{Use: "reject", Short: "Delete the join requests of a device; it may ask again", Args: appArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			candidates, err := joinCandidates(cmd, a)
			if err != nil {
				return err
			}
			candidates = oneTargetPerDevice(candidates)
			if len(candidates) == 0 && device == "" {
				if jsonEnabled(cmd) {
					return invalidArgument("no pending requests", nil)
				}
				cmd.Println(msgNoPendingRequests)
				return nil
			}
			target, err := choose(cmd, device, "Reject which device?", candidates)
			if err != nil {
				return err
			}
			if err := confirmTarget(cmd, device != "", yes, "Rejecting deletes every join request of this device. It may ask again.", "Reject this device?", target); err != nil {
				return err
			}
			n, err := a.RejectJoinRequest(cmd.Context(), target.deviceID)
			if err != nil {
				return err
			}
			if jsonEnabled(cmd) {
				return writeJSON(cmd, map[string]any{keyDeviceID: target.deviceID, keyFingerprint: target.fingerprint, keyDeleted: n})
			}
			cmd.Printf("Deleted the join requests of %s\n", target.fingerprint)
			return nil
		}}
	cmd.Flags().StringVar(&device, flagDevice, "", usageDevice)
	cmd.Flags().BoolVarP(&yes, flagYes, "y", false, usageYes)
	return cmd
}

// oneTargetPerDevice keeps the first target of each device. A rejection takes
// every request of a device, so a device that asked with two keys is one
// choice.
func oneTargetPerDevice(targets []memberTarget) []memberTarget {
	seen := map[string]bool{}
	var out []memberTarget
	for _, t := range targets {
		if !seen[t.deviceID] {
			seen[t.deviceID] = true
			out = append(out, t)
		}
	}
	return out
}
