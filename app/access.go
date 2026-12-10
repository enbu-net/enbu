package app

import (
	"context"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// decisionAt is what the policy of Control c decides. It answers for an
// environment c does not list yet as for policy.UnlistedEnv: unlabeled, as
// it will be once a change names it. Evaluating is deterministic, so a
// session evaluates each Control once.
func (s *session) decisionAt(c *wsp.Verified) (*policy.Decision, error) {
	if d, ok := s.decisions[c.Digest]; ok {
		return d, nil
	}
	d, err := c.Decision()
	if err != nil {
		return nil, wspError(err)
	}
	if s.decisions == nil {
		s.decisions = map[digest.Digest]*policy.Decision{}
	}
	s.decisions[c.Digest] = d
	return d, nil
}

// readers are the devices the current policy lets read resource: the ones a
// new key bundle of resource is wrapped for.
func (s *session) readers(resource string) ([]wsp.Principal, error) {
	d, err := s.decisionAt(s.head)
	if err != nil {
		return nil, err
	}
	var out []wsp.Principal
	for _, p := range s.head.Principals {
		if d.Allowed(string(p.ID), policy.EnvRead, policy.Target{Env: resource}) {
			out = append(out, p)
		}
	}
	return out, nil
}

// canRead reports whether the current policy lets this device read resource.
func (s *session) canRead(resource string) (bool, error) {
	readers, err := s.readers(resource)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(readers, func(p wsp.Principal) bool { return p.ID == s.self() }), nil
}

// mayWrite reports whether the current policy lets this device write resource.
func (s *session) mayWrite(resource string) (bool, error) {
	d, err := s.decisionAt(s.head)
	if err != nil {
		return false, err
	}
	return d.Allowed(string(s.self()), policy.EnvWrite, policy.Target{Env: resource}), nil
}

// requireWrite stops a write the current policy does not allow, before any
// key or revision is published.
func (s *session) requireWrite(resource string) error {
	ok, err := s.mayWrite(resource)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.New(apperr.CodeAccessDenied, "you may not change this environment", nil)
	}
	return nil
}

// authorMayWrite reports whether st's author may write its resource under
// every Control from the one st names to the current one: a revision is
// accepted only from someone allowed to write when they wrote it and ever
// since, so a revision a revocation set aside, because no writer took it
// over, does not come back when its author may write again.
func (s *session) authorMayWrite(st *wsp.VerifiedState) (bool, error) {
	return s.authority(st.Resource).Current(authored(st), string(s.head.Digest))
}

// mayWriteBetween reports whether device could write resource from control to
// head (protocol.Authority.MayWriteBetween).
func (s *session) mayWriteBetween(control, head digest.Digest, device signing.DeviceID, resource string) (bool, error) {
	return s.authority(resource).MayWriteBetween(string(control), string(head), string(device))
}

// listTakeovers makes next vouch for every head this device trusts whose
// author next takes the right to write away: readers then keep exactly those
// heads, whatever they had seen, and set aside any other revision of that
// author's, so every device decides alike. A head trusted only because an
// earlier Control vouched for it stays vouched for by that one. The heads are
// signed revisions this device verified: it need not read an environment to
// vouch for its heads.
func (s *session) listTakeovers(ctx context.Context, next *wsp.Control) error {
	next.Takeovers = nil
	targets, _, err := s.environmentResources(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		sv, err := s.loadResource(ctx, t.resource)
		if IsNotFoundError(err) {
			continue
		}
		if err != nil {
			return err
		}
		heads, err := s.takeoverHeads(sv, next, t.resource)
		if err != nil {
			return err
		}
		if len(heads) > 0 {
			slices.Sort(heads)
			next.Takeovers = append(next.Takeovers, wsp.TakeoverSet{Resource: t.resource, Heads: heads})
		}
	}
	slices.SortFunc(next.Takeovers, func(a, b wsp.TakeoverSet) int { return strings.Compare(a.Resource, b.Resource) })
	return nil
}

// vouched reports whether the Control that took the right to write from h's
// author vouches for h, or for a revision of sv built on h
// (protocol.Authority.Vouched).
func (s *session) vouched(sv *wsp.StateView, h *wsp.VerifiedState) (bool, error) {
	return s.authority(h.Resource).Vouched(authored(h), string(s.head.Digest), coversIn(sv, h))
}

// keptByCompaction reports whether h is a floor of a compaction record the
// Control lists that counted when a Control first listed it
// (protocol.Authority.KeptByCompaction).
func (s *session) keptByCompaction(sv *wsp.StateView, h *wsp.VerifiedState) (bool, error) {
	floorOf := func(record string) (string, bool) {
		floor, ok := sv.Compacted.FloorOf[digest.Digest(record)]
		return string(floor), ok
	}
	return s.authority(h.Resource).KeptByCompaction(authored(h), string(s.head.Digest), digestStrings(sv.Compacted.Floors), floorOf, coversIn(sv, h))
}

// coversIn reports whether a listed revision of sv is h or built on it.
func coversIn(sv *wsp.StateView, h *wsp.VerifiedState) func(listed string) bool {
	return func(listed string) bool { return sv.Graph.Ancestors(digest.Digest(listed))[h.Digest] }
}
