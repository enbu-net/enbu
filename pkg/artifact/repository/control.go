package repository

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
)

const controlKind = "enbu.control"

// Control is the signed authorization state of a workspace.
type Control struct {
	_         struct{} `cbor:",toarray"`
	Kind      string
	Version   uint64
	Workspace artifact.ID
	Parents   []artifact.Digest
	Author    artifact.Digest
	Members   []Principal
	Policy    []byte
	Bindings  []Binding
	Spaces    []Space
	Grants    []artifact.Digest
}

type Principal struct {
	_         struct{} `cbor:",toarray"`
	Device    artifact.Digest
	Algorithm signing.Algorithm
	PublicKey []byte
	Recipient string
}

type Binding struct {
	_      struct{} `cbor:",toarray"`
	Device artifact.Digest
	Role   string
	Scope  *artifact.ID
}

type Space struct {
	_          struct{} `cbor:",toarray"`
	Scope      artifact.ID
	Labels     map[string]string
	Keys       artifact.Digest
	Checkpoint *artifact.Digest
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

// validate checks both canonical orders before looking up any binding.
// Membership and scope diffs can then use the same sorted data directly.
func (c *Control) principal(id artifact.Digest) *Principal {
	i, ok := slices.BinarySearchFunc(c.Members, id, func(p Principal, key artifact.Digest) int { return artifact.CompareDigest(p.Device, key) })
	if !ok {
		return nil
	}
	return &c.Members[i]
}

func (c *Control) space(id artifact.ID) *Space {
	i, ok := slices.BinarySearchFunc(c.Spaces, id, func(s Space, key artifact.ID) int { return bytes.Compare(s.Scope[:], key[:]) })
	if !ok {
		return nil
	}
	return &c.Spaces[i]
}

func (c *Control) Sign(signer signing.Signer) ([]byte, artifact.Digest, error) {
	id, err := authorID(signer.Public())
	if err != nil {
		return nil, artifact.Digest{}, err
	}
	body := *c
	body.Kind, body.Version, body.Author = controlKind, wireVersion, id
	if err := body.validate(); err != nil {
		return nil, artifact.Digest{}, err
	}
	return signStatement(signer, &body)
}

// VerifiedControl ties the decision to the authenticated Control bytes.
type VerifiedControl struct {
	id       artifact.Digest
	control  Control
	policy   *policy.Policy
	decision *policy.Decision
	roster   policy.Roster
}

func (v *VerifiedControl) ID() artifact.Digest    { return v.id }
func (v *VerifiedControl) Workspace() artifact.ID { return v.control.Workspace }

// NeedsEnrollment distinguishes an unknown device in an existing scope from
// an enrolled device that the current policy does not let read that scope.
func (v *VerifiedControl) NeedsEnrollment(scope artifact.ID, device artifact.Digest) bool {
	return v.control.space(scope) != nil && v.control.principal(device) == nil
}

func (v *VerifiedControl) Writer(scope artifact.ID, device artifact.Digest) (signing.PublicKey, error) {
	p := v.control.principal(device)
	if p == nil || v.control.space(scope) == nil || !v.decision.Allowed(deviceName(device), policy.EnvWrite, policy.Target{Env: scopeName(scope)}) {
		return signing.PublicKey{}, artifact.ErrAuthority
	}
	return p.signingKey(), nil
}

// Encode into fixed-size stack storage. Only the returned string needs
// to survive the call; hex.EncodeToString also allocates a scratch slice.
func deviceName(id artifact.Digest) string {
	var buf [2 * len(id)]byte
	hex.Encode(buf[:], id[:])
	return string(buf[:])
}

func scopeName(id artifact.ID) string {
	var buf [2 * len(id)]byte
	hex.Encode(buf[:], id[:])
	return string(buf[:])
}

// A draft may supply parent references for loading. Only verify can
// promote these exact parsed bytes to a VerifiedControl.
type controlDraft struct {
	id       artifact.Digest
	envelope signed
	body     Control
}

func parseControl(frame []byte, id artifact.Digest) (*controlDraft, error) {
	if len(frame) > maxManagementBytes || sha512.Sum384(statementRoot(frame)) != id {
		return nil, artifact.ErrInvalid
	}
	return decodeControl(frame, id)
}

// decodeControl accepts only bytes whose content address was already checked,
// either by parseControl or by assembling a canonical, verified page table.
func decodeControl(frame []byte, id artifact.Digest) (*controlDraft, error) {
	d := &controlDraft{id: id}
	if err := artifact.DecodeBounded(frame, &d.envelope, maxManagementBytes); err != nil {
		return nil, err
	}
	if err := artifact.DecodeBounded(d.envelope.Body, &d.body, maxManagementBytes); err != nil {
		return nil, err
	}
	if err := d.body.validate(); err != nil {
		return nil, err
	}
	return d, nil
}

// VerifyControl verifies genesis against a pinned address. A successor must
// name exactly the authenticated parents supplied by its caller.
func VerifyControl(ctx context.Context, frame []byte, id, genesis artifact.Digest, parents []*VerifiedControl) (*VerifiedControl, error) {
	draft, err := parseControl(frame, id)
	if err != nil {
		return nil, err
	}
	return draft.verify(ctx, genesis, parents)
}

func (d *controlDraft) verify(ctx context.Context, genesis artifact.Digest, parents []*VerifiedControl) (*VerifiedControl, error) {
	c, sig, id := &d.body, &d.envelope, d.id
	if len(c.Parents) != len(parents) || len(parents) == 0 && id != genesis {
		return nil, artifact.ErrAuthority
	}
	signerControl := c
	if len(parents) > 0 {
		if parents[0] == nil {
			return nil, artifact.ErrAuthority
		}
		signerControl = &parents[0].control
	}
	author := signerControl.principal(c.Author)
	if author == nil {
		return nil, artifact.ErrAuthority
	}
	if err := signing.Verify(author.signingKey(), signatureDomain, sig.Body, sig.Signature); err != nil {
		return nil, err
	}
	return evaluateControl(ctx, id, c, author, parents)
}

// A child can use an already authenticated module, but its proposed bytes
// must not reach the compiler until every parent has authorized replacement.
func (c *Control) approvedPolicy(ctx context.Context, author *Principal, parents []*VerifiedControl) (*policy.Policy, error) {
	var inherited *policy.Policy
	for i, parent := range parents {
		if parent == nil || parent.id != c.Parents[i] || parent.Workspace() != c.Workspace {
			return nil, artifact.ErrAuthority
		}
		p := parent.control.principal(author.Device)
		if p == nil || !p.signingKey().Equal(author.signingKey()) || p.Recipient != author.Recipient {
			return nil, artifact.ErrAuthority
		}
		if bytes.Equal(c.Policy, parent.control.Policy) {
			inherited = parent.policy
			continue
		}
		signer := deviceName(author.Device)
		if !parent.decision.Allowed(signer, policy.PolicyChange, policy.Target{}) {
			return nil, artifact.ErrAuthority
		}
		// AllowChange sees the complete transition in authorize. It may
		// require a policy replacement to accompany another operation.
	}
	if inherited != nil {
		return inherited, nil
	}
	p, err := policy.Compile(ctx, c.Policy)
	if err != nil {
		return nil, policyFailure(ctx, err)
	}
	return p, nil
}

// Bad policy data invalidates only that Control. A local interruption or
// evaluation timeout must still abort loading, not change the selected head.
func policyFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %w", artifact.ErrInvalid, err)
}

func evaluateControl(ctx context.Context, id artifact.Digest, c *Control, author *Principal, parents []*VerifiedControl) (*VerifiedControl, error) {
	p, err := c.approvedPolicy(ctx, author, parents)
	if err != nil {
		return nil, err
	}
	roster := c.roster()
	d, err := p.Evaluate(ctx, roster)
	if err != nil {
		return nil, policyFailure(ctx, err)
	}
	if !d.HasHolder(policy.PolicyChange, policy.Target{}) {
		return nil, artifact.ErrAuthority
	}
	if len(c.Parents) == 0 && !d.Allowed(deviceName(c.Author), policy.PolicyChange, policy.Target{}) {
		return nil, artifact.ErrAuthority
	}
	for _, env := range roster.Envs {
		if !d.HasHolder(policy.EnvRead, policy.Target{Env: env.ID}) {
			return nil, artifact.ErrAuthority
		}
	}
	v := &VerifiedControl{id: id, control: *c, policy: p, decision: d, roster: roster}
	for _, parent := range parents {
		if err := parent.authorize(ctx, v, author); err != nil {
			return nil, err
		}
	}
	return v, nil
}
