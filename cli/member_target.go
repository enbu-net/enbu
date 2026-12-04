package cli

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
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
		var found []memberTarget
		for _, c := range candidates {
			if c.matches(device) {
				found = append(found, c)
			}
		}
		switch len(found) {
		case 1:
			return found[0], nil
		case 0:
		default:
			return memberTarget{}, invalidArgument("more than one device has this fingerprint: name the one you mean by its full device ID ('enbu member requests --json' lists them)", nil)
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
func confirmTarget(cmd *cobra.Command, explicit, yes bool, action, question string, t memberTarget) error {
	if yes || explicit || !interactive(cmd) {
		return nil
	}
	cmd.PrintErrf("%s\n  fingerprint: %s\n  %s\n", action, t.fingerprint, t.detail)
	ok, err := confirm(cmd, question)
	if err != nil {
		return err
	}
	if !ok {
		return cancelled(cmd)
	}
	return nil
}

// confirmPasted has the admin paste the fingerprint the device's owner sent
// over another channel, and goes on only when it matches. Reading the
// fingerprint from the screen and answering y would only compare it with
// itself. Skipped by --yes and when the device was named explicitly.
func confirmPasted(cmd *cobra.Command, explicit, yes bool, action string, t memberTarget) error {
	if yes || explicit || !interactive(cmd) {
		return nil
	}
	cmd.PrintErrf("%s\n  %s\n", action, t.detail)
	cmd.PrintErr("Paste the fingerprint the person sent you (empty cancels): ")
	line, err := readLine(cmd.Context(), cmd.InOrStdin())
	if errors.Is(err, context.Canceled) {
		return cancelled(cmd)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	pasted := plainFingerprint(line)
	if pasted == "" {
		return cancelled(cmd)
	}
	if pasted != plainFingerprint(t.fingerprint) {
		humanErrorf(cmd, "The fingerprint does not match this request. Do not approve it: ask the person to check what enbu shows them.\n")
		return apperr.New(apperr.CodeInvalidArgument, "the pasted fingerprint does not match the request", nil)
	}
	return nil
}

// plainFingerprint is s without case, spaces or separators, as people copy
// a fingerprint.
func plainFingerprint(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matches says whether device names c: its full device ID, or its
// fingerprint written any way plainFingerprint accepts.
func (c memberTarget) matches(device string) bool {
	if c.deviceID == device {
		return true
	}
	plain := plainFingerprint(device)
	return plain != "" && plain == plainFingerprint(c.fingerprint)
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
