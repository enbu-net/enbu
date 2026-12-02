package wsp

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// FounderRoles are the roles the founder gets in the default policy.
var FounderRoles = []string{"admin", "member"}

// NewGenesis signs the genesis Control for a workspace founded by founder,
// with the default policy and FounderRoles, and returns its stored bytes and digest, without publishing anything. A caller
// that must record the digest locally can do that first and publish afterwards,
// so a failure to record it never leaves a published control nobody trusts.
func NewGenesis(workspace string, founder Principal, signer signing.Signer) ([]byte, digest.Digest, error) {
	c := Control{Workspace: workspace, Principals: []Principal{founder}, Author: founder.ID, Policy: policy.DefaultSource()}
	for _, role := range FounderRoles {
		c.Bindings = append(c.Bindings, Binding{Device: founder.ID, Role: role})
	}
	blob, err := SignControl(nil, c, signer)
	if err != nil {
		return nil, "", err
	}
	d := digest.FromBytes(blob)
	if _, err := VerifyGenesis(workspace, blob, d); err != nil {
		return nil, "", err
	}
	return blob, d, nil
}

func publishControl(ctx context.Context, store storage.Store, blob []byte) error {
	return store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: digest.FromBytes(blob), Head: blob})
}

// PublishGenesis stores a genesis Control from NewGenesis.
func PublishGenesis(ctx context.Context, store storage.Store, blob []byte) error {
	return publishControl(ctx, store, blob)
}

// FindGenesis returns the genesis Control of workspace that author signed, or
// nil when storage shows none. Only the author's key can sign one, so a
// founder whose publish reply was lost recognises its own genesis by it. When
// there are several, the smallest digest wins.
func FindGenesis(ctx context.Context, store storage.Store, workspace string, author signing.DeviceID) (*Verified, error) {
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return nil, err
	}
	if len(revs) > maxControls {
		return nil, invalid(msgControlTooLarge)
	}
	revs = append([]digest.Digest(nil), revs...)
	sortDigests(revs)
	for _, rev := range revs {
		blob, err := store.FetchHead(ctx, storage.KindControl, "", rev)
		switch {
		case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):
			continue
		case err != nil:
			return nil, err
		}
		if len(blob) > maxControlBytes {
			continue
		}
		if v, err := VerifyGenesis(workspace, blob, rev); err == nil && v.Author == author {
			return v, nil
		}
	}
	return nil, nil
}

// CreateControl signs and publishes the genesis Control.
func CreateControl(ctx context.Context, store storage.Store, workspace string, founder Principal, signer signing.Signer) (*Verified, error) {
	blob, d, err := NewGenesis(workspace, founder, signer)
	if err != nil {
		return nil, err
	}
	v, err := VerifyGenesis(workspace, blob, d)
	if err != nil {
		return nil, err
	}
	if err := PublishGenesis(ctx, store, blob); err != nil {
		return nil, err
	}
	return v, nil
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
