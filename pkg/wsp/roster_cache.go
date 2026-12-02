package wsp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sync"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// Policies compile and evaluate once per content: every device verifies the
// same Controls over and over. The caches only bound memory; a miss
// recomputes the same result.
const (
	maxCompiled  = 16
	maxDecisions = 1024
)

var (
	cacheMu   sync.Mutex
	compiled  = map[[32]byte]*policy.Policy{}
	decisions = map[[32]byte]decisionResult{}
)

// Verifieds are the Controls, key bundles and join requests verified, with
// their content. An object is named by the digest of its content and names
// its parents by digest, so whether it verifies, and what it lists, never
// changes: a load that meets it again neither fetches nor checks it. Nobody
// may change a Verified's content; every edit works on a copy.
//
// A device keeps its own in its ControlMemo, so each device of a simulation
// verifies what it reads itself. Loads without a memo share the process's.
// The zero value is ready to use.
type Verifieds struct {
	mu       sync.Mutex
	controls map[digest.Digest]*Verified
	keys     map[digest.Digest]*VerifiedKeys
	requests map[digest.Digest]*JoinRequest
}

// processVerifieds serves loads without a ControlMemo.
var processVerifieds = &Verifieds{}

// maxCachedObjects bounds the Controls, the key bundles and the join
// requests a Verifieds remembers, each.
const maxCachedObjects = 1 << 14

// objectsOrProcess is where v remembers verified objects: a view built
// without LoadControl (in tests) uses the process's.
func (v *ControlView) objectsOrProcess() *Verifieds {
	if v.objects == nil {
		return processVerifieds
	}
	return v.objects
}

// verifiedsOf is memo's Verifieds, or the process's without one.
func verifiedsOf(memo *ControlMemo) *Verifieds {
	if memo == nil {
		return processVerifieds
	}
	return memo.verifieds()
}

func remember[T any](mu *sync.Mutex, m *map[digest.Digest]T, d digest.Digest, v T) {
	mu.Lock()
	defer mu.Unlock()
	if *m == nil || len(*m) >= maxCachedObjects {
		*m = map[digest.Digest]T{}
	}
	(*m)[d] = v
}

// recall reads the map under mu too: remember replaces it when it is full.
func recall[T any](mu *sync.Mutex, m *map[digest.Digest]T, d digest.Digest) T {
	mu.Lock()
	defer mu.Unlock()
	return (*m)[d]
}

func (c *Verifieds) control(d digest.Digest) *Verified { return recall(&c.mu, &c.controls, d) }
func (c *Verifieds) rememberControl(v *Verified)       { remember(&c.mu, &c.controls, v.Digest, v) }
func (c *Verifieds) keyBundle(d digest.Digest) *VerifiedKeys {
	return recall(&c.mu, &c.keys, d)
}
func (c *Verifieds) rememberKeys(k *VerifiedKeys) { remember(&c.mu, &c.keys, k.Digest, k) }
func (c *Verifieds) joinRequest(d digest.Digest) *JoinRequest {
	return recall(&c.mu, &c.requests, d)
}
func (c *Verifieds) rememberJoinRequest(d digest.Digest, r *JoinRequest) {
	remember(&c.mu, &c.requests, d, r)
}

func (c *Verifieds) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.controls, c.keys, c.requests = nil, nil, nil
}

// ClearCaches forgets every compiled policy, decision, verified object and
// verified signature of this process, so the next load costs what it costs a
// process that just started. Performance tests use it to measure a new device.
func ClearCaches() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	clear(compiled)
	clear(decisions)
	processVerifieds.forget()
	signing.ForgetVerified()
}

type decisionResult struct {
	d   *policy.Decision
	err error
}

func compilePolicy(source []byte) (*policy.Policy, error) {
	key := sha256.Sum256(source)
	cacheMu.Lock()
	p, ok := compiled[key]
	cacheMu.Unlock()
	if ok {
		return p, nil
	}
	p, err := policy.Compile(context.Background(), source)
	if err != nil {
		return nil, invalid("control policy: %v", err)
	}
	cacheMu.Lock()
	if len(compiled) >= maxCompiled {
		clear(compiled)
	}
	compiled[key] = p
	cacheMu.Unlock()
	return p, nil
}

func evaluate(p *policy.Policy, roster policy.Roster) (*policy.Decision, error) {
	raw, err := json.Marshal(roster)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	_, _ = p.WriteSource(h)
	h.Write([]byte{0})
	h.Write(raw)
	var key [32]byte
	h.Sum(key[:0])
	cacheMu.Lock()
	r, ok := decisions[key]
	cacheMu.Unlock()
	if ok {
		return r.d, r.err
	}
	d, err := p.Evaluate(context.Background(), roster)
	// A timeout says nothing about the Control; only a decision or a
	// malformed one is remembered.
	remember := err == nil || errors.Is(err, policy.ErrInvalidDecision)
	if err != nil {
		err = invalid("control policy: %v", err)
	}
	if remember {
		cacheMu.Lock()
		if len(decisions) >= maxDecisions {
			clear(decisions)
		}
		decisions[key] = decisionResult{d: d, err: err}
		cacheMu.Unlock()
	}
	return d, err
}
