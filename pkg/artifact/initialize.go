package artifact

import (
	"context"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Initialize publishes the first scope's Keys, then the signed trust root.
// Its caller persists the returned root and shares it through a trusted channel.
func Initialize(ctx context.Context, s storage.Store, workspace, scope ID, signer signing.Signer, recipient string) (*Repository, error) {
	principal, err := NewPrincipal(signer.Public(), recipient)
	if err != nil {
		return nil, err
	}
	parents := []Digest{}
	plan := KeyPlan{Workspace: workspace, Scope: scope, Parents: parents, Readers: []Reader{{Device: principal.Device, Recipient: recipient}}}
	keys, keyID, err := plan.Rotate(signer)
	if err != nil {
		return nil, err
	}
	root := Control{
		Workspace: workspace, Parents: parents, Members: []Principal{principal}, Policy: policy.DefaultSource(),
		Bindings: []Binding{{Device: principal.Device, Role: "admin"}, {Device: principal.Device, Role: "member"}},
		Spaces:   []Space{{Scope: scope, Labels: map[string]string{}, Keys: keyID}}, Grants: []Digest{},
	}
	wire, id, err := root.Sign(signer)
	if err != nil {
		return nil, err
	}
	if _, err := VerifyControl(ctx, wire, id, id, nil); err != nil {
		return nil, err
	}
	if err := s.Publish(ctx, storage.Object{Kind: storage.ArtifactKeys, Rev: address(keyID), Head: keys}); err != nil {
		return nil, err
	}
	if err := s.Publish(ctx, storage.Object{Kind: storage.ArtifactControl, Rev: address(id), Head: wire}); err != nil {
		return nil, err
	}
	return &Repository{Store: s, Genesis: id}, nil
}

func DeviceAddress(key signing.PublicKey) (Digest, error) { return authorID(key) }
