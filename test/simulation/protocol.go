package simulation

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	agecrypto "filippo.io/age"
	"github.com/anishathalye/porcupine"
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// ProtocolCase widens the linearizability check from the secrets of one
// environment to the workspace: two environments, the open "default" and the
// restricted "vault", files beside variables, role changes and removals by
// one or two admins, and devices that restart or crash mid-write. Rounds run
// concurrent sessions, one per device; between rounds device 0, the founding
// admin, resolves both environments alone.
type ProtocolCase struct {
	// Admins is 1, or 2 when device 1 is an admin too, so two admins can
	// change the Control at once and fork it.
	Admins int
	Rounds [][][]ProtocolOp
	Hold   []string
}

// ProtocolOp is one call in a session. Target is the device a role change or
// removal is about, Role "member" (the workspace), "viewer" or "editor" (of
// the vault). Fault is the storage fault a crash arms for its write.
type ProtocolOp struct {
	Kind, Env, Key, Value string
	Target                int
	Role, Fault           string
}

// The protocol environments: everyone may use the default one; the vault is
// restricted, so only its viewers read it and its editors write it.
const (
	defaultEnv = "default"
	vaultEnv   = "vault"
	// fileKey is the model key of the file at path f0.txt: K0 in a .env is
	// a variable, file:f0 a file of its own.
	fileModelPrefix = "file:"
)

var protocolKinds = []string{"set", "set", "delete", "file", "file", "unfile", "read", "read"}

// GenerateProtocol draws a case of rounds rounds for devices devices.
func GenerateProtocol(seed uint64, devices, rounds int) ProtocolCase {
	r := rand.New(rand.NewPCG(seed, 0x50524f54))
	c := ProtocolCase{Admins: 1}
	if devices >= 3 && r.IntN(2) == 0 {
		c.Admins = 2
	}
	env := func() string {
		if r.IntN(3) == 0 {
			return vaultEnv
		}
		return defaultEnv
	}
	removed := map[int]bool{}
	for round := 0; round < rounds; round++ {
		sessions := make([][]ProtocolOp, devices)
		for d := range sessions {
			for i, n := 0, 1+r.IntN(3); i < n; i++ {
				value := fmt.Sprintf("r%d-d%d-%d", round, d, i)
				op := ProtocolOp{Kind: protocolKinds[r.IntN(len(protocolKinds))], Env: env(), Key: fmt.Sprintf("K%d", r.IntN(2)), Value: value}
				if op.Kind == "file" || op.Kind == "unfile" {
					op.Key = fmt.Sprintf("f%d", r.IntN(2))
				}
				switch x := r.IntN(12); {
				case x == 0:
					op = ProtocolOp{Kind: "restart"}
				case x == 1:
					op.Kind, op.Fault = "crash", []string{"crash-before", "crash-after"}[r.IntN(2)]
				case x <= 4 && d < c.Admins && devices > c.Admins:
					// Admins change the roles of the other devices; they never
					// remove or demote each other, which would discard the
					// branch of a concurrent change of the demoted one.
					target := c.Admins + r.IntN(devices-c.Admins)
					switch y := r.IntN(10); {
					case y == 0 && !removed[target] && len(removed) < devices-c.Admins-1:
						op = ProtocolOp{Kind: "remove", Target: target}
						removed[target] = true
					case y < 5:
						op = ProtocolOp{Kind: []string{"grant", "revoke"}[r.IntN(2)], Target: target, Role: "member"}
					default:
						op = ProtocolOp{Kind: []string{"grant", "revoke"}[r.IntN(2)], Target: target, Role: []string{"viewer", "editor"}[r.IntN(2)]}
					}
				case x == 5 && d == 0:
					op = ProtocolOp{Kind: "compact", Env: env()}
				}
				sessions[d] = append(sessions[d], op)
			}
		}
		// A write racing a change that takes its author's right to write
		// away may be set aside by every reader but one that accepted it,
		// which keeps it until it writes and so brings it back for all:
		// readers then disagree, which this model cannot express. Such a
		// device only reads while that change runs.
		for _, ops := range sessions {
			for _, op := range ops {
				if op.Kind != "remove" && (op.Kind != "revoke" || op.Role == "viewer") {
					continue
				}
				for i, t := range sessions[op.Target] {
					if t.Kind != "read" && t.Kind != "restart" && (op.Kind == "remove" || (op.Role == "member") == (t.Env == defaultEnv)) {
						sessions[op.Target][i] = ProtocolOp{Kind: "read", Env: t.Env}
					}
				}
			}
		}
		c.Rounds = append(c.Rounds, sessions)
		hold := ""
		if r.IntN(2) == 0 {
			hold = "publish"
		}
		c.Hold = append(c.Hold, hold)
	}
	return c
}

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
	fmt.Fprintf(&b, "removed%v forked=%v@%d", s.Removed, s.Forked, s.ControlUntil)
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
			case "remove":
				text += fmt.Sprintf(" %d", in.Target)
			case "restart":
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
	if s.removed(actor) {
		if denied(out.Code) || in.Kind == "crash" && out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	if s.Forked && !admin(actor) {
		if out.Code == string(apperr.CodeControlForked) || in.Kind == "crash" && out.Code == "crash" {
			return []protocolState{s}
		}
		return nil
	}
	if out.Code == string(apperr.CodeControlForked) {
		return nil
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
			if in.Call < s.ControlUntil || in.Kind == "crash" && out.Code == "crash" {
				all = append(all, st)
			}
			st = st.clone()
			st.Forked = false
			all = append(all, st)
		}
		return all
	}
	switch in.Kind {
	case "grant", "revoke", "remove":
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
		refused := s.reads(actor, env) && out.Code == string(apperr.CodeAccessDenied)
		if hidden || refused || out.Code == "crash" {
			return merged([]protocolState{s})
		}
		return nil
	}
	if denied(out.Code) {
		return nil
	}
	if out.Code == string(apperr.CodeKeyNotShared) {
		// Nothing was read or published. Only a device whose key a grant
		// may not have wrapped yet sees this.
		if in.Granted || slices.Contains(s.Unshared[actor], env) {
			return merged([]protocolState{s})
		}
		return nil
	}
	lin := linearOf(in)
	es := s.Envs[env]
	var envStates []any
	switch {
	case out.Code == "crash":
		// The device died somewhere in the write: it published or not.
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
		if write && in.Kind != "compact" && out.Code == "" {
			// A write wraps its key for every current reader.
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
				st.Shadows = append(st.Shadows, shadow{Device: actor, Env: env, Pre: es, Post: post})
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
		if denied(out.Code) {
			return []protocolState{s}
		}
		return nil
	}
	if s.removed(in.Target) {
		if out.Code == string(apperr.CodeInvalidArgument) {
			return []protocolState{s}
		}
		return nil
	}
	if out.Code == string(apperr.CodeConflict) {
		// The members changed while a removal looked: it published nothing.
		return []protocolState{s}
	}
	switch apperr.Code(out.Code) {
	case "", apperr.CodeReencryptIncomplete, apperr.CodeRemovalWriteRace:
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
			}
		}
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

// ProtocolSessions runs c and checks the recorded history with Porcupine
// against protocolModel, then that no device the final Control keeps out of
// an environment can decrypt what was written to it last.
func (w *World) ProtocolSessions(ctx context.Context, c ProtocolCase) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	if len(c.Hold) != len(c.Rounds) {
		return fmt.Errorf("protocol case has %d rounds and %d holds", len(c.Rounds), len(c.Hold))
	}
	if c.Admins < 1 || c.Admins > 2 || c.Admins >= len(w.Devices) {
		return fmt.Errorf("protocol case has %d admins for %d devices", c.Admins, len(w.Devices))
	}
	founder := w.Devices[0].App
	if err := founder.CreateEnvironment(ctx, vaultEnv); err != nil {
		return err
	}
	if err := w.Share(0); err != nil {
		return err
	}
	if err := founder.RestrictEnvironment(ctx, vaultEnv, true); err != nil {
		return err
	}
	init := protocolState{Envs: map[string]linearState{defaultEnv: {}, vaultEnv: {}}, Roles: map[int][]string{}}
	for d := range w.Devices {
		init.Roles[d] = []string{"member"}
	}
	init.Roles[0] = []string{"editor", "member"}
	if c.Admins == 2 {
		if err := founder.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
			return err
		}
	}
	var history []porcupine.Operation
	var now int64
	var mu sync.Mutex
	tick := func() int64 {
		mu.Lock()
		defer mu.Unlock()
		now++
		return now
	}
	record := func(client int, op ProtocolOp, barrier bool) error {
		call := tick()
		out := w.protocolCall(ctx, client, op)
		mu.Lock()
		now++
		history = append(history, porcupine.Operation{ClientId: client, Input: protocolInput{ProtocolOp: op, Client: client, Call: call, Return: now, Barrier: barrier}, Call: call, Output: out, Return: now})
		mu.Unlock()
		return w.Tape.Observe("protocol-op", []any{client, op}, out)
	}
	for _, env := range []string{defaultEnv, vaultEnv} {
		for _, key := range []string{"K0", "K1"} {
			if err := record(0, ProtocolOp{Kind: "set", Env: env, Key: key, Value: "initial"}, true); err != nil {
				return err
			}
		}
	}
	for round, sessions := range c.Rounds {
		for _, session := range sessions {
			for _, op := range session {
				if (op.Kind == "grant" || op.Kind == "revoke" || op.Kind == "remove") && (op.Target < 0 || op.Target >= len(w.Devices)) {
					return fmt.Errorf("round %d: %s targets device %d of %d", round, op.Kind, op.Target, len(w.Devices))
				}
			}
		}
	}
	for round, sessions := range c.Rounds {
		if len(sessions) > len(w.Devices) {
			return fmt.Errorf("round %d has %d sessions for %d devices", round, len(sessions), len(w.Devices))
		}
		devices := make([]int, len(sessions))
		jobs := make([]func(int) error, len(sessions))
		for d, session := range sessions {
			devices[d] = d
			jobs[d] = func(device int) error {
				for _, op := range session {
					if err := record(device, op, false); err != nil {
						return err
					}
				}
				return nil
			}
		}
		results, err := w.runDeviceBatch(ctx, c.Hold[round], devices, jobs)
		if err != nil {
			return err
		}
		for _, err := range results {
			if err != nil {
				return err
			}
		}
		for _, env := range []string{defaultEnv, vaultEnv} {
			if err := record(0, ProtocolOp{Kind: "resolve", Env: env, Value: fmt.Sprintf("resolved-%d", round)}, true); err != nil {
				return err
			}
		}
	}
	// A last write to each environment, after every change of access, so
	// the oracle below can tell whether a device kept out may decrypt it.
	for _, env := range []string{defaultEnv, vaultEnv} {
		if err := record(0, ProtocolOp{Kind: "set", Env: env, Key: "K0", Value: "sealed"}, true); err != nil {
			return err
		}
		if code := history[len(history)-1].Output.(linearOutput).Code; code != "" {
			return fmt.Errorf("sealing %s: %s", env, code)
		}
	}
	for d := range w.Devices {
		for _, env := range []string{defaultEnv, vaultEnv} {
			if err := record(d, ProtocolOp{Kind: "read", Env: env}, true); err != nil {
				return err
			}
		}
	}
	markProtocol(history)
	model := protocolModel(c.Admins, init)
	result, info := porcupine.CheckOperationsVerbose(model, history, time.Minute)
	if err := w.Tape.Observe("protocol-check", len(history), string(result)); err != nil {
		return err
	}
	switch result {
	case porcupine.Ok:
	case porcupine.Illegal:
		detail := fmt.Errorf("history of %d operations has no linearization%s", len(history), stuck(model, history, info))
		if path, err := saveVisualization(model, info, w.Tape.Recording.Seed); err == nil {
			detail = fmt.Errorf("%w; visualization: %s", detail, path)
		}
		if path, err := saveHistory(model, history, w.Tape.Recording.Seed); err == nil {
			detail = fmt.Errorf("%w; history: %s", detail, path)
		}
		return &Violation{Kind: "linearizability/protocol", Detail: detail}
	default:
		return fmt.Errorf("protocol linearizability check of %d operations did not finish", len(history))
	}
	if err := w.checkSealed(ctx); err != nil {
		var violation *Violation
		if errors.As(err, &violation) {
			if path, err := saveHistory(model, history, w.Tape.Recording.Seed); err == nil {
				violation.Detail = fmt.Errorf("%w; history: %s", violation.Detail, path)
			}
		}
		return err
	}
	return nil
}

// markProtocol sets Racing and Escaping as markRacing does, for compactions
// of the same environment, and Revoked on every write that overlaps a change
// taking its author's right to write that environment away.
func markProtocol(history []porcupine.Operation) {
	for i, op := range history {
		in := op.Input.(protocolInput)
		for _, c := range history {
			cin := c.Input.(protocolInput)
			if c.ClientId == op.ClientId || c.Call >= op.Return || op.Call >= c.Return {
				continue
			}
			if cin.Kind == "compact" && cin.Env == in.Env {
				in.Racing = true
				in.Escaping = in.Escaping || c.Output.(linearOutput).Code == ""
			}
			if cin.Target == op.ClientId && changedAccess(c.Output.(linearOutput).Code) && (cin.Kind == "remove" ||
				cin.Kind == "revoke" && (cin.Role == "member" && in.Env == defaultEnv || cin.Role == "editor" && in.Env == vaultEnv)) {
				in.Revoked = true
			}
			if cin.Target == op.ClientId && cin.Kind == "grant" && changedAccess(c.Output.(linearOutput).Code) && grantedEnv(cin.Role) == in.Env {
				in.Granted = true
			}
		}
		history[i].Input = in
	}
}

// changedAccess reports whether a role change or removal that returned code
// may have published its Control.
func changedAccess(code string) bool {
	switch apperr.Code(code) {
	case "", apperr.CodeReencryptIncomplete, apperr.CodeRemovalWriteRace:
		return true
	}
	return false
}

// protocolCall runs op on device and reduces the result to what the model
// checks.
func (w *World) protocolCall(ctx context.Context, device int, op ProtocolOp) linearOutput {
	d := w.Devices[device]
	var out linearOutput
	var err error
	target := func() string { return w.Devices[op.Target].ID }
	scope := func() string {
		if op.Role == "member" {
			return ""
		}
		return vaultEnv
	}
	switch op.Kind {
	case "restart":
		w.Restart(device)
		return out
	case "crash":
		d.Store.Arm(Fault{Method: "publish", At: 1, Mode: op.Fault})
		err = catchCrash(func() error {
			_, err := d.App.ImportSecrets(ctx, app.Env(op.Env), map[string]string{op.Key: op.Value}, true)
			return err
		})
		d.Store.Arm(Fault{})
		if errors.Is(err, ErrCrash) {
			w.Restart(device)
		}
	case "set":
		_, err = d.App.ImportSecrets(ctx, app.Env(op.Env), map[string]string{op.Key: op.Value}, true)
	case "delete":
		err = d.App.DeleteSecret(ctx, app.Env(op.Env), op.Key)
	case "file":
		err = d.App.AddFile(ctx, app.Env(op.Env), op.Key+".txt", []byte("V="+op.Value+"\n"))
	case "unfile":
		err = d.App.RemoveFiles(ctx, app.Env(op.Env), []string{op.Key + ".txt"})
	case "compact":
		_, err = d.App.CompactHistory(ctx, op.Env, 1)
	case "grant", "revoke":
		err = d.App.SetRole(ctx, target(), op.Role, scope(), op.Kind == "grant")
	case "remove":
		err = d.App.RemoveMember(ctx, target())
	case "read":
		out.Values, err = w.protocolRead(ctx, device, op.Env)
	case "resolve":
		lin := w.linearResolve(ctx, device, op.Env, op.Value)
		return lin
	default:
		err = fmt.Errorf("unknown protocol operation %q", op.Kind)
	}
	out.Code = ErrorCode(err)
	return out
}

// protocolRead is every variable of env's .env and every file, as file:NAME
// for the file NAME.txt holding V=value.
func (w *World) protocolRead(ctx context.Context, device int, env string) (map[string]string, error) {
	pulled, err := w.Devices[device].App.PullSecretsData(ctx, env)
	if err != nil {
		return nil, err
	}
	values := maps.Clone(pulled.Secrets)
	if values == nil {
		values = map[string]string{}
	}
	for _, f := range pulled.Files {
		name, ok := strings.CutSuffix(f.Path, ".txt")
		if !ok {
			continue
		}
		vars, err := pulled.Variables(f.Path)
		if err != nil {
			return nil, err
		}
		values[fileModelPrefix+name] = vars["V"]
	}
	return values, nil
}

// linearResolve is linearCall's resolve for env.
func (w *World) linearResolve(ctx context.Context, device int, env, value string) linearOutput {
	a := w.Devices[device].App
	var out linearOutput
	set, err := a.ListConflicts(ctx, env)
	if err == nil && len(set.Conflicts) > 0 {
		out.Conflicts = map[string][]string{}
		choices := make([]app.SecretChoice, 0, len(set.Conflicts))
		for _, conflict := range set.Conflicts {
			key, file := conflictKey(conflict.Key)
			var candidates []string
			for _, candidate := range conflict.Candidates {
				switch {
				case candidate.Deleted:
					candidates = append(candidates, deleted)
				case file:
					candidates = append(candidates, fileValue(candidate.Value))
				default:
					candidates = append(candidates, candidate.Value)
				}
			}
			slices.Sort(candidates)
			out.Conflicts[key] = candidates
			choice := app.SecretChoice{Key: conflict.Key, Value: value}
			if file {
				choice.Value = base64.StdEncoding.EncodeToString([]byte("V=" + value + "\n"))
			}
			choices = append(choices, choice)
		}
		err = a.ResolveSecrets(ctx, env, set.Heads, choices)
	}
	out.Code = ErrorCode(err)
	return out
}

// conflictKey is the model key of a conflicted key: file:NAME for the file
// NAME.txt, whose key the app lists as stored.
func conflictKey(key string) (string, bool) {
	path, ok := strings.CutPrefix(key, "enbu:file:")
	if !ok {
		return key, false
	}
	return fileModelPrefix + strings.TrimSuffix(path, ".txt"), true
}

// fileValue is the value V of a stored file's content, V=value.
func fileValue(stored string) string {
	b, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "<undecodable>"
	}
	v, ok := strings.CutPrefix(strings.TrimSuffix(string(b), "\n"), "V=")
	if !ok {
		return "<unparsed " + string(b) + ">"
	}
	return v
}

// checkSealed is the confidentiality oracle: no device the final Control
// lets not read an environment may decrypt the head device 0 wrote to it
// last, after every change of access.
func (w *World) checkSealed(ctx context.Context) error {
	founder := w.Devices[0]
	cfg, err := config.LoadProjectFrom(founder.App.RepositoryDir)
	if err != nil {
		return err
	}
	view, err := wsp.LoadControl(ctx, founder.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	for _, env := range []string{defaultEnv, vaultEnv} {
		resource, err := w.resourceOf(ctx, founder.App, env)
		if err != nil {
			return err
		}
		states, err := wsp.LoadStates(ctx, founder.Store, view, cfg.WorkspaceID, resource)
		if err != nil {
			return err
		}
		for i, d := range w.Devices {
			may, err := w.mayRead(ctx, i, env)
			if err != nil || may {
				if err != nil {
					return err
				}
				continue
			}
			id, err := d.Keys.Load(cfg.WorkspaceID)
			if err != nil {
				return err
			}
			checked := 0
			for _, head := range states.Heads {
				// A head of a device that may no longer write it is set
				// aside by every reader, and was written before its author
				// lost access; only what readers take counts.
				if head.Author != signing.DeviceID(w.Devices[0].ID) {
					continue
				}
				checked++
				_, err := decryptWith(ctx, founder.Store, view, head, id.Identity)
				var noMatch *agecrypto.NoIdentityMatchError
				if err == nil {
					_ = id.Close()
					return &Violation{Kind: "confidentiality/" + env, Detail: fmt.Errorf("device %d, which may not read %s, decrypted its head %s", i, env, head.Digest)}
				}
				if !errors.As(err, &noMatch) {
					_ = id.Close()
					return fmt.Errorf("checking whether device %d decrypts %s head %s: %w", i, env, head.Digest, err)
				}
			}
			_ = id.Close()
			if checked == 0 {
				return fmt.Errorf("%s has no head of the founder's seal to check", env)
			}
		}
	}
	return nil
}
