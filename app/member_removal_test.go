package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestRemoveMemberStopsWhenLatestValueCannotBeAccepted(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	target := mustMember(t, alice, bob).DeviceID
	if err := bob.AddVariable(bg, Env("default"), "", "LATEST", "bob"); err != nil {
		t.Fatal(err)
	}
	base := alice.Storage
	readErr := errors.New("temporary payload failure")
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		OpenPayload: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) (io.ReadCloser, error) {
			return nil, readErr
		},
	})
	if err := alice.RemoveMember(bg, target); !errors.Is(err, readErr) {
		t.Fatalf("removing a member after a failed read: %v", err)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 2 {
		t.Fatalf("membership changed: %+v %v", members, err)
	}
	alice.Storage = base
	if err := alice.RemoveMember(bg, target); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice)["LATEST"]; got != "bob" {
		t.Fatalf("latest value = %q", got)
	}
}

func TestRemoveMemberQuarantinesTargetHeadFlood(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	target := mustMember(t, alice, bob).DeviceID
	s, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	read, err := s.readResource(bg, resource, false)
	if err != nil {
		t.Fatal(err)
	}
	parents := read.parents()
	attackerHeads := map[digest.Digest]bool{}
	for i := range 3 {
		st, err := s.writeState(bg, resource, asEnvContent(map[string]string{"BOB": fmt.Sprintf("%d", i)}), parents)
		if err != nil {
			t.Fatal(err)
		}
		attackerHeads[st.Digest] = true
	}
	s.Close()

	alice.Limits.ResourceHeads = 2
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			if kind == storage.KindState && attackerHeads[rev] {
				t.Errorf("opened quarantined payload %s", rev)
			}
			return next.OpenPayload(ctx, kind, scope, rev)
		},
	})
	removal := alice.RemoveMember(bg, target)
	if !apperr.Is(removal, apperr.CodeRemovalWriteRace) {
		t.Fatalf("removal after head flood: %v", removal)
	}
	if targets := removalReviewTargets(removal); len(targets) != len(attackerHeads) {
		t.Fatalf("quarantined review targets = %v", targets)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 1 || !members[0].Self {
		t.Fatalf("membership after quarantine: %+v, %v", members, err)
	}
	if got := listOK(t, alice); got["KEY"] != "v1" || got["BOB"] != "" {
		t.Fatalf("content after quarantine: %v", got)
	}
}

func TestRemoveMemberDoesNotRepublishAncestorAfterConcurrentWrite(t *testing.T) {
	t.Parallel()
	t.Run("visible at first sync read", func(t *testing.T) {
		t.Parallel()
		checkConcurrentRemovalWrite(t, false)
	})
	t.Run("visible at final sync read", func(t *testing.T) {
		t.Parallel()
		checkConcurrentRemovalWrite(t, true)
	})
}

func checkConcurrentRemovalWrite(t *testing.T, late bool) {
	t.Helper()
	alice := newAlice(t)
	bob := approved(t, alice)
	target := mustMember(t, alice, bob).DeviceID
	var latest digest.Digest
	var statePublishes int
	listLatest := !late
	base := alice.Storage
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			revisions, err := next.Discover(ctx, kind, scope)
			if kind == storage.KindState && !listLatest && latest != "" {
				revisions = slices.DeleteFunc(slices.Clone(revisions), func(d digest.Digest) bool { return d == latest })
			}
			return revisions, err
		},
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			if kind == storage.KindState && latest != "" {
				listLatest = true
			}
			return next.OpenPayload(ctx, kind, scope, rev)
		},
		Publish: func(ctx context.Context, next storage.Store, object storage.Object) error {
			switch object.Kind { //nolint:exhaustive // only these kinds race with the removal.
			case storage.KindControl:
				if err := bob.AddVariable(ctx, Env("default"), "", "LATEST", "bob"); err != nil {
					return err
				}
				history, err := bob.ListHistory(ctx, "default")
				if err != nil {
					return err
				}
				latest = digest.NewDigestFromEncoded(digest.SHA384, history[len(history)-1].Tag)
			case storage.KindState:
				statePublishes++
			}
			return next.Publish(ctx, object)
		},
	})
	err := alice.RemoveMember(bg, target)
	if !apperr.Is(err, apperr.CodeRemovalWriteRace) {
		t.Fatalf("removal result: %v", err)
	}
	if params := apperr.PayloadOf(err).Params; params["targets"] == "" || !strings.HasSuffix(params["targets"], " "+latest.String()) {
		t.Fatalf("recovery target: %+v", params)
	}
	if latest == "" || statePublishes != 0 {
		t.Fatalf("concurrent revision = %v, re-encryption writes = %d", latest, statePublishes)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 1 || !members[0].Self {
		t.Fatalf("Control was not published: %+v %v", members, err)
	}
	cfg, err := alice.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	scope := storage.StateScope(cfg.WorkspaceID, cfg.Resource("default"))
	if _, err := base.FetchHead(bg, storage.KindState, scope, latest); err != nil {
		t.Fatalf("concurrent revision was lost: %v", err)
	}
	alice.Storage = base
	if err := alice.AddVariable(bg, Env("default"), "", "CONTINUING", "alice"); err != nil {
		t.Fatal(err)
	}
	preview, err := alice.ReviewRemovedRevision(bg, "default", latest.String(), "")
	if err != nil || len(preview.Diff.Added) != 1 || preview.Diff.Added[0] != "LATEST" {
		t.Fatalf("review: %+v, %v", preview, err)
	}
	if got := listOK(t, alice)["LATEST"]; got != "" {
		t.Fatalf("inspection accepted the revision: %q", got)
	}
	if err := alice.AddVariable(bg, Env("default"), "", "AFTER_PREVIEW", "keep"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ReviewRemovedRevision(bg, cfg.Resource("default"), latest.String(), preview.Baseline); !apperr.Is(err, apperr.CodeRecoveryPreviewChanged) {
		t.Fatalf("stale recovery preview: %v", err)
	}
	preview, err = alice.ReviewRemovedRevision(bg, "default", latest.String(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ReviewRemovedRevision(bg, cfg.Resource("default"), latest.String(), preview.Baseline); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice); got["LATEST"] != "bob" || got["CONTINUING"] != "alice" || got["AFTER_PREVIEW"] != "keep" {
		t.Fatalf("acceptance lost a write: %+v", got)
	}
}

func TestReviewRemovedRevisionRefusesRecoveryIfAdministratorIsDemoted(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	carol := approved(t, alice)
	bob := approved(t, alice)
	if err := alice.SetRole(bg, mustMember(t, alice, carol).DeviceID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	aliceID := mustMember(t, carol, alice).DeviceID
	bobID := mustMember(t, alice, bob).DeviceID
	base := alice.Storage
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, object storage.Object) error {
			if object.Kind == storage.KindControl {
				if err := bob.AddVariable(ctx, Env("default"), "", "LATEST", "bob"); err != nil {
					return err
				}
			}
			return next.Publish(ctx, object)
		},
	})
	removal := alice.RemoveMember(bg, bobID)
	if !apperr.Is(removal, apperr.CodeRemovalWriteRace) {
		t.Fatalf("removal result: %v", removal)
	}
	resource, revision, _ := strings.Cut(apperr.PayloadOf(removal).Params["targets"], " ")

	preview, err := alice.ReviewRemovedRevision(bg, resource, revision, "")
	if err != nil {
		t.Fatal(err)
	}
	demoted := false
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			if !demoted {
				demoted = true
				if err := carol.SetRole(ctx, aliceID, "admin", "", false); err != nil {
					return nil, err
				}
			}
			return next.OpenPayload(ctx, kind, scope, rev)
		},
	})
	if _, err := alice.ReviewRemovedRevision(bg, resource, revision, preview.Baseline); !apperr.Is(err, apperr.CodeRecoveryPreviewChanged) || !errors.Is(err, errControlMoved) {
		t.Fatalf("recovery after demotion: %v", err)
	}
	if !demoted || listOK(t, carol)["LATEST"] != "" {
		t.Fatal("the demoted administrator published a recovery")
	}
	alice.Storage = base
	if _, err := alice.ReviewRemovedRevision(bg, resource, revision, preview.Baseline); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("recovery by a member: %v", err)
	}
	preview, err = carol.ReviewRemovedRevision(bg, resource, revision, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := carol.ReviewRemovedRevision(bg, resource, revision, preview.Baseline); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, alice)["LATEST"]; got != "bob" {
		t.Fatalf("recovery was not published to other devices: %q", got)
	}
}

func TestReviewRemovedRevisionRecoversAllReportedResources(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := bob.CreateEnvironment(bg, "qa"); err != nil {
		t.Fatal(err)
	}
	if err := bob.AddVariable(bg, Env("qa"), "", "BASE", "qa"); err != nil {
		t.Fatal(err)
	}
	cfg, err := bob.loadProject()
	if err != nil {
		t.Fatal(err)
	}
	qa := resourceOf(t, bob, "qa")
	bobID := mustMember(t, alice, bob).DeviceID
	base := alice.Storage
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, object storage.Object) error {
			if object.Kind == storage.KindControl {
				for _, env := range []string{"default", "qa"} {
					if err := bob.AddVariable(ctx, Env(env), "", "LATEST", "bob"); err != nil {
						return err
					}
				}
			}
			return next.Publish(ctx, object)
		},
	})
	removal := alice.RemoveMember(bg, bobID)
	if !apperr.Is(removal, apperr.CodeRemovalWriteRace) {
		t.Fatalf("removal result: %v", removal)
	}
	lines := strings.Split(apperr.PayloadOf(removal).Params["targets"], "\n")
	if len(lines) != 2 {
		t.Fatalf("recovery targets: %v", lines)
	}
	alice.Storage = base
	if err := alice.AddVariable(bg, Env("default"), "", "LATEST", "different"); err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		resource, revision, _ := strings.Cut(line, " ")
		if resource == cfg.Resource("default") {
			preview, err := alice.ReviewRemovedRevision(bg, resource, revision, "")
			if err != nil || !slices.Equal(preview.Kept, []string{"LATEST"}) || len(preview.Diff.Added) != 0 {
				t.Fatalf("conflicting revision preview: %+v, %v", preview, err)
			}
			if _, err := alice.ReviewRemovedRevision(bg, resource, revision, preview.Baseline); err != nil {
				t.Fatal(err)
			}
			if got := listOK(t, alice)["LATEST"]; got != "different" {
				t.Fatalf("preview changed the current value: %q", got)
			}
			continue
		}
		if resource != qa {
			t.Fatalf("unexpected resource: %q", resource)
		}
		preview, err := alice.ReviewRemovedRevision(bg, resource, revision, "")
		if err != nil || !slices.Equal(preview.Diff.Added, []string{"LATEST"}) {
			t.Fatalf("preview in unlisted environment: %+v, %v", preview, err)
		}
		if _, err := alice.ReviewRemovedRevision(bg, resource, revision, preview.Baseline); err != nil {
			t.Fatalf("recovery in unlisted environment: %v", err)
		}
	}
}

func TestRemovalReadFailureReportsIncompleteReEncryption(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	target := mustMember(t, alice, bob).DeviceID
	var committed bool
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, object storage.Object) error {
			err := next.Publish(ctx, object)
			if err == nil && object.Kind == storage.KindControl {
				committed = true
			}
			return err
		},
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
			if committed && kind == storage.KindState {
				return nil, io.ErrUnexpectedEOF
			}
			return next.Discover(ctx, kind, scope)
		},
	})
	err := alice.RemoveMember(bg, target)
	if !committed || !apperr.Is(err, apperr.CodeReencryptIncomplete) || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("partial removal: committed=%t, error=%v", committed, err)
	}
}

func TestRemoveMemberRejectsUnavailableRevisionMetadata(t *testing.T) {
	t.Parallel()
	for _, failure := range []error{storage.ErrNotFound, storage.ErrCorrupt} {
		t.Run(failure.Error(), func(t *testing.T) {
			t.Parallel()
			alice := newAlice(t)
			bob := approved(t, alice)
			target := mustMember(t, alice, bob).DeviceID
			if err := bob.AddVariable(bg, Env("default"), "", "LATEST", "bob"); err != nil {
				t.Fatal(err)
			}
			s, err := bob.openSession(bg)
			if err != nil {
				t.Fatal(err)
			}
			view, err := s.loadResource(bg, s.resource("default"))
			s.Close()
			if err != nil || len(view.Heads) != 1 {
				t.Fatalf("read Bob's head: %v", err)
			}
			base := alice.Storage
			latest := view.Heads[0].Digest
			alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
				FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
					if kind == storage.KindState && rev == latest {
						return nil, failure
					}
					return next.FetchHead(ctx, kind, scope, rev)
				},
			})
			if err := alice.RemoveMember(bg, target); !apperr.Is(err, apperr.CodeUntrusted) {
				t.Fatalf("removing a member after failing to fetch a listed revision: %v", err)
			}
			alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
				Discover: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string) ([]digest.Digest, error) {
					if kind == storage.KindCompaction {
						t.Error("ordinary secret read looked up compactions for unverified metadata")
						return nil, errors.New("compaction lookup unavailable")
					}
					return next.Discover(ctx, kind, scope)
				},
			})
			got, err := alice.ListVariables(bg, "default", "")
			if err != nil || got["KEY"] != "v1" {
				t.Fatalf("ordinary read result = %v, %v", got, err)
			}

			_ = mustMember(t, alice, bob)
		})
	}
}

func TestRemoveMemberRechecksControlAfterAcceptingStates(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	aliceID := mustMember(t, alice, alice).DeviceID
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "admin", "", true); err != nil {
		t.Fatal(err)
	}
	if err := bob.AddVariable(bg, Env("default"), "", "LATEST", "bob"); err != nil {
		t.Fatal(err)
	}
	demoted := false
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			if !demoted {
				demoted = true
				if err := bob.SetRole(ctx, aliceID, "admin", "", false); err != nil {
					return nil, err
				}
			}
			return next.OpenPayload(ctx, kind, scope, rev)
		},
	})
	if err := alice.RemoveMember(bg, bobID); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("removal did not detect changed Control: %v", err)
	}
	if got := mustMember(t, alice, alice); got.ManagesMembers {
		t.Fatalf("demotion did not remain the current Control: %+v", got)
	}
	_ = mustMember(t, alice, bob)
}

// A removed device, which may be lost or stolen, is not listed as asking to
// join again: the request it was approved with goes with it. Asking again
// lists it, and an admin may approve it.
func TestARemovedDeviceIsNotListedAsPending(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	id := mustMember(t, alice, bob).DeviceID
	// The first removal cannot delete, as when its reply was lost before
	// it got that far.
	base := alice.Storage
	alice.Storage = storagetest.Wrap(base, storagetest.Hooks{
		Delete: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) error {
			return errors.New("delete lost")
		},
	})
	if err := alice.RemoveMember(bg, id); err != nil {
		t.Fatal(err)
	}
	if reqs, err := alice.ListJoinRequests(bg); err != nil || len(reqs) != 0 {
		t.Fatalf("the request it was approved with is pending again: %v, %v", reqs, err)
	}
	if err := alice.ApproveMember(bg, id, ""); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("approving the request a removed device was approved with: %v", err)
	}
	alice.Storage = base
	// Running the removal again finishes it and deletes the old request.
	if err := alice.RemoveMember(bg, id); err != nil {
		t.Fatal(err)
	}
	if reqs, err := alice.ListJoinRequests(bg); err != nil || len(reqs) != 0 {
		t.Fatalf("pending after the removal: %v, %v", reqs, err)
	}
	// Its new request may be signed in the same second as the one it was
	// approved with.
	if _, err := bob.InitializeRepository(bg, InitOptions{}); err != nil {
		t.Fatal(err)
	}
	// Running it again once the device asked again keeps the new request.
	if err := alice.RemoveMember(bg, id); err != nil {
		t.Fatal(err)
	}
	if reqs, err := alice.ListJoinRequests(bg); err != nil || len(reqs) != 1 {
		t.Fatalf("pending after asking again: %v, %v", reqs, err)
	}
	if err := alice.ApproveMember(bg, id, ""); err != nil {
		t.Fatal(err)
	}
	if got := listOK(t, bob); got["KEY"] == "" {
		t.Fatalf("bob reads %v after rejoining", got)
	}
}

func TestInitOfAMemberWhoCannotReadJoins(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	id := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, id, memberRole, "", false); err != nil {
		t.Fatal(err)
	}
	got, err := bob.InitializeRepository(bg, InitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Pending || got.Mode != InitModeJoin || got.CanDecrypt == nil || *got.CanDecrypt {
		t.Fatalf("init of a member without a role: %+v", got)
	}
}

func TestInitReportsStorageRefusingAReader(t *testing.T) {
	t.Parallel()
	_, bob := sharedWorkspace(t)
	listOK(t, bob)
	base := bob.Storage
	bob.Storage = storagetest.Wrap(base, storagetest.Hooks{
		OpenPayload: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) (io.ReadCloser, error) {
			return nil, apperr.New(apperr.CodeAccessDenied, "registry refused", nil)
		},
	})
	if got, err := bob.InitializeRepository(bg, InitOptions{}); !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("init with storage refusing the ciphertext: %+v, %v", got, err)
	}
}
