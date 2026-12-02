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
	// controls are the Controls this process verified, with their content.
	// A Control names its parents by digest, so whether it verifies on them,
	// and what it lists, never changes: a desktop app or a test of many
	// devices that loads the same DAG again neither fetches nor checks them.
	// Nobody may change a Verified's content; every edit works on a copy.
	controls = map[digest.Digest]*Verified{}
	// keyBundles are the key bundles this process verified, likewise.
	keyBundles = map[digest.Digest]*VerifiedKeys{}
	// joinRequests are the join requests this process verified, likewise.
	joinRequests = map[digest.Digest]*JoinRequest{}
)

// maxCachedObjects bounds the Controls, the key bundles and the join
// requests a process remembers, each.
const maxCachedObjects = 1 << 14

func cachedControl(d digest.Digest) *Verified {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	return controls[d]
}

func rememberControl(v *Verified) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if len(controls) >= maxCachedObjects {
		clear(controls)
	}
	controls[v.Digest] = v
}

func cachedKeys(d digest.Digest) *VerifiedKeys {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	return keyBundles[d]
}

func rememberKeys(k *VerifiedKeys) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if len(keyBundles) >= maxCachedObjects {
		clear(keyBundles)
	}
	keyBundles[k.Digest] = k
}

func cachedJoinRequest(d digest.Digest) *JoinRequest {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	return joinRequests[d]
}

func rememberJoinRequest(d digest.Digest, r *JoinRequest) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if len(joinRequests) >= maxCachedObjects {
		clear(joinRequests)
	}
	joinRequests[d] = r
}

// ClearCaches forgets every compiled policy, decision, verified object and
// verified signature of this process, so the next load costs what it costs a
// process that just started. Performance tests use it to measure a new device.
func ClearCaches() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	clear(compiled)
	clear(decisions)
	clear(controls)
	clear(keyBundles)
	clear(joinRequests)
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
	h.Write(p.Source())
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
