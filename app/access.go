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

type decisionKey struct {
	control  digest.Digest
	resource string
}

// decisionAt is what the policy of Control c decides with resource listed:
// an environment c does not list yet counts as listed and unlabeled, as it
// will be once a change names it. Evaluating is deterministic, so a session
// evaluates each Control once per resource.
func (s *session) decisionAt(c *wsp.Verified, resource string) (*policy.Decision, error) {
	key := decisionKey{c.Digest, resource}
	if d, ok := s.decisions[key]; ok {
		return d, nil
	}
	d, err := c.WithEnv(resource).Decision()
	if err != nil {
		return nil, wspError(err)
	}
	if s.decisions == nil {
		s.decisions = map[decisionKey]*policy.Decision{}
	}
	s.decisions[key] = d
	return d, nil
}

// readers are the devices the current policy lets read resource: the ones a
// new key bundle of resource is wrapped for.
func (s *session) readers(resource string) ([]wsp.Principal, error) {
	d, err := s.decisionAt(s.head, resource)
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
	d, err := s.decisionAt(s.head, resource)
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
// both the Control st names and the current one: a revision is accepted only
// from someone allowed to write when they wrote it and still allowed now.
func (s *session) authorMayWrite(st *wsp.VerifiedState) bool {
	// Every Control in force since the one it names must have let its
	// author write, not only that one and the current one: a revision a
	// revocation set aside, because no writer took it over, must not come
	// back when its author may write again, long after readers dropped it.
	return s.mayWriteSince(st.Control, st.Author, st.Resource)
}

// mayWriteSince reports whether every Control from control to the current one
// lets device write resource.
func (s *session) mayWriteSince(control digest.Digest, device signing.DeviceID, resource string) bool {
	return s.mayWriteBetween(control, s.head.Digest, device, resource)
}

// mayWriteBetween reports whether every Control from control to head lets
// device write resource.
func (s *session) mayWriteBetween(control, head digest.Digest, device signing.DeviceID, resource string) bool {
	key := writerKey{control, head, device, resource}
	if may, ok := s.writers[key]; ok {
		return may
	}
	controls := s.view.Since(control, head)
	may := len(controls) > 0
	for _, c := range controls {
		d, err := s.decisionAt(c, resource)
		if err != nil || !d.Allowed(string(device), policy.EnvWrite, policy.Target{Env: resource}) {
			may = false
			break
		}
	}
	if s.writers == nil {
		s.writers = map[writerKey]bool{}
	}
	s.writers[key] = may
	return may
}

// writerKey names an answer of mayWriteSince: it walks from control up to
// head, which a session that reloads the Control moves.
type writerKey struct {
	control  digest.Digest
	head     digest.Digest
	author   signing.DeviceID
	resource string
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
		var d *policy.Decision
		var heads []digest.Digest
		for _, h := range s.trustedHeads(sv) {
			if !s.headCurrent(h) {
				continue
			}
			if d == nil {
				if d, err = next.WithEnv(t.resource).Decision(); err != nil {
					return wspError(err)
				}
			}
			if _, member := next.Principal(h.Author); !member || !d.Allowed(string(h.Author), policy.EnvWrite, policy.Target{Env: t.resource}) {
				heads = append(heads, h.Digest)
			}
		}
		if len(heads) > 0 {
			slices.Sort(heads)
			next.Takeovers = append(next.Takeovers, wsp.TakeoverSet{Resource: t.resource, Heads: heads})
		}
	}
	slices.SortFunc(next.Takeovers, func(a, b wsp.TakeoverSet) int { return strings.Compare(a.Resource, b.Resource) })
	return nil
}

// vouched reports whether a Control since the one h names vouches for h
// (Control.Takeovers): h's author could write it then, and the Control that
// took that right away listed h.
func (s *session) vouched(h *wsp.VerifiedState) bool {
	controls := s.view.Since(h.Control, s.head.Digest)
	if len(controls) < 2 || !s.wroteWithRight(h, controls) {
		return false
	}
	for _, c := range controls[1:] {
		if _, ok := slices.BinarySearch(c.TakeoverHeads(h.Resource), h.Digest); ok {
			return true
		}
	}
	return false
}

// keptByCompaction reports whether h is the floor of a compaction record the
// Control lists, written by someone allowed to write it then: the admin who
// compacted kept h and removed what came before, so h stands for that
// history whatever happened to its author's right since.
func (s *session) keptByCompaction(sv *wsp.StateView, h *wsp.VerifiedState) bool {
	return slices.Contains(sv.Compacted.Floors, h.Digest) && s.wroteWithRight(h, s.view.Since(h.Control, s.head.Digest))
}

// wroteWithRight reports whether the Control h names, the first of controls,
// let h's author write it.
func (s *session) wroteWithRight(h *wsp.VerifiedState, controls []*wsp.Verified) bool {
	if len(controls) == 0 {
		return false
	}
	d, err := s.decisionAt(controls[0], h.Resource)
	return err == nil && d.Allowed(string(h.Author), policy.EnvWrite, policy.Target{Env: h.Resource})
}
