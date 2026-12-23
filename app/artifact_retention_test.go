package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestGHCRPruneChecksAndReopensWorkspaceAroundConsent(t *testing.T) {
	t.Parallel()
	a, loc, plan, backend := ghcrPruneFixture(t)
	var opens, prompts int
	a.Runtime.OpenStorage = func(string) (storage.Store, error) {
		opens++
		return backend, nil
	}
	a.Runtime.GHCRDeleteToken = func() (string, error) {
		prompts++
		if opens != 1 {
			t.Fatalf("consent requested before validated workspace preflight: %d opens", opens)
		}
		return "prune-fixture", nil
	}
	n, err := a.ArtifactPrune(t.Context(), loc, plan)
	if err != nil || n == 0 || opens != 2 || prompts != 1 {
		t.Fatalf("first prune: count=%d, opens=%d, prompts=%d, error=%v", n, opens, prompts, err)
	}
	n, err = a.ArtifactPrune(t.Context(), loc, plan)
	if err != nil || n != 0 || opens != 3 || prompts != 1 {
		t.Fatalf("repeat prune: count=%d, opens=%d, prompts=%d, error=%v", n, opens, prompts, err)
	}
}

func TestGHCRPruneRequiresFreshWorkspaceReadAfterConsent(t *testing.T) {
	t.Parallel()
	a, loc, plan, backend := ghcrPruneFixture(t)
	unavailable := errors.New("workspace temporarily unavailable")
	afterConsent := false
	a.Runtime.OpenStorage = func(string) (storage.Store, error) {
		if afterConsent {
			return nil, unavailable
		}
		return backend, nil
	}
	a.Runtime.GHCRDeleteToken = func() (string, error) {
		afterConsent = true
		return "prune-fixture", nil
	}
	n, err := a.ArtifactPrune(t.Context(), loc, plan)
	if !afterConsent || n != 0 || !errors.Is(err, unavailable) {
		t.Fatalf("prune without a fresh workspace read: consent=%v, count=%d, error=%v", afterConsent, n, err)
	}
	ids, err := backend.Discover(t.Context(), storage.ArtifactCommit)
	if err != nil || len(ids) != 1 {
		t.Fatalf("old root should remain: %v, %v", ids, err)
	}
}

func ghcrPruneFixture(t *testing.T) (*App, ArtifactLocation, artifact.Digest, storage.Store) {
	t.Helper()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	a := &App{
		DataDir: t.TempDir(), RepositoryDir: t.TempDir(), Identities: &apptest.Identities{},
		Runtime: Runtime{OpenStorage: func(string) (storage.Store, error) { return backend, nil }},
	}
	loc, err := a.ArtifactInit(ctx, "oci://ghcr.io/fixture/prune-enbu")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ArtifactApply(ctx, loc, []ArtifactInput{{
		ID: artifact.ID{1}, Source: strings.NewReader("COLOR=blue\n"),
		Metadata: artifact.Metadata{Name: ".env", Mode: artifact.Opaque, Tags: []string{}, Annotations: map[string]string{}},
	}}); err != nil {
		t.Fatal(err)
	}
	plan, err := a.ArtifactPreparePrune(ctx, loc)
	if err != nil {
		t.Fatal(err)
	}
	return a, loc, plan, backend
}
