package app

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// maxCarryRounds bounds how often a founding reads the workspace again for
// what landed while it carried.
const maxCarryRounds = 5

// carryWhileFounding carries, while successor is named pending, the current
// content of every environment this device may carry there, then reads
// again and carries what changed since (carryInto's base) until nothing
// did: writes are refused while the founding is pending, so only those
// already under way land. It also copies the join requests of devices that
// are no members yet. It returns what it carried last by resource.
func (a *App) carryWhileFounding(ctx context.Context, successor *wsp.Successor) (map[string]environment.Content, error) {
	bases := map[string]environment.Content{}
	var last []carriedEnv
	for round := range maxCarryRounds {
		s, err := a.openSession(ctx)
		if err != nil {
			return nil, err
		}
		if s.head == nil || !sameSuccessorAs(s.head.Successor, successor) {
			// Another admin finished or replaced it meanwhile.
			s.Close()
			return nil, apperr.New(apperr.CodeConflict, "the workspace was founded again meanwhile; retry", nil)
		}
		next := successorConfig(s.cfg, successor)
		carry, _, err := a.readCarry(ctx, s)
		if err == nil {
			err = a.carryPendingRequests(ctx, s)
		}
		s.Close()
		if err != nil {
			return nil, err
		}
		if round > 0 && sameCarry(carry, last) {
			return bases, nil
		}
		if err := a.carryRound(ctx, next, carry, bases); err != nil {
			return nil, err
		}
		last = carry
	}
	// Left pending, writes stay refused, so the next try ends.
	return nil, apperr.New(apperr.CodeConflict, "changes kept landing while founding the workspace again; run it again", nil)
}

// carryRound carries each of carry into the workspace cfg names, on top of
// what it carried there before (bases), and records what it carried.
func (a *App) carryRound(ctx context.Context, cfg *config.ProjectConfig, carry []carriedEnv, bases map[string]environment.Content) error {
	var there *session
	defer func() {
		if there != nil {
			there.Close()
		}
	}()
	for i := range carry {
		base, ok := bases[carry[i].resource]
		if !ok {
			// A founding resumed after it stopped carried already: nobody
			// but its founder writes there while it is pending, so what
			// is there is what it carried.
			var err error
			if there == nil {
				if there, err = a.openSuccessorSession(ctx, cfg); err != nil {
					return err
				}
			}
			if base, err = there.carriedThere(ctx, carry[i].resource); err != nil {
				return err
			}
		}
		ok, err := a.carryInto(ctx, cfg, &carry[i], base)
		if err != nil {
			return err
		}
		if ok {
			bases[carry[i].resource] = carry[i].content
		}
	}
	return nil
}

// carriedThere is the content of resource where s is: empty when it has
// none yet, which carryInto then carries whole.
func (s *session) carriedThere(ctx context.Context, resource string) (environment.Content, error) {
	r, err := s.readResource(ctx, resource, false)
	if IsNotFoundError(err) || apperr.Is(err, apperr.CodeAccessDenied) {
		return environment.Content{}, nil
	}
	if err != nil {
		return nil, err
	}
	return r.content, nil
}

// sameCarry reports whether a and b read the same content.
func sameCarry(a, b []carriedEnv) bool {
	return slices.EqualFunc(a, b, func(x, y carriedEnv) bool {
		return x.resource == y.resource && maps.Equal(x.content, y.content) &&
			slices.EqualFunc(x.variants, y.variants, maps.Equal)
	})
}

// carryInto publishes env's content in the workspace cfg names, as the first
// revision of its resource, unless someone carried it already. Then, given
// base, the content this device carried before naming the successor
// (preCarry), it carries what changed here since, where nobody changed it
// there; a follower, with no base, carries nothing more: what landed here
// before the successor was named the admin carried, and a write that landed
// after writes itself again there (moveWrite). An environment with conflicts
// moves as a revision holding what it settles to apart from them
// (env.content) and on it one revision per variant, so a reader there merges
// them to the same conflict. It reports false when this device may not write
// it there.
func (a *App) carryInto(ctx context.Context, cfg *config.ProjectConfig, env *carriedEnv, base environment.Content) (bool, error) {
	for attempt := 0; ; attempt++ {
		ok, err := a.carryOnce(ctx, cfg, env, base)
		// A conflict that appeared there between the read and the write is
		// carried onto, as one already there.
		if !apperr.Is(err, apperr.CodeEditConflict) || attempt == maxRetries {
			return ok, err
		}
	}
}

func (a *App) carryOnce(ctx context.Context, cfg *config.ProjectConfig, env *carriedEnv, base environment.Content) (bool, error) {
	reopen := func(ctx context.Context) (*session, error) { return a.openSuccessorSession(ctx, cfg) }
	s, err := reopen(ctx)
	if err != nil {
		return false, err
	}
	if ok, err := s.mayWrite(env.resource); err != nil || !ok {
		s.Close()
		return false, err
	}
	r, err := s.readResource(ctx, env.resource, false)
	switch {
	case IsNotFoundError(err):
		defer s.Close()
		st, err := s.writeState(ctx, env.resource, env.content, nil)
		if err != nil {
			return false, err
		}
		return true, s.carryVariants(ctx, env, env.content, []digest.Digest{st.Digest})
	case err != nil || base == nil:
		s.Close()
		return err == nil, err
	case len(r.conflicts) > 0:
		// What changed here since moves onto each side of the conflict
		// there, so it merges in and the conflict stays.
		defer s.Close()
		return true, s.carryOnHeads(ctx, env, base, r.heads)
	}
	// Through a write, which reads again just before it publishes: a write
	// moving itself there (moveWrite) may land meanwhile.
	var below environment.Content
	heads, err := a.changeResource(ctx, s, reopen, writeRequest{resource: env.resource, op: OpImport, change: func(content environment.Content) error {
		err := carryDelta(content, base, env.settled(base))
		if len(env.variants) > 0 {
			// The variants go on a revision where what the conflict
			// leaves open is at none of its candidates, as here, so each
			// candidate shows there.
			for k := range env.open() {
				if v, ok := env.content[k]; ok {
					content[k] = v
				} else {
					delete(content, k)
				}
			}
			err = nil
		}
		below = maps.Clone(content)
		return err
	}})
	if err != nil || len(env.variants) == 0 || below == nil {
		return err == nil, err
	}
	t, err := reopen(ctx)
	if err != nil {
		return false, err
	}
	defer t.Close()
	return true, t.carryVariants(ctx, env, below, heads)
}

// carryVariants publishes, on parents holding below, one revision per
// variant of env's conflict, each setting the keys the conflict leaves open
// as that variant does.
func (s *session) carryVariants(ctx context.Context, env *carriedEnv, below environment.Content, parents []digest.Digest) error {
	open := env.open()
	for _, v := range env.variants {
		next := maps.Clone(below)
		for k := range open {
			if val, ok := v[k]; ok {
				next[k] = val
			} else {
				delete(next, k)
			}
		}
		if maps.Equal(next, below) {
			continue
		}
		if _, err := s.writeState(ctx, env.resource, next, parents); err != nil {
			return err
		}
	}
	return nil
}

// carryOnHeads publishes, on each of heads, what changed here since base.
func (s *session) carryOnHeads(ctx context.Context, env *carriedEnv, base environment.Content, heads []*wsp.VerifiedState) error {
	for _, h := range heads {
		content, err := s.decrypt(ctx, h)
		if err != nil {
			return err
		}
		if err := carryDelta(content, base, env.settled(base)); errors.Is(err, errNoChange) {
			continue
		}
		if _, err := s.writeState(ctx, env.resource, content, []digest.Digest{h.Digest}); err != nil {
			return err
		}
	}
	return nil
}

// open is the keys env's variants disagree on, which its conflicts leave
// open.
func (env *carriedEnv) open() map[string]bool {
	out := map[string]bool{}
	for _, c := range append([]environment.Content{env.content}, env.variants...) {
		for k := range c {
			v, in := env.content[k]
			if slices.ContainsFunc(env.variants, func(c environment.Content) bool {
				w, ok := c[k]
				return ok != in || w != v
			}) {
				out[k] = true
			}
		}
	}
	return out
}

// settled is env's content with the keys its conflicts leave open at base's
// value: in a delta they move only as the variants.
func (env *carriedEnv) settled(base environment.Content) environment.Content {
	out := maps.Clone(env.content)
	for k := range env.open() {
		if v, ok := base[k]; ok {
			out[k] = v
		} else {
			delete(out, k)
		}
	}
	return out
}

// carryDelta applies to content each key now changed since base where
// content still holds base's value.
func carryDelta(content, base, now environment.Content) error {
	keys := maps.Clone(map[string]string(base))
	maps.Copy(keys, now)
	changed := false
	for k := range keys {
		b, inBase := base[k]
		v, inNow := now[k]
		c, inContent := content[k]
		if (v == b && inNow == inBase) || c != b || inContent != inBase {
			continue
		}
		if inNow {
			content[k] = v
		} else {
			delete(content, k)
		}
		changed = true
	}
	if !changed {
		return errNoChange
	}
	return nil
}

// conflictVariants is resource's content settled each way, the i-th taking
// the i-th candidate of every conflict (its last when it has fewer), and the
// content with each conflicted key at none of its candidates: removed, or
// empty when removing is one of them.
func (s *session) conflictVariants(ctx context.Context, resource string, conflicts []merge.Conflict) (below environment.Content, variants []environment.Content, err error) {
	settle := func(pick func(merge.Conflict) merge.Choice) (environment.Content, error) {
		choices := make(map[string]merge.Choice, len(conflicts))
		for _, c := range conflicts {
			choices[c.Key] = pick(c)
		}
		r, err := s.readResourceWith(ctx, resource, readOptions{choices: choices})
		if err != nil {
			return nil, err
		}
		return r.content, nil
	}
	n := 0
	for _, c := range conflicts {
		n = max(n, len(c.Candidates))
	}
	for i := range n {
		v, err := settle(func(c merge.Conflict) merge.Choice {
			v := c.Candidates[min(i, len(c.Candidates)-1)]
			return merge.Choice{Value: v.Text, Delete: v.Deleted}
		})
		if err != nil {
			return nil, nil, err
		}
		variants = append(variants, v)
	}
	below, err = settle(func(c merge.Conflict) merge.Choice {
		deleted := slices.ContainsFunc(c.Candidates, func(v merge.Value) bool { return v.Deleted })
		return merge.Choice{Delete: !deleted}
	})
	return below, variants, err
}
