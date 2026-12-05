package simulation

import (
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// protocolInput is what Porcupine sees of one call.
type protocolInput struct {
	ProtocolOp
	Client       int
	Call, Return int64
	// Racing and Escaping are as in linearInput, for a compaction of the
	// same environment.
	Racing, Escaping bool
	// Revoked is set for a write that overlaps a change taking its author's
	// right to write that environment away: readers set aside a revision
	// whose author may no longer write it, so the write may be lost.
	Revoked bool
	// Granted is set for an operation that overlaps a change letting its
	// device read that environment: until the change has wrapped the key
	// for it, the device may read but not open the environment.
	Granted bool
	Barrier bool
}

// protocolState is the workspace as the model sees it.
type protocolState struct {
	Envs map[string]linearState
	// Roles are each device's bindings: "member", or "viewer" and "editor"
	// of the vault. Admins are fixed (protocolModel's admins).
	Roles   map[int][]string
	Removed []int
	// Requested are the removed devices that asked to join again.
	Requested []int
	// Forked is set while two admins' Control changes may still be heads:
	// every device but an admin then fails with control_forked.
	Forked bool
	// ControlUntil is the latest return of a Control change: a later one
	// that started before it may have forked from it.
	ControlUntil int64
	// Shadows are writes that raced a change taking their author's right
	// to write away. Until that change, readers may see such a write; the
	// change may then set it aside, unless a writer built on it since.
	Shadows []shadow
	// Unshared are the environments, by device, whose key a change that
	// let the device read them may not have wrapped for it: one that ended
	// with reencrypt_incomplete. The next write of the environment or
	// completed Control change by a reader wraps it.
	Unshared map[int][]string
}

// shadow is a write by Device to Env that took Env from Pre to the state
// whose text is Post.
type shadow struct {
	Device int
	Env    string
	Pre    linearState
	Post   string
	// Key and Value are what the write set (deleted for a deletion).
	Key, Value string
}

// share records that every reader of env holds its key.
func (s protocolState) share(env string) {
	for d, envs := range s.Unshared {
		if envs = slices.DeleteFunc(envs, func(e string) bool { return e == env }); len(envs) == 0 {
			delete(s.Unshared, d)
		} else {
			s.Unshared[d] = envs
		}
	}
}

// grantedEnv is the environment role lets its device read.
func grantedEnv(role string) string {
	if role == "member" {
		return defaultEnv
	}
	return vaultEnv
}

func (s protocolState) removed(d int) bool { return slices.Contains(s.Removed, d) }

func (s protocolState) has(d int, role string) bool {
	return !s.removed(d) && slices.Contains(s.Roles[d], role)
}

func (s protocolState) reads(d int, env string) bool {
	if env == defaultEnv {
		return s.has(d, "member")
	}
	return s.has(d, "viewer") || s.has(d, "editor")
}

func (s protocolState) writes(d int, env string) bool {
	if env == defaultEnv {
		return s.has(d, "member")
	}
	return s.has(d, "editor")
}

func (s protocolState) clone() protocolState {
	out := s
	out.Envs = maps.Clone(s.Envs)
	out.Roles = make(map[int][]string, len(s.Roles))
	for d, r := range s.Roles {
		out.Roles[d] = slices.Clone(r)
	}
	out.Removed = slices.Clone(s.Removed)
	out.Requested = slices.Clone(s.Requested)
	out.Shadows = slices.Clone(s.Shadows)
	out.Unshared = make(map[int][]string, len(s.Unshared))
	for d, envs := range s.Unshared {
		out.Unshared[d] = slices.Clone(envs)
	}
	return out
}

func (s protocolState) String() string {
	var b strings.Builder
	for _, env := range slices.Sorted(maps.Keys(s.Envs)) {
		b.WriteString(env)
		b.WriteByte(':')
		b.WriteString(s.Envs[env].String())
		b.WriteByte(' ')
	}
	for _, d := range slices.Sorted(maps.Keys(s.Roles)) {
		b.WriteString(strconv.Itoa(d))
		b.WriteByte('=')
		b.WriteString(strings.Join(s.Roles[d], ","))
		b.WriteByte(' ')
	}
	fmt.Fprintf(&b, "removed%v requested%v forked=%v@%d", s.Removed, s.Requested, s.Forked, s.ControlUntil)
	for _, d := range slices.Sorted(maps.Keys(s.Unshared)) {
		fmt.Fprintf(&b, " unshared(%d %s)", d, strings.Join(s.Unshared[d], ","))
	}
	for _, sh := range s.Shadows {
		fmt.Fprintf(&b, " shadow(%d %s %s -> %s)", sh.Device, sh.Env, sh.Pre.String(), sh.Post)
	}
	return b.String()
}

type protocolNode struct {
	state protocolState
	key   string
}

// denied reports whether code is how the app refuses a device the policy
// keeps out: an environment it may not read does not exist to it.
func denied(code string) bool {
	switch apperr.Code(code) {
	case apperr.CodeAccessDenied, apperr.CodeEnvironmentMissing, apperr.CodeNotMember:
		return true
	}
	return false
}

// protocolModel is the sequential specification of the workspace: an
// environment behaves as linearModel says for the devices the default policy
// lets use it and refuses the rest; a role change or removal by an admin
// changes who that is from its linearization point on; Control changes that
// overlap may fork the Control, which blocks every device but an admin until
// an admin's next operation merges it.
func protocolModel(admins int, init protocolState) porcupine.Model {
	admin := func(d int) bool { return d < admins }
	m := porcupine.NondeterministicModel{
		Init: func() []any { return []any{protocolNode{init, init.String()}} },
		Step: func(state, input, output any) []any {
			in := input.(protocolInput)
			next := protocolStep(state.(protocolNode).state, in, output.(linearOutput), admin)
			nodes := make([]any, 0, len(next))
			seen := map[string]bool{}
			for _, s := range next {
				if in.Barrier {
					s = s.clone()
					for env, es := range s.Envs {
						s.Envs[env] = es.settle(in.Return)
					}
					if s.ControlUntil <= in.Return {
						s.ControlUntil = 0
					}
					// Every change a write raced has returned by now.
					s.Shadows = nil
				}
				n := protocolNode{s, s.String()}
				if !seen[n.key] {
					seen[n.key] = true
					nodes = append(nodes, n)
				}
			}
			return nodes
		},
		Equal: func(a, b any) bool { return a.(protocolNode).key == b.(protocolNode).key },
		Hash: func(state any) uint64 {
			h := fnv.New64a()
			_, _ = h.Write([]byte(state.(protocolNode).key))
			return h.Sum64()
		},
		DescribeOperation: func(input, output any) string {
			in, out := input.(protocolInput), output.(linearOutput)
			text := in.Kind
			switch in.Kind {
			case "grant", "revoke":
				text += fmt.Sprintf(" %s to %d", in.Role, in.Target)
			case "remove", "approve":
				text += fmt.Sprintf(" %d", in.Target)
			case "restart", "request":
			default:
				text += " " + in.Env
				if in.Key != "" && in.Kind != "read" && in.Kind != "compact" {
					text += " " + in.Key
				}
				if in.Kind == "set" || in.Kind == "file" || in.Kind == "crash" || in.Kind == "resolve" {
					text += "=" + in.Value
				}
			}
			if in.Revoked {
				text += " (revoked)"
			}
			if in.Method != "" {
				text += fmt.Sprintf(" [%s %s #%d]", in.Method, in.Fault, in.At)
			}
			switch {
			case out.Code != "":
				text += " -> " + out.Code
			case out.Values != nil:
				text += fmt.Sprintf(" -> %v", out.Values)
			case out.Conflicts != nil:
				text += fmt.Sprintf(" saw %v", out.Conflicts)
			}
			return text
		},
		DescribeState: func(state any) string { return state.(protocolNode).key },
	}
	return m.ToModel()
}

// linearOf is the call the environment model sees for a protocol call.
func linearOf(in protocolInput) linearInput {
	op := LinearOp{Kind: in.Kind, Key: in.Key, Value: in.Value}
	switch in.Kind {
	case "file":
		op.Kind, op.Key = "set", fileModelPrefix+in.Key
	case "unfile":
		op.Kind, op.Key = "delete", fileModelPrefix+in.Key
	case "crash":
		op.Kind = "set"
	}
	return linearInput{LinearOp: op, Call: in.Call, Return: in.Return, Racing: in.Racing, Escaping: in.Escaping}
}

func protocolStep(s protocolState, in protocolInput, out linearOutput, admin func(int) bool) []protocolState {
	actor := in.Client
	if in.Kind == "restart" {
		if out.Code == "" {
			return []protocolState{s}
		}
		return nil
	}
	if in.Kind == "request" {
		// A removed device asks to join again; any other device's request
		// changes nothing it is asked about.
		if out.Code != "" {
			return nil
		}
		next := s.clone()
		if s.removed(actor) && !slices.Contains(s.Requested, actor) {
			next.Requested = append(next.Requested, actor)
			slices.Sort(next.Requested)
		}
		return []protocolState{next}
	}
	if s.removed(actor) {
		// A removed device that finds the Control forked cannot tell
		// whether the branch that removed it stands.
		forked := (s.Forked || in.Call < s.ControlUntil) && out.Code == string(apperr.CodeControlForked)
		if denied(out.Code) || forked || out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	if s.Forked && !admin(actor) {
		if out.Code == string(apperr.CodeControlForked) || out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	control := in.Kind == "grant" || in.Kind == "revoke" || in.Kind == "remove" || in.Kind == "approve"
	if out.Code == string(apperr.CodeControlForked) && (!control || !admin(actor)) {
		// A Control change that forked the Control joins it again before
		// it returns; until then, a device that is not an admin finds the
		// fork. The model forks only from the change's linearization point
		// on, so an operation overlapping such a change may see it. An
		// admin joins the fork itself, but while another admin's change is
		// still joining it too, the two joins may fork again each time it
		// looks: it gives up (having joined or not) and the next operation
		// joins.
		if in.Call >= s.ControlUntil {
			return nil
		}
		if !admin(actor) {
			return []protocolState{s}
		}
		joined := s.clone()
		joined.Forked = false
		return []protocolState{s, joined}
	}
	// Every operation of an admin merges a forked Control first, unless it
	// started before the change that forked it returned and so may not have
	// seen the fork.
	merged := func(states []protocolState) []protocolState {
		if !admin(actor) || !s.Forked {
			return states
		}
		var all []protocolState
		for _, st := range states {
			// It decides by the fork it found: whether it could have
			// missed the change that forked it, or died before its join
			// was stored.
			if in.Call < s.ControlUntil || out.Code == "crash" {
				all = append(all, st)
			}
			st = st.clone()
			st.Forked = false
			all = append(all, st)
		}
		return all
	}
	switch in.Kind {
	case "grant", "revoke", "remove", "approve":
		return merged(controlStep(s, in, out, admin))
	}
	env := in.Env
	write := in.Kind != "read"
	allowed := s.reads(actor, env)
	if write {
		allowed = s.writes(actor, env)
	}
	if in.Kind == "compact" {
		allowed = allowed && admin(actor)
	}
	if !allowed {
		// An environment a device may not read does not exist to it.
		// A reader that may not write is refused or, by its name, not
		// found.
		hidden := out.Code == string(apperr.CodeEnvironmentMissing)
		// A write that raced the change is refused by name: it found the
		// environment before the change hid it.
		refused := (s.reads(actor, env) || in.Revoked) && out.Code == string(apperr.CodeAccessDenied)
		if hidden || refused || out.Code == "crash" {
			return merged([]protocolState{s})
		}
		return nil
	}
	if in.Revoked && write && (out.Code == string(apperr.CodeAccessDenied) || out.Code == string(apperr.CodeNotMember)) {
		// The write may have landed beside the change that took its right
		// away, which did not vouch for it: readers may see it until the
		// change, which then sets it aside. Model it as a revoked write
		// that may not have taken effect.
		out = linearOutput{}
	}
	unshared := in.Granted || slices.Contains(s.Unshared[actor], env)
	if out.Code == string(apperr.CodeKeyNotShared) || unshared && out.Code == string(apperr.CodeEnvironmentMissing) {
		// Nothing was read or published. Only a device whose key a grant
		// may not have wrapped yet sees this; until it can open the
		// environment, it may not know its name either.
		if unshared {
			return merged([]protocolState{s})
		}
		return nil
	}
	if denied(out.Code) {
		return nil
	}
	lin := linearOf(in)
	es := s.Envs[env]
	var envStates []any
	switch {
	case out.Code == "crash" && lin.Kind == "read":
		envStates = []any{es}
	case out.Code == "crash":
		// The device died, or storage failed, somewhere in the write: it
		// published or not.
		envStates = append([]any{es}, linearStep(es, lin, linearOutput{})...)
	case out.Code == string(apperr.CodeFileMissing) && in.Kind == "unfile":
		if es.missed(lin) && !es.present(lin.Key) {
			envStates = []any{es}
		}
	default:
		envStates = linearStep(es, lin, out)
		if in.Revoked && out.Code == "" && write {
			envStates = append(envStates, es)
		}
	}
	states := make([]protocolState, 0, len(envStates))
	for _, e := range envStates {
		st := s.clone()
		st.Envs[env] = e.(linearState)
		if write && in.Kind != "compact" && out.Code == "" && (in.Kind != "resolve" || len(out.Conflicts) > 0) {
			// A write wraps its key for every current reader; a resolve
			// that found no conflict only read.
			st.share(env)
		}
		if in.Kind == "compact" {
			// A compaction publishes a Control that lists its record, even
			// one that then fails, so it may fork the Control like a role
			// change.
			states = append(states, controlChanged(st, in)...)
			continue
		}
		if in.Revoked && write {
			if post := e.(linearState).String(); post != es.String() {
				value := lin.Value
				if lin.Kind == "delete" {
					value = deleted
				}
				st.Shadows = append(st.Shadows, shadow{Device: actor, Env: env, Pre: es, Post: post, Key: lin.Key, Value: value})
			}
		}
		states = append(states, st)
	}
	return merged(states)
}

// controlStep is a role change or removal: only an admin may make one, and
// an environment's role only an admin who reads that environment.
func controlStep(s protocolState, in protocolInput, out linearOutput, admin func(int) bool) []protocolState {
	actor := in.Client
	scoped := in.Role == "viewer" || in.Role == "editor"
	if !admin(actor) || scoped && !s.reads(actor, vaultEnv) {
		if denied(out.Code) || out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	// A change published beside another that the join keeps over it (the
	// removal of its target, a later change of the same role) is left out
	// of the join, which the admin made: it hears of the fork. So does one
	// that published while the other admin's change was still joining, and
	// found the fork still there when it asked whether the join kept it:
	// that join may keep it or not.
	if out.Code == string(apperr.CodeControlForked) {
		if in.Call >= s.ControlUntil {
			return nil
		}
		// The fork may also still be there for the next admin to join.
		var states []protocolState
		for _, st := range controlStep(s, in, linearOutput{Code: "crash"}, admin) {
			st = st.clone()
			st.ControlUntil = max(s.ControlUntil, in.Return)
			joined := st.clone()
			joined.Forked = false
			states = append(states, st, joined)
		}
		return states
	}
	if in.Kind == "approve" {
		return approveStep(s, in, out, actor)
	}
	if s.removed(in.Target) {
		// Removing a removed device again only finishes its
		// re-encryption (wasPrincipal); a role change is refused.
		// It also drops the join request the device sent since.
		again := in.Kind == "remove" && (out.Code == "" || out.Code == string(apperr.CodeReencryptIncomplete) || out.Code == "crash")
		if again && slices.Contains(s.Requested, in.Target) {
			next := s.clone()
			next.Requested = slices.DeleteFunc(next.Requested, func(d int) bool { return d == in.Target })
			if out.Code == "crash" {
				return []protocolState{s, next}
			}
			return []protocolState{next}
		}
		if out.Code == string(apperr.CodeInvalidArgument) || out.Code == "crash" || again {
			return []protocolState{s}
		}
		return nil
	}
	if out.Code == string(apperr.CodeConflict) {
		// The members changed while a removal looked: it published nothing.
		return []protocolState{s}
	}
	switch apperr.Code(out.Code) {
	case "", apperr.CodeReencryptIncomplete, apperr.CodeRemovalWriteRace, "crash":
	default:
		return nil
	}
	next := s.clone()
	roles := slices.DeleteFunc(slices.Clone(next.Roles[in.Target]), func(r string) bool { return r == in.Role })
	switch in.Kind {
	case "grant":
		roles = append(roles, in.Role)
		slices.Sort(roles)
		next.Roles[in.Target] = roles
		if env := grantedEnv(in.Role); out.Code != "" && !s.reads(in.Target, env) && next.reads(in.Target, env) {
			next.Unshared[in.Target] = append(next.Unshared[in.Target], env)
		}
	case "revoke":
		next.Roles[in.Target] = roles
	case "remove":
		delete(next.Roles, in.Target)
		next.Removed = append(next.Removed, in.Target)
		slices.Sort(next.Removed)
		next.Requested = slices.DeleteFunc(next.Requested, func(d int) bool { return d == in.Target })
	}
	if out.Code == "" {
		// A completed change wraps the key of every environment its author
		// reads for every reader.
		for _, env := range []string{defaultEnv, vaultEnv} {
			if next.reads(actor, env) {
				next.share(env)
			}
		}
	}
	states := controlChanged(next, in)
	// The change may set aside a write of the device it is about that
	// raced it, if nothing was written on top of that write since.
	for _, sh := range s.Shadows {
		if sh.Device != in.Target || in.Kind == "grant" ||
			in.Kind == "revoke" && (in.Role == "viewer" || in.Role == "member" && sh.Env != defaultEnv || in.Role == "editor" && sh.Env != vaultEnv) {
			continue
		}
		for _, st := range slices.Clone(states) {
			if st.Envs[sh.Env].String() == sh.Post {
				alt := st.clone()
				alt.Envs[sh.Env] = sh.Pre
				states = append(states, alt)
				continue
			}
			k := st.Envs[sh.Env][sh.Key]
			if len(k.Candidates) == 1 && k.Candidates[0] == sh.Value {
				// Writes beside it, of other keys, stay: only its key
				// goes back.
				alt := st.clone()
				env := maps.Clone(alt.Envs[sh.Env])
				if pre, ok := sh.Pre[sh.Key]; ok {
					env[sh.Key] = pre
				} else {
					delete(env, sh.Key)
				}
				alt.Envs[sh.Env] = env
				states = append(states, alt)
				continue
			}
			// A write that forked beside the set-aside one leaves a
			// conflict that loses the set-aside value.
			if len(k.Candidates) > 1 && slices.Contains(k.Candidates, sh.Value) {
				n := k
				n.Candidates = slices.DeleteFunc(slices.Clone(k.Candidates), func(v string) bool { return v == sh.Value })
				alt := st.clone()
				alt.Envs[sh.Env] = alt.Envs[sh.Env].with(sh.Key, n)
				states = append(states, alt)
			}
		}
	}
	if out.Code == "crash" {
		// Storage failed somewhere in the change: it published its Control
		// (and may have wrapped no key for a new reader) or not. Unpublished,
		// it set nothing aside.
		states = append(states, s)
	}
	return states
}

// controlChanged is s after a Control change made by in: a change that
// started before the latest one returned may have published beside it, so
// the Control forked, or the later one saw the earlier.
func controlChanged(s protocolState, in protocolInput) []protocolState {
	forked := in.Call < s.ControlUntil
	s.ControlUntil = max(s.ControlUntil, in.Return)
	if !forked || s.Forked {
		return []protocolState{s}
	}
	f := s.clone()
	f.Forked = true
	return []protocolState{s, f}
}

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
	states := controlChanged(next, in)
	if out.Code == "crash" {
		states = append(states, s)
	}
	return states
}
