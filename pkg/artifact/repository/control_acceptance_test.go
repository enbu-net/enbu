package repository

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestPolicySelectionUsesTheParentRoster(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	founder, key, signer := cutDevice(t, 1)
	member, _, _ := cutDevice(t, 2)
	repo, err := Initialize(ctx, storagetest.NewMemory(), artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, founder.Device, key.Identity)
	if _, err := w.Admit(ctx, signer, key.Identity, &member); err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, repo.Genesis)
	if err != nil {
		t.Fatal(err)
	}
	before, parent := controls.records[repo.Genesis], controls.Head
	if parent.policy != before.policy || before.decision.Allowed(deviceName(member.Device), policy.EnvRead, policy.Target{Env: scopeName(artifact.ID{2})}) {
		t.Fatal("the prepared policy, but not the decision, should be shared")
	}
	if _, err := parent.Writer(artifact.ID{2}, member.Device); err != nil {
		t.Fatal(err)
	}
	next := parent.control
	next.Parents = []artifact.Digest{parent.id}
	parents := []*VerifiedControl{parent}
	next.Policy = []byte("package")
	if _, err := next.approvedPolicy(ctx, &member, parents); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal("expected authority check before compilation", err)
	}
	if _, err := next.approvedPolicy(ctx, &founder, parents); !errors.Is(err, artifact.ErrInvalid) || !errors.Is(err, policy.ErrInvalidPolicy) {
		t.Fatal("lost policy error identity", err)
	}
	next.Policy = parent.control.Policy
	next.Spaces = append(slices.Clone(parent.control.Spaces), Space{Scope: artifact.ID{3}})
	if _, err := next.approvedPolicy(ctx, &founder, parents); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("changed scope count", err)
	}
	next.Spaces = next.Spaces[1:]
	if _, err := next.approvedPolicy(ctx, &founder, parents); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("changed scope identity", err)
	}
}

func TestDiscoveryKeepsValidControlsWhenAnotherPolicyHasNoDecision(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	founder, _, signer := cutDevice(t, 1)
	store := storagetest.NewMemory()
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, repo.Genesis)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(source []byte) artifact.Digest {
		t.Helper()
		c := controls.Head.control
		c.Parents, c.Policy = []artifact.Digest{repo.Genesis}, source
		frame, id, err := c.Sign(signer)
		if err != nil {
			t.Fatal(err)
		}
		if err := publishManagement(ctx, store, storage.ArtifactControl, id, frame); err != nil {
			t.Fatal(err)
		}
		return id
	}
	incomplete := publish([]byte("package enbu\n"))
	valid := publish(append(policy.DefaultSource(), '\n'))
	got, err := repo.OpenControls(ctx, repo.Genesis)
	if err != nil || got.Head.id != valid || len(got.records) != 2 {
		t.Fatal("did not retain valid history", err)
	}
	if _, err := repo.OpenControls(ctx, incomplete); !errors.Is(err, artifact.ErrInvalid) || !errors.Is(err, policy.ErrInvalidDecision) {
		t.Fatal("a bad pin must fail explicitly", err)
	}
}

func TestLocalInterruptionIsNotInvalidPolicy(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := policyFailure(ctx, policy.ErrInvalidPolicy); !errors.Is(err, context.Canceled) || errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if err := policyFailure(t.Context(), context.DeadlineExceeded); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
