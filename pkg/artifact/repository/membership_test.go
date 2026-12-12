package repository

import (
	"bytes"
	"context"
	"io"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestMembershipCutPreservesLiveArtifacts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, founderAge, founderSigner := cutDevice(t, 0)
	joiner, joinerAge, _ := cutDevice(t, 1)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, founderSigner, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	workspace := cutWorkspace(t, ctx, repo, founder.Device, founderAge.Identity)
	commit, err := workspace.StageEdit(ctx, store, founderSigner, []artifact.Change{edit(1, inline([]byte("current")))})
	if err != nil {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, founder.Device, founderAge.Identity)
	oldKey := workspace.KeysID()
	if _, err := workspace.Admit(ctx, founderSigner, founderAge.Identity, &joiner); err != nil {
		t.Fatal(err)
	}
	joined := cutWorkspace(t, ctx, repo, joiner.Device, joinerAge.Identity)
	var out bytes.Buffer
	if err := joined.Read(ctx, artifact.Version{Commit: commit, Artifact: artifact.ID{1}}, &out); err != nil || out.String() != "current" {
		t.Fatal(err)
	}
	version := artifact.Version{Commit: commit, Artifact: artifact.ID{1}}
	if err := joined.HistoricalExport(ctx, joiner.Device, joinerAge.Identity, version, io.Discard); err == nil {
		t.Fatal("join exposed prior epoch")
	}
	workspace = cutWorkspace(t, ctx, repo, founder.Device, founderAge.Identity)
	if _, err := workspace.GrantEarlierEpoch(ctx, founderSigner, founderAge.Identity, joiner.Device, oldKey); err != nil {
		t.Fatal(err)
	}
	joined = cutWorkspace(t, ctx, repo, joiner.Device, joinerAge.Identity)
	if err := joined.HistoricalExport(ctx, joiner.Device, joinerAge.Identity, version, io.Discard); err != nil {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, founder.Device, founderAge.Identity)
	if _, err := workspace.Remove(ctx, founderSigner, founderAge.Identity, joiner.Device); err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.OpenEpoch(ctx, controls, artifact.ID{2}, joiner.Device, joinerAge.Identity); err == nil {
		t.Fatal("removed device opened next epoch")
	}
}

func cutDevice(t *testing.T, n byte) (Principal, *age.KeyPair, signing.Signer) {
	t.Helper()
	seed := make([]byte, signing.SoftwareSeedSize)
	seed[0] = n
	signer, err := signing.NewSoftwareSigner(seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = signer.Close() })
	_, key := testReader(t, artifact.Digest{})
	p, err := NewPrincipal(signer.Public(), key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return p, key, signer
}

func cutWorkspace(t *testing.T, ctx context.Context, repo *Repository, device artifact.Digest, identity agefile.Identity) *Workspace {
	t.Helper()
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	key, err := repo.OpenEpoch(ctx, controls, artifact.ID{2}, device, identity)
	if err != nil {
		t.Fatal(err)
	}
	w, pending, err := repo.OpenWorkspace(ctx, controls, key)
	if err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
	return w
}
