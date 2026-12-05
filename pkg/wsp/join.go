package wsp

import (
	"context"
	"errors"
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
	// Nonce makes each request a device files its own object, so one it
	// files again is never taken for the one it was approved with
	// (Principal.Request), even within the same second.
	Nonce string `cbor:"nonce,omitempty"`
}

func (r JoinRequest) DeviceID() signing.DeviceID { return r.Signing.DeviceID() }

// NewJoinRequest returns the stored bytes of a request signed by signer. name
// is the device's label, which ValidateDeviceName must accept; nonce should
// differ for every request.
func NewJoinRequest(workspace, name, recipient, nonce string, now time.Time, signer signing.Signer) ([]byte, error) {
	if err := ValidateDeviceName(name); err != nil {
		return nil, invalid("join request: %v", err)
	}
	return newRequest(JoinRequest{Workspace: workspace, Signing: signer.Public(), Recipient: recipient, CreatedAt: now.Unix(), Name: name, Nonce: nonce}, signer)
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

// PublishJoinRequest stores a request from NewJoinRequest under the order key
// of the time it was signed with and returns its name. Bytes that are no
// request are stored as the oldest, as anyone able to write to storage could.
func PublishJoinRequest(ctx context.Context, store storage.Store, blob []byte) (storage.RequestRef, error) {
	var r JoinRequest
	if s, err := DecodeSigned(blob); err == nil {
		_ = decodeCanonical(s.Body, &r)
	}
	ref := storage.RequestRef{Scope: storage.RequestScope(r.CreatedAt), Rev: storage.Sum(blob)}
	return ref, store.Publish(ctx, storage.Object{Kind: storage.KindRequest, Scope: ref.Scope, Rev: ref.Rev, Head: blob})
}

// PendingRequest is a verified request together with the name it is stored under.
type PendingRequest struct {
	JoinRequest
	storage.RequestRef
}

// maxJoinRequestBytes bounds work on an untrusted listing, including malformed
// and foreign requests, beside the MaxRequestRefs storage reads at most. It
// matches the Control DAG budget; the App's smaller display cap cannot bound
// fetching or signature verification.
const maxJoinRequestBytes = 32 << 20

// ListJoinRequests returns the verified requests storage shows, newest first
// by the time each request claims, up to storage.MaxRequestRefs of them and
// maxJoinRequestBytes: anyone who can write to storage can file requests, so
// the oldest are left unread instead of failing. Several requests from one
// device are all returned, and the admin chooses. Damaged or foreign objects,
// and requests stored under another time than the one they were signed with,
// are skipped.
func ListJoinRequests(ctx context.Context, store storage.Store, workspace string) ([]PendingRequest, error) {
	return ListJoinRequestsWith(ctx, store, nil, workspace)
}

// ListJoinRequestsWith is ListJoinRequests remembering the requests it
// verified in memo's Verifieds (the process's without one).
func ListJoinRequestsWith(ctx context.Context, store storage.Store, memo *ControlMemo, workspace string) ([]PendingRequest, error) {
	objects := verifiedsOf(memo)
	refs, err := store.DiscoverRequests(ctx)
	if err != nil {
		return nil, err
	}
	total := 0
	var out []PendingRequest
	for _, ref := range refs[:min(len(refs), storage.MaxRequestRefs)] {
		rev := ref.Rev
		blob, err := store.FetchHead(ctx, storage.KindRequest, ref.Scope, rev)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if total += len(blob); total > maxJoinRequestBytes {
			break // the older ones stay unread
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
		if storage.RequestScope(r.CreatedAt) != ref.Scope {
			continue // filed under another time than it claims
		}
		out = append(out, PendingRequest{JoinRequest: *r, RequestRef: ref})
	}
	return out, nil
}
