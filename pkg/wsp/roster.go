package wsp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

const (
	// MaxEnvs bounds the environments a Control lists.
	MaxEnvs = 4096
	// MaxBindings bounds the role bindings a Control lists.
	MaxBindings = 16384
	// maxLabels bounds the labels of one environment.
	maxLabels = 16
)

// Binding gives a device a role, for the whole workspace or, with Env, for
// one environment. What a role allows is up to the policy.
type Binding struct {
	Device signing.DeviceID `cbor:"device"`
	Role   string           `cbor:"role"`
	Env    string           `cbor:"env,omitempty"`
}

// Env is an environment the Control knows: its resource, which never names
// the environment, and the labels its policy may look at. Storage sees both.
type Env struct {
	Resource string   `cbor:"resource"`
	Labels   []string `cbor:"labels,omitempty"` // sorted, unique
}

func compareBindings(a, b Binding) int {
	if c := strings.Compare(string(a.Device), string(b.Device)); c != 0 {
		return c
	}
	if c := strings.Compare(a.Role, b.Role); c != 0 {
		return c
	}
	return strings.Compare(a.Env, b.Env)
}

func compareEnvs(a, b Env) int { return strings.Compare(a.Resource, b.Resource) }

func sameEnv(a, b Env) bool { return a.Resource == b.Resource && slices.Equal(a.Labels, b.Labels) }

// Env returns the environment c lists for resource.
func (c Control) Env(resource string) (Env, bool) {
	i, ok := slices.BinarySearchFunc(c.Envs, Env{Resource: resource}, compareEnvs)
	if !ok {
		return Env{}, false
	}
	return c.Envs[i], true
}

// HasRole reports whether c gives device role for the whole workspace.
func (c Control) HasRole(device signing.DeviceID, role string) bool {
	return slices.Contains(c.Bindings, Binding{Device: device, Role: role})
}

// Roles returns the workspace-wide roles c gives device, sorted.
func (c Control) Roles(device signing.DeviceID) []string {
	var out []string
	for _, b := range c.Bindings {
		if b.Device == device && b.Env == "" {
			out = append(out, b.Role)
		}
	}
	return out
}

// WithEnv returns c listing resource, unlabeled, unless it already does.
func (c Control) WithEnv(resource string) Control {
	if _, ok := c.Env(resource); ok {
		return c
	}
	c.Envs = append(slices.Clone(c.Envs), Env{Resource: resource})
	slices.SortFunc(c.Envs, compareEnvs)
	return c
}

// Roster is what c's policy sees.
func (c Control) Roster() policy.Roster {
	r := policy.Roster{Devices: []policy.Device{}, Bindings: []policy.Binding{}, Envs: []policy.Env{}}
	for _, p := range c.Principals {
		r.Devices = append(r.Devices, policy.Device{ID: string(p.ID), Name: p.Name})
	}
	for _, b := range c.Bindings {
		r.Bindings = append(r.Bindings, policy.Binding{Device: string(b.Device), Role: b.Role, Env: b.Env})
	}
	for _, e := range c.Envs {
		labels := e.Labels
		if labels == nil {
			labels = []string{}
		}
		r.Envs = append(r.Envs, policy.Env{ID: e.Resource, Labels: labels})
	}
	return r
}

// Decision is what c's policy allows for c's roster.
func (c Control) Decision() (*policy.Decision, error) {
	p, err := compilePolicy(c.Policy)
	if err != nil {
		return nil, err
	}
	return evaluate(p, c.Roster())
}

// Allows reports whether c's policy lets device take action on target. An
// environment c does not list yet counts as listed and unlabeled, as it will
// be once the change that names it lists it.
func (c Control) Allows(device signing.DeviceID, action policy.Action, target policy.Target) (bool, error) {
	if target.Env != "" {
		c = c.WithEnv(target.Env)
	}
	d, err := c.Decision()
	if err != nil {
		return false, err
	}
	return d.Allowed(string(device), action, target), nil
}

func (c Control) validateRoster() error {
	if n := len(c.Policy); n == 0 || n > policy.MaxSourceBytes {
		return invalid("control policy must be 1..%d bytes", policy.MaxSourceBytes)
	}
	if len(c.Envs) > MaxEnvs {
		return invalid("control lists more than %d environments", MaxEnvs)
	}
	for i, e := range c.Envs {
		if e.Resource == "" {
			return invalid("control lists an environment without a resource")
		}
		if i > 0 && c.Envs[i-1].Resource >= e.Resource {
			return invalid("environments must be sorted by unique resource")
		}
		if len(e.Labels) > maxLabels {
			return invalid("environment %s has more than %d labels", e.Resource, maxLabels)
		}
		for j, l := range e.Labels {
			if !policy.ValidLabel(l) {
				return invalid("environment %s has an invalid label", e.Resource)
			}
			if j > 0 && e.Labels[j-1] >= l {
				return invalid("labels must be sorted and unique")
			}
		}
	}
	if len(c.Bindings) > MaxBindings {
		return invalid("control lists more than %d role bindings", MaxBindings)
	}
	for i, b := range c.Bindings {
		if i > 0 && compareBindings(c.Bindings[i-1], b) >= 0 {
			return invalid("role bindings must be sorted and unique")
		}
		if _, ok := c.Principal(b.Device); !ok {
			return invalid("role binding names %s, which is not a principal", b.Device)
		}
		if !policy.ValidRoleName(b.Role) {
			return invalid("role binding names an invalid role")
		}
		if b.Env != "" {
			if _, ok := c.Env(b.Env); !ok {
				return invalid("role binding names environment %s, which the control does not list", b.Env)
			}
		}
	}
	for _, set := range c.Compactions {
		if _, ok := c.Env(set.Resource); !ok {
			return invalid("compactions name %s, which the control does not list", set.Resource)
		}
	}
	return nil
}

// requiredActions lists what the change from parent to child needs, in a
// stable order. Bindings dropped with their device or environment need only
// the removal.
func requiredActions(parent, child Control) []policy.Request {
	var out []policy.Request
	add := func(a policy.Action, t policy.Target) {
		r := policy.Request{Action: a, Target: t}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	for _, p := range child.Principals {
		was, ok := parent.Principal(p.ID)
		switch {
		case !ok || was.Recipient != p.Recipient:
			add(policy.MemberApprove, policy.Target{})
		case was.Name != p.Name:
			add(policy.MemberRename, policy.Target{Device: string(p.ID)})
		}
	}
	for _, p := range parent.Principals {
		if _, ok := child.Principal(p.ID); !ok {
			add(policy.MemberRemove, policy.Target{Device: string(p.ID)})
		}
	}
	for _, e := range child.Envs {
		was, ok := parent.Env(e.Resource)
		switch {
		case !ok:
			add(policy.EnvCreate, policy.Target{})
			if len(e.Labels) > 0 {
				add(policy.EnvConfigure, policy.Target{Env: e.Resource})
			}
		case !slices.Equal(was.Labels, e.Labels):
			add(policy.EnvConfigure, policy.Target{Env: e.Resource})
		}
	}
	for _, e := range parent.Envs {
		if _, ok := child.Env(e.Resource); !ok {
			add(policy.EnvPurge, policy.Target{Env: e.Resource})
		}
	}
	for _, b := range child.Bindings {
		if !slices.Contains(parent.Bindings, b) {
			add(policy.RoleAssign, policy.Target{Role: b.Role, Env: b.Env})
		}
	}
	for _, b := range parent.Bindings {
		if slices.Contains(child.Bindings, b) {
			continue
		}
		_, kept := child.Principal(b.Device)
		if _, envKept := child.Env(b.Env); kept && (b.Env == "" || envKept) {
			add(policy.RoleUnassign, policy.Target{Role: b.Role, Env: b.Env})
		}
	}
	if !bytes.Equal(parent.Policy, child.Policy) {
		add(policy.PolicyChange, policy.Target{})
	}
	if parent.Storage != child.Storage {
		add(policy.StorageMigrate, policy.Target{})
	}
	resources := map[string]bool{}
	for _, set := range append(slices.Clone(parent.Compactions), child.Compactions...) {
		resources[set.Resource] = true
	}
	var changed []string
	for r := range resources {
		if _, ok := child.Env(r); ok && !slices.Equal(parent.CompactionRecords(r), child.CompactionRecords(r)) {
			changed = append(changed, r)
		}
	}
	slices.Sort(changed)
	for _, r := range changed {
		add(policy.HistoryCompact, policy.Target{Env: r})
	}
	return out
}

// authorizationRoster is the roster a change is judged by: the parent's, plus
// the environments the change creates and the roles it gives on them. A new
// environment holds nothing yet, so its creator may set it up in the change
// that creates it.
func authorizationRoster(parent, child Control) policy.Roster {
	r := parent
	r.Envs = slices.Clone(parent.Envs)
	r.Bindings = slices.Clone(parent.Bindings)
	for _, e := range child.Envs {
		if _, ok := parent.Env(e.Resource); ok {
			continue
		}
		r.Envs = append(r.Envs, e)
		for _, b := range child.Bindings {
			if b.Env == e.Resource {
				if _, ok := parent.Principal(b.Device); ok {
					r.Bindings = append(r.Bindings, b)
				}
			}
		}
	}
	slices.SortFunc(r.Envs, compareEnvs)
	slices.SortFunc(r.Bindings, compareBindings)
	return r.Roster()
}

// authorizeChild checks that the parent's policy accepts child, signed by
// author, and that child still decides: its policy evaluates, someone may
// change the policy, and nobody reads an environment without a reader's
// signature.
func authorizeChild(parent, child Control) error {
	required := requiredActions(parent, child)
	if len(required) == 0 {
		return invalid("control changes nothing")
	}
	p, err := compilePolicy(parent.Policy)
	if err != nil {
		return err
	}
	ok, err := p.AllowChange(context.Background(), authorizationRoster(parent, child), policy.Change{Required: required, Signers: []string{string(child.Author)}})
	if err != nil {
		return invalid("parent policy: %v", err)
	}
	if !ok {
		return invalid("the policy does not let %s make this change", child.Author)
	}
	was, err := parent.Decision()
	if err != nil {
		return err
	}
	now, err := decideControl(child)
	if err != nil {
		return err
	}
	if err := policy.CheckWidening(parent.Roster(), was, now, []string{string(child.Author)}); err != nil {
		return invalid("%v", err)
	}
	return nil
}

// decideControl evaluates c and requires that someone may still change its
// policy, so no Control locks the workspace for good.
func decideControl(c Control) (*policy.Decision, error) {
	d, err := c.Decision()
	if err != nil {
		return nil, err
	}
	if len(d.Holders(policy.PolicyChange, policy.Target{})) == 0 {
		return nil, invalid("nobody could change the policy of this control")
	}
	return d, nil
}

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

// RemovePrincipal removes id and the roles c gave it.
func (c *Control) RemovePrincipal(id signing.DeviceID) {
	c.Principals = slices.DeleteFunc(slices.Clone(c.Principals), func(p Principal) bool { return p.ID == id })
	c.Bindings = slices.DeleteFunc(slices.Clone(c.Bindings), func(b Binding) bool { return b.Device == id })
}

// SetBinding gives b, or with on false takes it away.
func (c *Control) SetBinding(b Binding, on bool) {
	bindings := slices.DeleteFunc(slices.Clone(c.Bindings), func(x Binding) bool { return x == b })
	if on {
		bindings = append(bindings, b)
		slices.SortFunc(bindings, compareBindings)
	}
	if len(bindings) == 0 {
		bindings = nil
	}
	c.Bindings = bindings
}

// Decides reports whether c's policy evaluates and lets someone change it. A
// Control that does not could never be changed again.
func (c Control) Decides() bool {
	_, err := decideControl(c)
	return err == nil
}

// SetLabels makes labels the labels of resource, which c must list.
func (c *Control) SetLabels(resource string, labels []string) {
	labels = slices.Clone(labels)
	slices.Sort(labels)
	labels = slices.Compact(labels)
	if len(labels) == 0 {
		labels = nil
	}
	envs := cloneEnvs(c.Envs)
	for i := range envs {
		if envs[i].Resource == resource {
			envs[i].Labels = labels
		}
	}
	c.Envs = envs
}
