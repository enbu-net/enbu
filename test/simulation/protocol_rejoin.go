package simulation

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// approveStep is an admin approving in.Target again: a removed device that
// asked to join again is readmitted as a member, one that did not is refused
// (its removal deleted the request it was approved with), and approving a
// member changes nothing.
func approveStep(s protocolState, in protocolInput, out linearOutput, actor int) []protocolState {
	next := s.clone()
	if s.removed(in.Target) && !slices.Contains(s.Requested, in.Target) {
		// Its old request went with the removal.
		if out.Code == string(apperr.CodeInvalidArgument) || out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	switch apperr.Code(out.Code) {
	case "", apperr.CodeReencryptIncomplete, "crash":
	default:
		return nil
	}
	if s.removed(in.Target) {
		next.Requested = slices.DeleteFunc(next.Requested, func(d int) bool { return d == in.Target })
		next.Removed = slices.DeleteFunc(slices.Clone(next.Removed), func(d int) bool { return d == in.Target })
		next.Roles[in.Target] = []string{"member"}
		if out.Code != "" {
			next.Unshared[in.Target] = append(next.Unshared[in.Target], defaultEnv)
		}
	}
	if out.Code == "" {
		for _, env := range []string{defaultEnv, vaultEnv} {
			if next.reads(actor, env) {
				next.share(env)
			}
		}
	}
	states := []protocolState{next}
	if s.removed(in.Target) {
		// Approving a member again publishes no Control: it only finishes
		// re-encrypting.
		states = controlChanged(next, in)
	}
	if out.Code == "crash" {
		states = append(states, s)
	}
	return states
}
