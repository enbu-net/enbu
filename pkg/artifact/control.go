package artifact

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
)

const controlKind = "enbu.control"

// Control is the signed authorization state of a workspace.
type Control struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace ID
	Parents   []Digest
	Author    Digest
	Members   []Principal
	Policy    []byte
	Bindings  []Binding
	Spaces    []Space
	Grants    []Digest
}

type Principal struct {
	_         struct{} `cbor:",toarray"`
	Device    Digest
	Algorithm signing.Algorithm
	PublicKey []byte
	Recipient string
}

type Binding struct {
	_      struct{} `cbor:",toarray"`
	Device Digest
	Role   string
	Scope  *ID
}

type Space struct {
	_          struct{} `cbor:",toarray"`
	Scope      ID
	Labels     map[string]string
	Keys       Digest
	Checkpoint *Digest
}

func NewPrincipal(key signing.PublicKey, recipient string) (Principal, error) {
	device, err := authorID(key)
	if err != nil {
		return Principal{}, err
	}
	if _, err := age.ParseRecipient(recipient); err != nil {
		return Principal{}, err
	}
	return Principal{Device: device, Algorithm: key.Alg, PublicKey: bytes.Clone(key.Bytes), Recipient: recipient}, nil
}

func (p *Principal) signingKey() signing.PublicKey {
	return signing.PublicKey{Alg: p.Algorithm, Bytes: p.PublicKey}
}

func (c *Control) principal(id Digest) *Principal {
	for i := range c.Members {
		if c.Members[i].Device == id {
			return &c.Members[i]
		}
	}
	return nil
}

func (c *Control) space(id ID) *Space {
	for i := range c.Spaces {
		if c.Spaces[i].Scope == id {
			return &c.Spaces[i]
		}
	}
	return nil
}

func (c *Control) Sign(signer signing.Signer) ([]byte, Digest, error) {
	id, err := authorID(signer.Public())
	if err != nil {
		return nil, Digest{}, err
	}
	body := *c
	body.Kind, body.Version, body.Author = controlKind, 2, id
	if err := body.validate(); err != nil {
		return nil, Digest{}, err
	}
	return signStatement(signer, &body)
}

// VerifiedControl ties the decision to the authenticated Control bytes.
type VerifiedControl struct {
	id       Digest
	control  Control
	policy   *policy.Policy
	decision *policy.Decision
	roster   policy.Roster
}

func (v *VerifiedControl) ID() Digest    { return v.id }
func (v *VerifiedControl) Workspace() ID { return v.control.Workspace }

func (v *VerifiedControl) Writer(scope ID, device Digest) (signing.PublicKey, error) {
	p := v.control.principal(device)
	if p == nil || v.control.space(scope) == nil || !v.decision.Allowed(deviceName(device), policy.EnvWrite, policy.Target{Env: scopeName(scope)}) {
		return signing.PublicKey{}, ErrAuthority
	}
	return p.signingKey(), nil
}

func deviceName(id Digest) string { return hex.EncodeToString(id[:]) }
func scopeName(id ID) string      { return hex.EncodeToString(id[:]) }

func parseControl(frame []byte, id Digest) (*signed, *Control, error) {
	if len(frame) > maxFrameBytes || sha512.Sum384(frame) != id {
		return nil, nil, ErrInvalid
	}
	var envelope signed
	if err := decodeFrame(frame, &envelope); err != nil {
		return nil, nil, err
	}
	var c Control
	if err := decodeFrame(envelope.Body, &c); err != nil {
		return nil, nil, err
	}
	if err := c.validate(); err != nil {
		return nil, nil, err
	}
	return &envelope, &c, nil
}

// VerifyControl verifies genesis against a pinned address. A successor must
// name exactly the authenticated parents supplied by its caller.
func VerifyControl(ctx context.Context, frame []byte, id, genesis Digest, parents []*VerifiedControl) (*VerifiedControl, error) {
	sig, c, err := parseControl(frame, id)
	if err != nil {
		return nil, err
	}
	if len(c.Parents) != len(parents) || len(parents) == 0 && id != genesis {
		return nil, ErrAuthority
	}
	author := c.principal(c.Author)
	if len(parents) > 0 {
		author = parents[0].control.principal(c.Author)
	}
	if author == nil {
		return nil, ErrAuthority
	}
	if err := signing.Verify(author.signingKey(), signatureDomain, sig.Body, sig.Signature); err != nil {
		return nil, err
	}
	v, err := evaluateControl(ctx, id, c)
	if err != nil {
		return nil, err
	}
	for i, parent := range parents {
		if parent.id != c.Parents[i] || parent.Workspace() != c.Workspace {
			return nil, ErrAuthority
		}
		if err := parent.authorize(ctx, v, author); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func evaluateControl(ctx context.Context, id Digest, c *Control) (*VerifiedControl, error) {
	roster := c.roster()
	p, err := policy.Compile(ctx, c.Policy)
	if err != nil {
		return nil, err
	}
	d, err := p.Evaluate(ctx, roster)
	if err != nil {
		return nil, err
	}
	if len(d.Holders(policy.PolicyChange, policy.Target{})) == 0 {
		return nil, ErrAuthority
	}
	if len(c.Parents) == 0 && !d.Allowed(deviceName(c.Author), policy.PolicyChange, policy.Target{}) {
		return nil, ErrAuthority
	}
	for _, space := range c.Spaces {
		if len(d.Readers(scopeName(space.Scope))) == 0 {
			return nil, ErrAuthority
		}
	}
	return &VerifiedControl{id: id, control: *c, policy: p, decision: d, roster: roster}, nil
}

func uniqueDigests(ids []Digest) bool {
	return ids != nil && slices.IsSortedFunc(ids, compareDigest) && len(slices.Compact(slices.Clone(ids))) == len(ids)
}

func compareDigest(a, b Digest) int { return bytes.Compare(a[:], b[:]) }
