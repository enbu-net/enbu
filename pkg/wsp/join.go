package wsp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// JoinRequest is signed by the requesting device's own key, proving it holds
// the signing key it names. That proves possession, not membership.
type JoinRequest struct {
	Workspace string            `cbor:"workspace"`
	Signing   signing.PublicKey `cbor:"signing"`
	Recipient string            `cbor:"recipient"`
	CreatedAt int64             `cbor:"created_at"` // unix seconds, display only
	// Name is the device's own label, display only; see Principal.Name.
	Name string `cbor:"name,omitempty"`
}

func (r JoinRequest) DeviceID() signing.DeviceID { return r.Signing.DeviceID() }

// NewJoinRequest returns the stored bytes of a request signed by signer. name
// is the device's label, which ValidateDeviceName must accept.
func NewJoinRequest(workspace, name, recipient string, now time.Time, signer signing.Signer) ([]byte, error) {
	if err := ValidateDeviceName(name); err != nil {
		return nil, invalid("join request: %v", err)
	}
	return newRequest(JoinRequest{Workspace: workspace, Signing: signer.Public(), Recipient: recipient, CreatedAt: now.Unix(), Name: name}, signer)
}

func newRequest(r JoinRequest, signer signing.Signer) ([]byte, error) {
	body, err := encMode.Marshal(r)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(signing.DomainJoin, body)
	if err != nil {
		return nil, err
	}
	return Signed{Body: body, Signature: sig}.Encode()
}

// VerifyJoinRequest checks a stored request. The device it names is derived
// from the key inside, so nobody can file a request under another device.
func VerifyJoinRequest(workspace string, blob []byte) (*JoinRequest, error) {
	s, err := DecodeSigned(blob)
	if err != nil {
		return nil, err
	}
	var r JoinRequest
	if err := decodeCanonical(s.Body, &r); err != nil {
		return nil, err
	}
	if r.Workspace != workspace {
		return nil, invalid("join request is for another workspace")
	}
	if err := r.Signing.Validate(); err != nil {
		return nil, invalid("join request key: %v", err)
	}
	if _, err := age.ParseRecipient(r.Recipient); err != nil {
		return nil, invalid("join request recipient: %v", err)
	}
	if err := ValidateDeviceName(r.Name); err != nil {
		return nil, invalid("join request: %v", err)
	}
	if err := signing.Verify(r.Signing, signing.DomainJoin, s.Body, s.Signature); err != nil {
		return nil, invalid("join request signature: %v", err)
	}
	return &r, nil
}

// PublishJoinRequest stores a request from NewJoinRequest and returns its revision.
func PublishJoinRequest(ctx context.Context, store storage.Store, blob []byte) (digest.Digest, error) {
	rev := digest.SHA384.FromBytes(blob)
	return rev, store.Publish(ctx, storage.Object{Kind: storage.KindRequest, Rev: rev, Head: blob})
}

// PendingRequest is a verified request together with the revision it is stored under.
type PendingRequest struct {
	JoinRequest
	Rev digest.Digest
}

// maxJoinRequestRefs and maxJoinRequestBytes bound work on an untrusted listing,
// including malformed and foreign requests. They match the Control DAG budgets;
// the App's smaller display cap cannot bound fetching or signature verification.
const (
	maxJoinRequestRefs  = storage.MaxRequestRefs
	maxJoinRequestBytes = 32 << 20
)

// ListJoinRequests returns the verified requests storage shows, sorted by
// revision. Several requests from one device are all returned: storage listing
// order says nothing about which is newest, so the admin chooses. Damaged or
// foreign objects are skipped.
func ListJoinRequests(ctx context.Context, store storage.Store, workspace string) ([]PendingRequest, error) {
	return ListJoinRequestsWith(ctx, store, nil, workspace)
}

// ListJoinRequestsWith is ListJoinRequests remembering the requests it
// verified in memo's Verifieds (the process's without one).
func ListJoinRequestsWith(ctx context.Context, store storage.Store, memo *ControlMemo, workspace string) ([]PendingRequest, error) {
	objects := verifiedsOf(memo)
	revs, err := store.Discover(ctx, storage.KindRequest, "")
	if errors.Is(err, storage.ErrDiscoveryLimit) {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if err != nil {
		return nil, err
	}
	if len(revs) > maxJoinRequestRefs {
		return nil, invalid("too many join requests")
	}
	total := 0
	var out []PendingRequest
	for _, rev := range revs {
		blob, err := store.FetchHead(ctx, storage.KindRequest, "", rev)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) {
			continue
		}
		if err != nil {
			return nil, err
		}
		total += len(blob)
		if total > maxJoinRequestBytes {
			return nil, invalid("join requests exceed the read budget")
		}
		// A request this device verified is not checked again; its name is
		// the digest of the bytes just fetched.
		r := objects.joinRequest(rev)
		if r == nil || r.Workspace != workspace || digest.SHA384.FromBytes(blob) != rev {
			if r, err = VerifyJoinRequest(workspace, blob); err != nil {
				continue
			}
			objects.rememberJoinRequest(rev, r)
		}
		out = append(out, PendingRequest{JoinRequest: *r, Rev: rev})
	}
	return out, nil
}
