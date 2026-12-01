package wsp

import (
	"bytes"
	"slices"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

const MaxPrincipals = 1024

// Principal is a trusted device. What it may do comes from its role bindings
// and the policy, never from the principal itself.
type Principal struct {
	ID        signing.DeviceID  `cbor:"id"`
	Signing   signing.PublicKey `cbor:"signing"`
	Recipient string            `cbor:"recipient"`
	// Name is what the device called itself in its join request, which the
	// admin who approved it saw. It only helps people tell devices apart:
	// the fingerprint, not the name, identifies a device.
	Name string `cbor:"name,omitempty"`
}

// Control lists the principals trusted by a workspace, the roles given to
// them, the environments it knows, and the policy that decides what each
// principal may do. Controls form a DAG: a normal update has one parent, a
// fork resolution names every head it joins. A child is valid only when its
// parent's policy allows the change, signed by its author.
type Control struct {
	Workspace  string           `cbor:"workspace"`
	Parents    []digest.Digest  `cbor:"parents"` // sorted, unique; empty only at genesis
	Height     uint64           `cbor:"height"`  // a hint for display; never used for security
	Principals []Principal      `cbor:"principals"`
	Author     signing.DeviceID `cbor:"author"`
	// Compactions are the compaction records in force, by resource. A record
	// excuses removed revisions only while the Control head lists it.
	Compactions []CompactionSet `cbor:"compactions,omitempty"` // sorted by unique resource
	// Bindings give principals roles; the policy decides what a role allows.
	Bindings []Binding `cbor:"bindings,omitempty"` // sorted, unique
	// Envs are the environments the policy decides about, by resource.
	Envs []Env `cbor:"envs,omitempty"` // sorted by unique resource
	// Policy is the Rego module (package enbu) that decides.
	Policy []byte `cbor:"policy"`
	// Takeovers are the heads, by resource, that this Control's author
	// vouches for when the Control takes away their author's right to write
	// that resource. Unlike everything above, they belong to this Control
	// alone: a child does not inherit them. Readers keep a head only from
	// someone the policy lets write it, and a head whose author lost that
	// right only when the Control that took it away lists the head, so
	// every device decides alike whatever it had seen (session.trustedHeads).
	Takeovers []TakeoverSet `cbor:"takeovers,omitempty"` // sorted by unique resource
	// Kept are the parents of a resolution whose branches it keeps although
	// the merge would discard them (MergeKeeping): the branch its author's
	// device accepted first. Like Takeovers they belong to this Control alone.
	Kept []digest.Digest `cbor:"kept,omitempty"` // sorted, unique, a subset of Parents
	// Storage is the storage URL the workspace lives in once an admin moved
	// it (storage.migrate); empty means the one enbu.toml names. A device
	// that finds this Control in other storage moves there, so a device
	// still holding an old enbu.toml stops writing where nobody reads.
	Storage string `cbor:"storage,omitempty"`
}

// maxStorageURL bounds Control.Storage.
const maxStorageURL = 2048

// TakeoverSet lists the heads of one resource a Control vouches for.
type TakeoverSet struct {
	Resource string          `cbor:"resource"`
	Heads    []digest.Digest `cbor:"heads"` // sorted, unique, not empty
}

// maxTakeoverSet bounds the heads one resource lists.
const maxTakeoverSet = 4096

// TakeoverHeads returns the heads c vouches for in resource.
func (c Control) TakeoverHeads(resource string) []digest.Digest {
	for _, set := range c.Takeovers {
		if set.Resource == resource {
			return set.Heads
		}
	}
	return nil
}

// CompactionSet lists the records in force for one resource.
type CompactionSet struct {
	Resource string          `cbor:"resource"`
	Records  []digest.Digest `cbor:"records"` // sorted, unique, not empty
}

// maxCompactionSet bounds the records one resource lists, beyond the
// MaxCompactions a compaction leaves, so a fork resolution joining several
// compactions still fits.
const maxCompactionSet = 4096

// CompactionRecords returns the records c lists for resource.
func (c Control) CompactionRecords(resource string) []digest.Digest {
	for _, set := range c.Compactions {
		if set.Resource == resource {
			return set.Records
		}
	}
	return nil
}

// SetCompactionRecords makes records the records of resource; none removes it.
func (c *Control) SetCompactionRecords(resource string, records []digest.Digest) {
	records = append([]digest.Digest(nil), records...)
	sortDigests(records)
	records = slices.Compact(records)
	sets := slices.DeleteFunc(cloneCompactions(c.Compactions), func(set CompactionSet) bool { return set.Resource == resource })
	if len(records) > 0 {
		sets = append(sets, CompactionSet{Resource: resource, Records: records})
	}
	slices.SortFunc(sets, func(a, b CompactionSet) int { return strings.Compare(a.Resource, b.Resource) })
	if len(sets) == 0 {
		sets = nil
	}
	c.Compactions = sets
}

func cloneCompactions(sets []CompactionSet) []CompactionSet {
	if sets == nil {
		return nil
	}
	out := make([]CompactionSet, len(sets))
	for i, set := range sets {
		out[i] = CompactionSet{Resource: set.Resource, Records: slices.Clone(set.Records)}
	}
	return out
}

// Verified is a Control whose signature chain has been checked. Digest is the
// digest of the stored SignedControl bytes.
type Verified struct {
	Control
	Digest digest.Digest
}

func (c Control) Principal(id signing.DeviceID) (Principal, bool) {
	// A verified Control lists its principals sorted by id, so look up by
	// halves; a Control being edited may not be sorted yet.
	if i, ok := slices.BinarySearchFunc(c.Principals, id, func(p Principal, id signing.DeviceID) int {
		return strings.Compare(string(p.ID), string(id))
	}); ok {
		return c.Principals[i], true
	}
	for _, p := range c.Principals {
		if p.ID == id {
			return p, true
		}
	}
	return Principal{}, false
}

// SameMembers reports whether c and o list the same principals with the same
// keys, names and roles, the same environment labels and the same policy:
// whether who may do what is unchanged. They may differ in their compactions
// and in which unlabeled environments they list, since the policy decides
// about an unlisted environment as about an unlabeled one.
func (c Control) SameMembers(o Control) bool {
	c, o = c.canonical(), o.canonical()
	return samePrincipals(c.Principals, o.Principals) && slices.Equal(c.Bindings, o.Bindings) && bytes.Equal(c.Policy, o.Policy) && sameLabels(c, o) && sameLabels(o, c)
}

// sameLabels reports whether every environment c lists has the labels o
// gives it, none when o does not list it.
func sameLabels(c, o Control) bool {
	for _, e := range c.Envs {
		other, _ := o.Env(e.Resource)
		if !slices.Equal(e.Labels, other.Labels) {
			return false
		}
	}
	return true
}

// Recipients returns the age recipients of every principal. It is the only
// source of the encryption recipient set.
func (c Control) Recipients() []string {
	out := make([]string, len(c.Principals))
	for i, p := range c.Principals {
		out[i] = p.Recipient
	}
	return out
}

// Validate checks the structure of a Control, independent of who signed it.
func (c Control) Validate() error {
	if err := c.validateStructure(); err != nil {
		return err
	}
	for _, p := range c.Principals {
		if err := validatePrincipal(p); err != nil {
			return err
		}
	}
	return nil
}

// validatePrincipal checks one principal's keys and name.
func validatePrincipal(p Principal) error {
	if err := p.Signing.Validate(); err != nil {
		return invalid("principal %s: %v", p.ID, err)
	}
	// A device id names exactly one key; anything else is a swapped key.
	if p.ID != p.Signing.DeviceID() {
		return invalid("principal %s does not match its signing key", p.ID)
	}
	if _, err := age.ParseRecipient(p.Recipient); err != nil {
		return invalid("principal %s recipient: %v", p.ID, err)
	}
	if err := ValidateDeviceName(p.Name); err != nil {
		return invalid("principal %s: %v", p.ID, err)
	}
	return nil
}

// validateStructure is Validate without checking each principal's keys,
// which a Control read from storage checks only for the principals it adds.
func (c Control) validateStructure() error {
	if c.Workspace == "" {
		return invalid("control has no workspace")
	}
	if len(c.Storage) > maxStorageURL {
		return invalid("control storage URL is too long")
	}
	if len(c.Parents) == 0 {
		if c.Height != 0 {
			return invalid("genesis control has a height")
		}
	} else if c.Height == 0 {
		return invalid("control with parents has height 0")
	}
	if len(c.Parents) > MaxPrincipals {
		return invalid("control has too many parents")
	}
	for i, p := range c.Parents {
		if err := validDigest(p); err != nil {
			return invalid("control parent: %v", err)
		}
		if i > 0 && c.Parents[i-1] >= p {
			return invalid("control parents must be sorted and unique")
		}
	}
	if err := c.Author.Validate(); err != nil {
		return invalid("control author: %v", err)
	}
	if n := len(c.Principals); n == 0 || n > MaxPrincipals {
		return invalid("control must have 1..%d principals", MaxPrincipals)
	}
	for i, p := range c.Principals {
		if i > 0 && c.Principals[i-1].ID >= p.ID {
			return invalid("principals must be sorted by unique device id")
		}
	}
	for i, set := range c.Compactions {
		if set.Resource == "" {
			return invalid("compactions name no resource")
		}
		if i > 0 && c.Compactions[i-1].Resource >= set.Resource {
			return invalid("compactions must be sorted by unique resource")
		}
		if n := len(set.Records); n == 0 || n > maxCompactionSet {
			return invalid("compactions of %s must list 1..%d records", set.Resource, maxCompactionSet)
		}
		for j, d := range set.Records {
			if err := validDigest(d); err != nil {
				return invalid("compaction record: %v", err)
			}
			if j > 0 && set.Records[j-1] >= d {
				return invalid("compaction records must be sorted and unique")
			}
		}
	}
	for i, set := range c.Takeovers {
		if set.Resource == "" {
			return invalid("takeovers name no resource")
		}
		if i > 0 && c.Takeovers[i-1].Resource >= set.Resource {
			return invalid("takeovers must be sorted by unique resource")
		}
		if n := len(set.Heads); n == 0 || n > maxTakeoverSet {
			return invalid("takeovers of %s must list 1..%d heads", set.Resource, maxTakeoverSet)
		}
		for j, d := range set.Heads {
			if err := validDigest(d); err != nil {
				return invalid("takeover head: %v", err)
			}
			if j > 0 && set.Heads[j-1] >= d {
				return invalid("takeover heads must be sorted and unique")
			}
		}
	}
	if err := c.validateKept(); err != nil {
		return err
	}
	return c.validateRoster()
}

// validateKept requires Kept to be sorted, unique parents of a resolution.
func (c Control) validateKept() error {
	if len(c.Kept) == 0 {
		return nil
	}
	if len(c.Parents) < 2 {
		return invalid("only a resolution keeps branches")
	}
	for i, d := range c.Kept {
		if i > 0 && c.Kept[i-1] >= d {
			return invalid("kept heads must be sorted and unique")
		}
		if !slices.Contains(c.Parents, d) {
			return invalid("kept head %s is not a parent", d)
		}
	}
	if len(c.Kept) == len(c.Parents) {
		return invalid("a resolution cannot keep every parent")
	}
	return nil
}

func validDigest(d digest.Digest) error {
	if err := d.Validate(); err != nil {
		return err
	}
	if d.Algorithm() != digest.SHA256 {
		return invalid("unsupported digest algorithm")
	}
	return nil
}

// Canonical sorts principals so equal sets share one encoding.
func (c Control) canonical() Control {
	c.Principals = append([]Principal(nil), c.Principals...)
	sort.Slice(c.Principals, func(i, j int) bool { return c.Principals[i].ID < c.Principals[j].ID })
	c.Bindings = slices.Clone(c.Bindings)
	slices.SortFunc(c.Bindings, compareBindings)
	c.Bindings = slices.Compact(c.Bindings)
	envs := make([]Env, len(c.Envs))
	for i, e := range c.Envs {
		e.Labels = slices.Clone(e.Labels)
		slices.Sort(e.Labels)
		e.Labels = slices.Compact(e.Labels)
		if len(e.Labels) == 0 {
			e.Labels = nil
		}
		envs[i] = e
	}
	slices.SortFunc(envs, compareEnvs)
	c.Envs = envs
	if len(c.Bindings) == 0 {
		c.Bindings = nil
	}
	if len(c.Envs) == 0 {
		c.Envs = nil
	}
	return c
}

// SignControl signs c with signer, which must be c.Author, and returns the
// SignedControl bytes as stored. base is the Control of c's first parent,
// which the stored form lists only the changes to; nil for a genesis.
func SignControl(base *Control, c Control, signer signing.Signer) ([]byte, error) {
	c = c.canonical()
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if signer.Public().DeviceID() != c.Author {
		return nil, invalid("signer is not the control author")
	}
	if (base == nil) != (len(c.Parents) == 0) {
		return nil, invalid("a control with parents is signed on its first parent, a genesis on nothing")
	}
	if base != nil {
		b := base.canonical()
		base = &b
	}
	body, err := encMode.Marshal(diffControl(base, c))
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(signing.DomainControl, body)
	if err != nil {
		return nil, err
	}
	return Signed{Body: body, Signature: sig}.Encode()
}

// decodeBody decodes a stored Control body without its base.
func decodeBody(body []byte) (controlBody, error) {
	var b controlBody
	if err := decodeCanonical(body, &b); err != nil {
		return controlBody{}, err
	}
	return b, nil
}

// decodeControl decodes a stored Control on base, the Control of its first
// parent (nil for a genesis), and validates the result.
func decodeControl(body []byte, base *Control) (Control, error) {
	b, err := decodeBody(body)
	if err != nil {
		return Control{}, err
	}
	return materialize(b, base)
}

func materialize(b controlBody, base *Control) (Control, error) {
	c, err := applyControl(base, b)
	if err != nil {
		return Control{}, err
	}
	if err := c.validateStructure(); err != nil {
		return Control{}, err
	}
	return c, nil
}

// VerifyGenesis accepts a genesis SignedControl whose stored digest is the
// trusted one from the bootstrap information. The author signs with its own
// key listed in the control, and the control's policy must let it change the
// policy.
func VerifyGenesis(workspace string, blob []byte, trusted digest.Digest) (*Verified, error) {
	if d := digest.FromBytes(blob); d != trusted {
		return nil, invalid("genesis control digest %s does not match the trusted %s", d, trusted)
	}
	s, err := DecodeSigned(blob)
	if err != nil {
		return nil, err
	}
	c, err := decodeControl(s.Body, nil)
	if err != nil {
		return nil, err
	}
	if len(c.Parents) != 0 || c.Workspace != workspace {
		return nil, invalid("not the genesis control of this workspace")
	}
	author, ok := c.Principal(c.Author)
	if !ok {
		return nil, invalid("genesis author is not a principal of the control")
	}
	if err := signing.Verify(author.Signing, signing.DomainControl, s.Body, s.Signature); err != nil {
		return nil, invalid("genesis signature: %v", err)
	}
	d, err := decideControl(c)
	if err != nil {
		return nil, err
	}
	if !d.Allowed(string(c.Author), policy.PolicyChange, policy.Target{}) {
		return nil, invalid("the genesis policy does not let its author change it")
	}
	return &Verified{Control: c, Digest: trusted}, nil
}

// VerifyChild verifies blob as a Control whose parents are all verified. Its
// legitimacy comes from them: the author must be a principal of every parent
// and the signature must verify under its key there. A Control with one
// parent is valid only when that parent's policy allows the change it makes,
// signed by its author (see authorizeChild). A Control with several parents
// resolves a fork: its author must be allowed to change the policy in every
// parent, and it must list exactly what Merge computes from them; get looks
// up their verified ancestors and is used only then.
func VerifyChild(parents []*Verified, blob []byte, get func(digest.Digest) (*Verified, bool)) (*Verified, error) {
	if len(parents) == 0 {
		return nil, invalid("control has no parent")
	}
	s, err := DecodeSigned(blob)
	if err != nil {
		return nil, err
	}
	b, err := decodeBody(s.Body)
	if err != nil {
		return nil, err
	}
	want := make([]digest.Digest, len(parents))
	for i, p := range parents {
		want[i] = p.Digest
	}
	sortDigests(want)
	if !slices.Equal(b.Parents, want) {
		return nil, invalid("control does not name its parents")
	}
	// The body lists what changes in the first parent.
	var base *Verified
	for _, p := range parents {
		if p.Digest == want[0] {
			base = p
		}
	}
	c, err := materialize(b, &base.Control)
	if err != nil {
		return nil, err
	}
	height := uint64(0)
	for _, p := range parents {
		if c.Workspace != p.Workspace {
			return nil, invalid("control belongs to another workspace")
		}
		height = max(height, p.Height)
	}
	if c.Height != height+1 {
		return nil, invalid("control height %d does not follow %d", c.Height, height)
	}
	var key signing.PublicKey
	for _, p := range parents {
		author, ok := p.Principal(c.Author)
		if !ok {
			return nil, invalid("control author %s is not a principal of parent %s", c.Author, p.Digest)
		}
		key = author.Signing
	}
	if err := signing.Verify(key, signing.DomainControl, s.Body, s.Signature); err != nil {
		return nil, invalid("control signature: %v", err)
	}
	if len(parents) == 1 {
		if err := authorizeChild(parents[0].Control, c); err != nil {
			return nil, err
		}
	} else {
		for _, p := range parents {
			if !mayResolve(p.Control, c.Author) {
				return nil, invalid("control author %s may not join the fork at parent %s", c.Author, p.Digest)
			}
		}
		if err := checkResolution(parents, c, get); err != nil {
			return nil, err
		}
	}
	return &Verified{Control: c, Digest: digest.FromBytes(blob)}, nil
}

// mayResolve reports whether author may join a fork at head: whoever may
// change head's policy. The joined Control is computed, so its author decides
// nothing; the rule only keeps devices without authority from writing
// Controls.
func mayResolve(head Control, author signing.DeviceID) bool {
	d, err := head.Decision()
	return err == nil && d.Allowed(string(author), policy.PolicyChange, policy.Target{})
}

// checkResolution requires a resolution to list exactly the 3-way merge of its
// parents, keeping the branches it names (Kept), so whoever signs it decides
// only which discarded branches stand, a choice any admin of every head could
// make with an ordinary change anyway.
func checkResolution(parents []*Verified, c Control, get func(digest.Digest) (*Verified, bool)) error {
	if get == nil {
		return invalid("resolution cannot be checked without its ancestors")
	}
	heads := append([]*Verified(nil), parents...)
	sortVerified(heads)
	want, err := MergeKeeping(heads, get, c.Kept)
	if err != nil {
		return err
	}
	if !sameContent(c, want) || len(c.Takeovers) != 0 {
		return invalid("resolution does not list the merge of its parents")
	}
	return nil
}
