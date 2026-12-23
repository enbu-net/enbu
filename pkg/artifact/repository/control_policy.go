package repository

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
)

func (c *Control) validate() error {
	if len(c.Members) > 4096 || len(c.Bindings) > 4096 || len(c.Spaces) > 4096 || len(c.Parents) > 4096 || len(c.Grants) > 4096 {
		return artifact.ErrInvalid
	}
	if c.Kind != controlKind || c.Version != wireVersion || !artifact.UniqueDigests(c.Parents) || !artifact.UniqueDigests(c.Grants) || len(c.Members) == 0 || len(c.Policy) == 0 || c.Bindings == nil || c.Spaces == nil {
		return artifact.ErrInvalid
	}
	for i := range c.Members {
		p := &c.Members[i]
		id, err := authorID(p.signingKey())
		if err != nil || id != p.Device || i > 0 && artifact.CompareDigest(c.Members[i-1].Device, p.Device) >= 0 {
			return artifact.ErrInvalid
		}
		if _, err := age.ParseRecipient(p.Recipient); err != nil {
			return artifact.ErrInvalid
		}
	}
	for i := range c.Spaces {
		s := &c.Spaces[i]
		if s.Keys == (artifact.Digest{}) || s.Labels == nil || i > 0 && bytes.Compare(c.Spaces[i-1].Scope[:], s.Scope[:]) >= 0 {
			return artifact.ErrInvalid
		}
	}
	for i, b := range c.Bindings {
		if !policy.ValidRoleName(b.Role) || c.principal(b.Device) == nil || b.Scope != nil && c.space(*b.Scope) == nil || i > 0 && compareBinding(c.Bindings[i-1], b) >= 0 {
			return artifact.ErrInvalid
		}
	}
	return nil
}

func compareBinding(a, b Binding) int {
	if order := artifact.CompareDigest(a.Device, b.Device); order != 0 {
		return order
	}
	if order := strings.Compare(a.Role, b.Role); order != 0 {
		return order
	}
	// Scope names are fixed-width lowercase hex. Comparing the original
	// bytes gives that same ordering without allocating two strings.
	switch {
	case a.Scope == nil && b.Scope == nil:
		return 0
	case a.Scope == nil:
		return -1
	case b.Scope == nil:
		return 1
	default:
		return bytes.Compare(a.Scope[:], b.Scope[:])
	}
}

func bindingScope(b Binding) string {
	if b.Scope == nil {
		return ""
	}
	return scopeName(*b.Scope)
}

func (c *Control) roster() policy.Roster {
	roster := policy.Roster{
		Devices:  make([]policy.Device, 0, len(c.Members)),
		Bindings: make([]policy.Binding, 0, len(c.Bindings)),
		Envs:     make([]policy.Env, 0, len(c.Spaces)),
	}
	for _, p := range c.Members {
		id := deviceName(p.Device)
		roster.Devices = append(roster.Devices, policy.Device{ID: id, Name: id})
	}
	// Members and bindings are ordered by device after validation.
	// Reuse the already encoded member ID rather than allocating it
	// again for every role binding.
	member := 0
	for _, b := range c.Bindings {
		for member < len(c.Members) && artifact.CompareDigest(c.Members[member].Device, b.Device) < 0 {
			member++
		}
		var id string
		if member < len(c.Members) && c.Members[member].Device == b.Device {
			id = roster.Devices[member].ID
		} else {
			id = deviceName(b.Device)
		}
		roster.Bindings = append(roster.Bindings, policy.Binding{Device: id, Role: b.Role, Env: bindingScope(b)})
	}
	for _, s := range c.Spaces {
		roster.Envs = append(roster.Envs, policy.Env{ID: scopeName(s.Scope), Labels: slices.Sorted(maps.Keys(s.Labels))})
	}
	return roster
}

func (v *VerifiedControl) authorize(ctx context.Context, next *VerifiedControl, author *Principal) error {
	required, err := v.required(next)
	if err != nil {
		return err
	}
	signer := deviceName(author.Device)
	if len(next.control.Parents) > 1 {
		required = append(required, policy.Request{Action: policy.PolicyChange})
	}
	if len(required) == 0 {
		return artifact.ErrAuthority
	}
	if err := policy.CheckWidening(v.decision, next.decision, []string{signer}); err != nil {
		return fmt.Errorf("%w: %w", artifact.ErrAuthority, err)
	}
	return v.allow(ctx, v.changeRoster(next), signer, slices.Compact(required))
}

// An added scope has no previous labels or bindings. To authorize a
// historical scope addition, let the parent's policy address its ID while
// keeping all existing policy inputs (roles, members, and labels) intact.
func (v *VerifiedControl) changeRoster(next *VerifiedControl) policy.Roster {
	roster := v.roster
	if len(next.roster.Envs) == len(roster.Envs) {
		return roster
	}
	roster.Envs = slices.Clone(roster.Envs)
	for i := range next.control.Spaces {
		if v.control.space(next.control.Spaces[i].Scope) == nil {
			roster.Envs = append(roster.Envs, policy.Env{ID: next.roster.Envs[i].ID})
		}
	}
	return roster
}

func (v *VerifiedControl) allow(ctx context.Context, roster policy.Roster, signer string, required []policy.Request) error {
	allowed, err := v.policy.AllowChange(ctx, roster, policy.Change{Required: required, Signers: []string{signer}})
	if err != nil {
		return policyFailure(ctx, err)
	}
	if !allowed {
		return artifact.ErrAuthority
	}
	return nil
}

func (v *VerifiedControl) required(next *VerifiedControl) ([]policy.Request, error) {
	var required []policy.Request
	if !bytes.Equal(v.control.Policy, next.control.Policy) {
		required = append(required, policy.Request{Action: policy.PolicyChange})
	}
	for i := range v.control.Members {
		p := &v.control.Members[i]
		member := next.control.principal(p.Device)
		if member == nil {
			required = append(required, policy.Request{Action: policy.MemberRemove, Target: policy.Target{Device: deviceName(p.Device)}})
		} else if member.Recipient != p.Recipient {
			return nil, artifact.ErrInvalid
		}
	}
	for _, p := range next.control.Members {
		if v.control.principal(p.Device) == nil {
			required = append(required, policy.Request{Action: policy.MemberApprove})
			break
		}
	}
	required = appendBindingChanges(required, next.control.Bindings, v.control.Bindings, policy.RoleAssign)
	required = appendBindingChanges(required, v.control.Bindings, next.control.Bindings, policy.RoleUnassign)
	return v.spaceRequests(next, required)
}

func appendBindingChanges(out []policy.Request, to, from []Binding, action policy.Action) []policy.Request {
	// Both lists are checked to be in canonical order during Control
	// validation. As we visit to in order, the cursor into from never
	// needs to move backwards.
	at := 0
	for _, b := range to {
		for at < len(from) && compareBinding(from[at], b) < 0 {
			at++
		}
		if at == len(from) || compareBinding(from[at], b) != 0 {
			out = append(out, policy.Request{Action: action, Target: policy.Target{Role: b.Role, Env: bindingScope(b)}})
		}
	}
	return out
}

func (v *VerifiedControl) spaceRequests(next *VerifiedControl, out []policy.Request) ([]policy.Request, error) {
	for _, old := range v.control.Spaces {
		if next.control.space(old.Scope) == nil {
			return nil, artifact.ErrInvalid
		}
	}
	for i := range next.control.Spaces {
		s := &next.control.Spaces[i]
		old := v.control.space(s.Scope)
		if old == nil {
			if s.Checkpoint != nil {
				return nil, artifact.ErrInvalid
			}
			out = append(out, policy.Request{Action: policy.EnvCreate})
			continue
		}
		target := policy.Target{Env: scopeName(s.Scope)}
		if !maps.Equal(s.Labels, old.Labels) {
			out = append(out, policy.Request{Action: policy.EnvConfigure, Target: target})
		}
		readersChanged := !slices.Equal(v.decision.Readers(target.Env), next.decision.Readers(target.Env))
		oldWriters := v.decision.Holders(policy.EnvWrite, target)
		nextWriters := next.decision.Holders(policy.EnvWrite, target)
		writerRemoved := writerRemovedFrom(oldWriters, nextWriters)
		checkpointChanged := !sameCheckpoint(s.Checkpoint, old.Checkpoint)
		if readersChanged || writerRemoved || checkpointChanged || s.Keys != old.Keys {
			if s.Keys == old.Keys || s.Checkpoint == nil || !checkpointChanged {
				return nil, artifact.ErrInvalid
			}
			out = append(out, policy.Request{Action: policy.EnvWrite, Target: target})
			if !readersChanged && !writerRemoved {
				out = append(out, policy.Request{Action: policy.HistoryCompact, Target: target})
			}
		}
	}
	if !slices.Equal(v.control.Grants, next.control.Grants) {
		out = append(out, policy.Request{Action: policy.PolicyChange})
	}
	return out, nil
}

// writerRemovedFrom reports whether a writer from the old decision is
// absent from the next decision. Holders returns both lists in device order,
// so one forward cursor is enough.
func writerRemovedFrom(old, next []string) bool {
	at := 0
	for _, id := range old {
		for at < len(next) && next[at] < id {
			at++
		}
		if at == len(next) || next[at] != id {
			return true
		}
	}
	return false
}

func sameCheckpoint(a, b *artifact.Digest) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
