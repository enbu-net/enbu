package simulation

import "github.com/enbu-net/enbu/pkg/apperr"

// migrateStep is an admin moving the workspace to other storage
// (ChangeStorage): a Control change that leaves every environment as it was.
// Every write acknowledged in the old storage must still be read in the new
// one, which the environment model checks on every later read.
func migrateStep(s protocolState, in protocolInput, out linearOutput, admin func(int) bool) []protocolState {
	if !admin(in.Client) {
		if denied(out.Code) || out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	switch apperr.Code(out.Code) {
	case "":
		return controlChanged(s, in)
	case "crash":
		return append(controlChanged(s.clone(), in), s)
	case apperr.CodeInvalidArgument:
		// The source changed while it copied: the team keeps working, and
		// the move publishes nothing.
		return []protocolState{s}
	case apperr.CodeControlForked:
		// Another admin's change forked the Control: the move may stand
		// or not, and the fork may still wait for the next admin.
		if in.Call >= s.ControlUntil {
			return nil
		}
		var states []protocolState
		for _, st := range append(controlChanged(s.clone(), in), s) {
			st = st.clone()
			st.ControlUntil = max(s.ControlUntil, in.Return)
			joined := st.clone()
			joined.Forked = false
			states = append(states, st, joined)
		}
		return states
	}
	return nil
}

// refoundStep is an admin founding the workspace again in other storage
// (RefoundWorkspace): like a move, every acknowledged write must still be
// read there. It may stop with conflict after naming the new workspace, when
// the members changed meanwhile: the old workspace then names it or not.
func refoundStep(s protocolState, in protocolInput, out linearOutput, admin func(int) bool) []protocolState {
	if out.Code == string(apperr.CodeConflict) {
		if !admin(in.Client) {
			return nil
		}
		return append(controlChanged(s.clone(), in), s)
	}
	return migrateStep(s, in, out, admin)
}
