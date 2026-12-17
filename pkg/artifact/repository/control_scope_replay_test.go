package repository

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func persistControl(t *testing.T, store storage.Store, body *Control, signer signing.Signer) artifact.Digest {
	t.Helper()
	frame, id, err := body.Sign(signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishManagement(t.Context(), store, storage.ArtifactControl, id, frame); err != nil {
		t.Fatal(err)
	}
	return id
}

// Build an authorized additive transition that the original v1 verifier
// accepts, including a scoped role evaluated against the parent's policy.
// New application operations do not create these transitions.
func addedScopeHistory(t *testing.T, w *Workspace, newScope artifact.ID, founder *Principal, signer signing.Signer) *Control {
	t.Helper()
	next, err := w.nextControl()
	if err != nil {
		t.Fatal(err)
	}
	plan := KeyPlan{Workspace: next.Workspace, Scope: newScope, Parents: next.Parents, Readers: []Reader{{Device: founder.Device, Recipient: founder.Recipient}}}
	wire, key, err := plan.Rotate(signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishManagement(t.Context(), w.repo.Store, storage.ArtifactKeys, key, wire); err != nil {
		t.Fatal(err)
	}
	next.Spaces = append(next.Spaces, Space{Scope: newScope, Keys: key, Labels: map[string]string{}})
	slices.SortFunc(next.Spaces, func(a, b Space) int { return bytes.Compare(a.Scope[:], b.Scope[:]) })
	next.Bindings = append(next.Bindings, Binding{Device: founder.Device, Role: "editor", Scope: &newScope})
	slices.SortFunc(next.Bindings, compareBinding)
	return next
}

func TestOpenHistoricalScopeAddition(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	original, added := artifact.ID{2}, artifact.ID{1}
	founder, key, signer := cutDevice(t, 1)
	store := storagetest.NewMemory()
	repo, err := Initialize(ctx, store, artifact.ID{1}, original, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	next := addedScopeHistory(t, w, added, &founder, signer)
	introduced := persistControl(t, store, next, signer)
	next.Parents, next.Spaces[0].Labels = []artifact.Digest{introduced}, map[string]string{"staging": ""}
	latest := persistControl(t, store, next, signer)

	fresh := &Repository{Store: store, Genesis: repo.Genesis}
	for _, pin := range []artifact.Digest{{}, introduced} {
		controls, err := fresh.OpenControls(ctx, pin)
		if err != nil || controls.Head.ID() != latest {
			t.Fatalf("open did not keep latest signed descendant: %v", err)
		}
		for _, scope := range []artifact.ID{original, added} {
			epoch, err := fresh.OpenEpoch(ctx, controls, scope, founder.Device, key.Identity)
			if err != nil || epoch.Scope != scope {
				t.Fatalf("opening scope %x: %v", scope, err)
			}
		}
	}
}

func TestManagementCannotPublishNewScope(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	founder, key, signer := cutDevice(t, 1)
	backing := storagetest.NewMemory()
	repo, err := Initialize(ctx, backing, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	next := addedScopeHistory(t, w, artifact.ID{1}, &founder, signer)
	repo.ControlStage = storagetest.Wrap(backing, storagetest.Hooks{
		Publish: func(context.Context, storage.Store, storage.Object) error {
			t.Error("management attempted to publish a partial transition")
			return errors.New("unexpected publish")
		},
	})
	if _, err := w.rotate(ctx, signer, key.Identity, next, nil); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatalf("rotate allowed a changed scope set: %v", err)
	}
	if _, err := w.publishControl(ctx, signer, next); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatalf("publish allowed a changed scope set: %v", err)
	}
	next.Spaces = next.Spaces[:1]
	if _, err := w.publishControl(ctx, signer, next); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatalf("publish allowed changing the scope ID: %v", err)
	}
}
