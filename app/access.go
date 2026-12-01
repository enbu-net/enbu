package app

import (
	"context"
	"fmt"
	"slices"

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
	key := writerKey{control, s.head.Digest, device, resource}
	if may, ok := s.writers[key]; ok {
		return may
	}
	controls := s.view.Since(control, s.head.Digest)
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

// lostWriteSince reports whether device could write resource under control
// and some Control since then took that right away.
func (s *session) lostWriteSince(control digest.Digest, device signing.DeviceID, resource string) bool {
	controls := s.view.Since(control, s.head.Digest)
	if len(controls) == 0 {
		return false
	}
	d, err := s.decisionAt(controls[0], resource)
	if err != nil || !d.Allowed(string(device), policy.EnvWrite, policy.Target{Env: resource}) {
		return false
	}
	return !s.mayWriteSince(control, device, resource)
}

// writerKey names an answer of mayWriteSince: it walks from control up to
// head, which a session that reloads the Control moves.
type writerKey struct {
	control  digest.Digest
	head     digest.Digest
	author   signing.DeviceID
	resource string
}

// checkTakeovers refuses a Control change that would leave a head of an
// environment this device reads, but may not write, signed by someone the
// next Control does not let write it. Such a head needs taking over, which
// only a writer can do: readers set aside a revision whose author may not
// write, and a writer whose device never accepted the head no longer trusts
// it once the change is published, so its content would be lost. A writer of
// the environment has to make the change instead.
func (s *session) checkTakeovers(ctx context.Context, next wsp.Control) error {
	targets, _, err := s.environmentResources(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if ok, err := s.canRead(t.resource); err != nil || !ok {
			if err != nil {
				return err
			}
			continue
		}
		if ok, err := s.mayWrite(t.resource); err != nil || ok {
			if err != nil {
				return err
			}
			continue
		}
		sv, err := s.loadResource(ctx, t.resource)
		if IsNotFoundError(err) {
			continue
		}
		if err != nil {
			return err
		}
		accepted, err := s.cps.Accepted(t.resource)
		if err != nil {
			return err
		}
		heads := s.trustedHeads(sv, accepted)
		if len(heads) == 0 {
			continue
		}
		d, err := next.WithEnv(t.resource).Decision()
		if err != nil {
			return wspError(err)
		}
		for _, h := range heads {
			_, member := next.Principal(h.Author)
			if !member || !d.Allowed(string(h.Author), policy.EnvWrite, policy.Target{Env: t.resource}) {
				return apperr.New(apperr.CodeAccessDenied, fmt.Sprintf("someone who can change %s must make this change: its latest version is by a device that could no longer change it", t.name), apperr.Params{"name": t.name})
			}
		}
	}
	return nil
}
