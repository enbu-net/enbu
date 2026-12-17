package repository

import (
	"bytes"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestScopedAdmissionUsesOnlyTheReviewedRoleAndScope(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		role  string
		write bool
	}{
		{ScopedViewerRole, false},
		{ScopedEditorRole, true},
	} {
		t.Run(tc.role, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			store := storagetest.NewMemory()
			owner, ownerKey, signer := cutDevice(t, 1)
			member, key, _ := cutDevice(t, 2)
			scope := artifact.ID{2}
			repo, err := Initialize(ctx, store, artifact.ID{1}, scope, signer, owner.Recipient)
			if err != nil {
				t.Fatal(err)
			}
			w := cutWorkspace(t, ctx, repo, owner.Device, ownerKey.Identity)
			prior := w.KeysID()
			commit, err := w.StageEdit(ctx, store, signer, []artifact.Change{edit(1, inline([]byte("shared color")))})
			if err != nil {
				t.Fatal(err)
			}
			w = cutWorkspace(t, ctx, repo, owner.Device, ownerKey.Identity)
			control, err := w.AdmitScoped(ctx, signer, ownerKey.Identity, &member, scope, tc.role)
			if err != nil {
				t.Fatal(err)
			}
			joined := cutWorkspace(t, ctx, repo, member.Device, key.Identity)
			head := joined.controls.Head
			if head.ID() != control || joined.KeysID() == prior {
				t.Fatal("the new role and keys must become active together")
			}
			assertScopedBinding(t, head, member.Device, scope, tc.role, tc.write)
			if !head.decision.Allowed(deviceName(owner.Device), policy.PolicyChange, policy.Target{}) {
				t.Fatal("the administrator must retain their role")
			}
			var content bytes.Buffer
			err = joined.Read(ctx, artifact.Version{Commit: commit, Artifact: artifact.ID{1}}, &content)
			if err != nil || content.String() != "shared color" {
				t.Fatalf("read current version: %v", err)
			}
		})
	}
}

func assertScopedBinding(t *testing.T, head *VerifiedControl, device artifact.Digest, scope artifact.ID, role string, write bool) {
	t.Helper()
	bindings := 0
	for _, binding := range head.control.Bindings {
		if binding.Device != device {
			continue
		}
		bindings++
		if binding.Role != role || binding.Scope == nil || *binding.Scope != scope {
			t.Fatalf("unexpected signed binding: %+v", binding)
		}
	}
	user, target := deviceName(device), policy.Target{Env: scopeName(scope)}
	if bindings != 1 || !head.decision.Allowed(user, policy.EnvRead, target) ||
		head.decision.Allowed(user, policy.EnvWrite, target) != write ||
		head.decision.Allowed(user, policy.EnvRead, policy.Target{Env: policy.UnlistedEnv}) ||
		head.decision.Allowed(user, policy.PolicyChange, policy.Target{}) {
		t.Fatal("signed policy did not preserve the reviewed role boundaries")
	}
}
