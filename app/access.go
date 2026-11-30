package app

import (
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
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

// requireWrite stops a write the current policy does not allow, before any
// key or revision is published.
func (s *session) requireWrite(resource string) error {
	d, err := s.decisionAt(s.head, resource)
	if err != nil {
		return err
	}
	if !d.Allowed(string(s.self()), policy.EnvWrite, policy.Target{Env: resource}) {
		return apperr.New(apperr.CodeAccessDenied, "you may not change this environment", nil)
	}
	return nil
}

// authorMayWrite reports whether st's author may write its resource under
// both the Control st names and the current one: a revision is accepted only
// from someone allowed to write when they wrote it and still allowed now.
func (s *session) authorMayWrite(st *wsp.VerifiedState) bool {
	written, ok := s.view.Get(st.Control)
	if !ok {
		return false
	}
	for _, c := range []*wsp.Verified{written, s.head} {
		d, err := s.decisionAt(c, st.Resource)
		if err != nil || !d.Allowed(string(st.Author), policy.EnvWrite, policy.Target{Env: st.Resource}) {
			return false
		}
	}
	return true
}
