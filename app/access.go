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
// both the Control st names and the current one: a revision is accepted only
// from someone allowed to write when they wrote it and still allowed now.
func (s *session) authorMayWrite(st *wsp.VerifiedState) (bool, error) {
	// Every Control in force since the one it names must have let its
	// author write, not only that one and the current one: a revision a
	// revocation set aside, because no writer took it over, must not come
	// back when its author may write again, long after readers dropped it.
	return s.mayWriteSince(st.Control, st.Author, st.Resource)
}

// mayWriteSince reports whether every Control from control to the current one
// lets device write resource.
func (s *session) mayWriteSince(control digest.Digest, device signing.DeviceID, resource string) (bool, error) {
	return s.mayWriteBetween(control, s.head.Digest, device, resource)
}

// mayWriteBetween reports whether device could write resource from control to
// head: both let it, and no Control in force between them took the right
// away.
func (s *session) mayWriteBetween(control, head digest.Digest, device signing.DeviceID, resource string) (bool, error) {
	key := writerKey{control, head, device, resource}
	if may, ok := s.writers[key]; ok {
		return may, nil
	}
	controls := s.view.Since(control, head)
	may := len(controls) > 0
	for i, c := range controls {
		lost, err := s.lostWrite(c, i == 0 || c.Digest == head, control, device, resource)
		if err != nil {
			return false, err
		}
		if lost {
			may = false
			break
		}
	}
	if s.writers == nil {
		s.writers = map[writerKey]bool{}
	}
	s.writers[key] = may
	return may, nil
}

// lostWrite reports whether c ends device's right to write resource: c does
// not let device write, and c is an end of the walk, which must both let it,
// or a Control c follows did. A Control beside the one a revision names, on
// a branch that never gave the device the right, takes nothing away: an admin
// changing something else at the same time must not set aside what a writer
// wrote under a role another branch gave it.
func (s *session) lostWrite(c *wsp.Verified, end bool, control digest.Digest, device signing.DeviceID, resource string) (bool, error) {
	if may, err := s.mayWriteAt(c, device, resource); err != nil || may {
		return false, err
	}
	if end {
		return true, nil
	}
	for _, p := range s.rightGivers(c, control) {
		parent, ok := s.view.Get(p)
		if !ok {
			return true, nil
		}
		if may, err := s.mayWriteAt(parent, device, resource); err != nil || may {
			return may, err
		}
	}
	return false, nil
}

// rightGivers are the parents of c whose right to write c ends when it does
// not give it itself. A Control that follows control ends what any parent
// gave, a discarded branch's too: a join that drops the branch which gave
// the right is where the right ends, and stays so when a later Control gives
// it again. A Control beside control, such as another resolution of the same
// fork, ends only what the parents its history counts gave: the branch it
// discarded is one the resolution control follows may have kept. The base a
// resolution is compared with is no parent of it, and what was taken between
// the base and a parent is that branch's to answer for.
func (s *session) rightGivers(c *wsp.Verified, control digest.Digest) []digest.Digest {
	if s.view.Since(control, c.Digest) != nil {
		return c.Parents
	}
	counted := s.view.CountedParents(c)
	return slices.DeleteFunc(slices.Clone(c.Parents), func(p digest.Digest) bool { return !slices.Contains(counted, p) })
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

// takeoverHeads are the heads of resource this device trusts whose author
// next no longer lets write it.
func (s *session) takeoverHeads(sv *wsp.StateView, next *wsp.Control, resource string) ([]digest.Digest, error) {
	trusted, err := s.trustedHeads(sv)
	if err != nil {
		return nil, err
	}
	var d *policy.Decision
	var heads []digest.Digest
	for _, h := range trusted {
		current, err := s.headCurrent(h)
		if err != nil {
			return nil, err
		}
		if !current {
			continue
		}
		if d == nil {
			if d, err = next.Decision(); err != nil {
				return nil, wspError(err)
			}
		}
		if _, member := next.Principal(h.Author); !member || !d.Allowed(string(h.Author), policy.EnvWrite, policy.Target{Env: resource}) {
			heads = append(heads, h.Digest)
		}
	}
	return heads, nil
}

// vouched reports whether the Control that took the right to write from h's
// author, since the one h names, vouches for h (Control.Takeovers). Any device
// that may change the Control at all can list any head, so a listing counts
// only where it says what the history shows. When concurrent changes each
// took the right away, every one of them must list h: one of them alone
// would let an admin vouch, beside another admin's revocation, for a revision
// written after it.
func (s *session) vouched(h *wsp.VerifiedState) (bool, error) {
	controls := s.view.Since(h.Control, s.head.Digest)
	vouched := false
	for i, c := range controls {
		if i == 0 {
			continue // the Control h names
		}
		took, err := s.tookOver(c, h)
		if err != nil {
			return false, err
		}
		if !took {
			continue
		}
		if _, ok := slices.BinarySearch(c.TakeoverHeads(h.Resource), h.Digest); !ok {
			return false, nil
		}
		vouched = true
	}
	return vouched, nil
}

// tookOver reports whether c is the Control that took the right to write
// from h's author: every Control from the one h names to c's parent let the
// author write h's resource, and c does not. A revision set aside earlier,
// or one whose author c leaves able to write, is not c's to vouch for: a
// member who lost the right could otherwise list their own late revision in
// any change the policy still lets them make.
func (s *session) tookOver(c *wsp.Verified, h *wsp.VerifiedState) (bool, error) {
	if len(c.Parents) != 1 {
		return false, nil
	}
	// Most Controls leave the author's right as it was, which one lookup
	// tells; the walk back to the Control h names is for the few that do not.
	if after, err := s.mayWriteAt(c, h.Author, h.Resource); err != nil || after {
		return false, err
	}
	return s.mayWriteBetween(h.Control, c.Parents[0], h.Author, h.Resource)
}

// keptByCompaction reports whether h is the floor of a compaction record the
// Control lists, written by someone allowed to write it then: the admin who
// compacted kept h and removed what came before, so h stands for that
// history whatever happened to its author's right since.
func (s *session) keptByCompaction(sv *wsp.StateView, h *wsp.VerifiedState) (bool, error) {
	if !slices.Contains(sv.Compacted.Floors, h.Digest) {
		return false, nil
	}
	return s.wroteWithRight(h, s.view.Since(h.Control, s.head.Digest))
}

// wroteWithRight reports whether the Control h names, the first of controls,
// let h's author write it.
func (s *session) wroteWithRight(h *wsp.VerifiedState, controls []*wsp.Verified) (bool, error) {
	if len(controls) == 0 {
		return false, nil
	}
	d, err := s.decisionAt(controls[0])
	if err != nil {
		return false, err
	}
	return d.Allowed(string(h.Author), policy.EnvWrite, policy.Target{Env: h.Resource}), nil
}
