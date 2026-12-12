package repository

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Initialize publishes the first scope's Keys, then the signed trust root.
// Its caller persists the returned root and shares it through a trusted channel.
func Initialize(ctx context.Context, s storage.Store, workspace, scope artifact.ID, signer signing.Signer, recipient string) (*Repository, error) {
	principal, err := NewPrincipal(signer.Public(), recipient)
	if err != nil {
		return nil, err
	}
	parents := []artifact.Digest{}
	plan := KeyPlan{Workspace: workspace, Scope: scope, Parents: parents, Readers: []Reader{{Device: principal.Device, Recipient: recipient}}}
	keys, keyID, err := plan.Rotate(signer)
	if err != nil {
		return nil, err
	}
	root := Control{
		Workspace: workspace, Parents: parents, Members: []Principal{principal}, Policy: policy.DefaultSource(),
		Bindings: []Binding{{Device: principal.Device, Role: "admin"}, {Device: principal.Device, Role: "member"}},
		Spaces:   []Space{{Scope: scope, Labels: map[string]string{}, Keys: keyID}}, Grants: []artifact.Digest{},
	}
	wire, id, err := root.Sign(signer)
	if err != nil {
		return nil, err
	}
	if _, err := VerifyControl(ctx, wire, id, id, nil); err != nil {
		return nil, err
	}
	if err := publishManagement(ctx, s, storage.ArtifactKeys, keyID, keys); err != nil {
		return nil, err
	}
	if err := publishManagement(ctx, s, storage.ArtifactControl, id, wire); err != nil {
		return nil, err
	}
	return &Repository{Store: s, Genesis: id}, nil
}

func DeviceAddress(key signing.PublicKey) (artifact.Digest, error) { return authorID(key) }
