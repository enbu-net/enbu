package cli

import (
	"errors"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/spf13/cobra"
)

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
