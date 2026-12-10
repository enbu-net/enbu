package wsp

import (
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// SignControl signs c with signer, which must be c.Author, and returns the
// SignedControl bytes as stored. base is the Control of c's first parent,
// which the stored form lists only the changes to; nil for a genesis.
func SignControl(base *Control, c Control, signer signing.Signer) ([]byte, error) { //nolint:gocritic // hugeParam: signs a canonical copy, never the caller's value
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
	body, err := encMode.Marshal(diffControl(base, &c))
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
	return materialize(&b, base)
}

func materialize(b *controlBody, base *Control) (Control, error) {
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
	if d := digest.SHA384.FromBytes(blob); d != trusted {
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
	d, err := decideControl(&c)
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
	c, err := childControl(parents, s.Body)
	if err != nil {
		return nil, err
	}
	key, err := childAuthorKey(parents, &c)
	if err != nil {
		return nil, err
	}
	if err := signing.Verify(key, signing.DomainControl, s.Body, s.Signature); err != nil {
		return nil, invalid("control signature: %v", err)
	}
	if err := authorizeChange(parents, &c, get); err != nil {
		return nil, err
	}
	return &Verified{Control: c, Digest: digest.SHA384.FromBytes(blob)}, nil
}

// childControl rebuilds the Control body states, which must name exactly
// parents and lists what changes in the first of them.
func childControl(parents []*Verified, body []byte) (Control, error) {
	b, err := decodeBody(body)
	if err != nil {
		return Control{}, err
	}
	want := make([]digest.Digest, len(parents))
	for i, p := range parents {
		want[i] = p.Digest
	}
	sortDigests(want)
	if !slices.Equal(b.Parents, want) {
		return Control{}, invalid("control does not name its parents")
	}
	var base *Verified
	for _, p := range parents {
		if p.Digest == want[0] {
			base = p
		}
	}
	return materialize(&b, &base.Control)
}

// childAuthorKey checks that c follows every parent, in its workspace and one
// higher than the highest, and returns the signing key its author has there.
func childAuthorKey(parents []*Verified, c *Control) (signing.PublicKey, error) {
	height := uint64(0)
	for _, p := range parents {
		if c.Workspace != p.Workspace {
			return signing.PublicKey{}, invalid("control belongs to another workspace")
		}
		height = max(height, p.Height)
	}
	if c.Height != height+1 {
		return signing.PublicKey{}, invalid("control height %d does not follow %d", c.Height, height)
	}
	var key signing.PublicKey
	for _, p := range parents {
		author, ok := p.Principal(c.Author)
		if !ok {
			return signing.PublicKey{}, invalid("control author %s is not a principal of parent %s", c.Author, p.Digest)
		}
		key = author.Signing
	}
	return key, nil
}

// authorizeChange: one parent's policy must allow the change; a fork
// resolution's author must be allowed to change the policy at every parent,
// and the resolution must be their merge.
func authorizeChange(parents []*Verified, c *Control, get func(digest.Digest) (*Verified, bool)) error {
	if len(parents) == 1 {
		if err := authorizeChild(&parents[0].Control, c); err != nil {
			return err
		}
		return nil
	}
	for _, p := range parents {
		ok, err := mayResolve(&p.Control, c.Author)
		if err != nil {
			return err
		}
		if !ok {
			return invalid("control author %s may not join the fork at parent %s", c.Author, p.Digest)
		}
	}
	if err := checkResolution(parents, c, get); err != nil {
		return err
	}
	return nil
}

// mayResolve reports whether author may join a fork at head: whoever may
// change head's policy. The joined Control is computed, so its author decides
// nothing; the rule only keeps devices without authority from writing
// Controls.
func mayResolve(head *Control, author signing.DeviceID) (bool, error) {
	d, err := head.Decision()
	if errors.Is(err, ErrInvalid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return d.Allowed(string(author), policy.PolicyChange, policy.Target{}), nil
}

// checkResolution requires a resolution to list exactly the 3-way merge of its
// parents, keeping the branches it names (Kept), so whoever signs it decides
// only which discarded branches stand, a choice any admin of every head could
// make with an ordinary change anyway.
func checkResolution(parents []*Verified, c *Control, get func(digest.Digest) (*Verified, bool)) error {
	if get == nil {
		return invalid("resolution cannot be checked without its ancestors")
	}
	heads := append([]*Verified(nil), parents...)
	sortVerified(heads)
	want, err := MergeKeeping(heads, get, c.Kept)
	if err != nil {
		return err
	}
	if !sameContent(c, &want) || len(c.Takeovers) != 0 {
		return invalid("resolution does not list the merge of its parents")
	}
	return nil
}
