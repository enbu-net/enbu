package desktop

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestStagedAdmissionAfterExpiry(t *testing.T) {
	t.Parallel()
	for _, published := range []bool{false, true} {
		name := "publication interrupted"
		if published {
			name = "publication acknowledged remotely"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := interruptAdmission(t, published)
			s.checkExpiredRetry(t, published)
		})
	}
}

type interruptedAdmission struct {
	admin, peer    *Service
	path, selected string
	location       app.ArtifactLocation
	request        app.ArtifactJoinRequest
	sent           int
}

func interruptAdmission(t *testing.T, published bool) *interruptedAdmission {
	t.Helper()
	dir, current := t.TempDir(), clock.NewFake()
	adminApp, newApp := newTestApp(t), newTestApp(t)
	adminApp.Runtime.Clock, newApp.Runtime.Clock = current, current
	store := storagetest.NewMemory()
	adminApp.Storage, newApp.Storage = store, store
	admin, device := NewService(adminApp), NewService(newApp)
	admin.repoPath, device.repoPath = dir, dir
	if err := admin.InitArtifact(dir, artifactSetupStorage); err != nil {
		t.Fatal(err)
	}
	repo, err := admin.GetRepoStatus()
	if err != nil {
		t.Fatal(err)
	}
	request, err := device.EnrollArtifact(dir, repo.Artifact)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := app.ReadArtifactLocation(filepath.Join(dir, app.ArtifactDescriptor))
	if err != nil {
		t.Fatal(err)
	}
	adminApp.Storage = storagetest.Wrap(store, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind != storage.ArtifactControl {
				return next.Publish(ctx, o)
			}
			if published {
				if err := next.Publish(ctx, o); err != nil {
					return err
				}
			}
			return storage.ErrNotFound
		},
	})
	if err := admin.AdmitArtifact(dir, repo.Artifact, request.Request, request.Device); !apperr.Is(err, apperr.CodeUnavailable) {
		t.Fatalf("initial admission did not leave a saved attempt: %v", err)
	}

	s := &interruptedAdmission{admin: admin, peer: device, path: dir, selected: repo.Artifact, location: loc, request: request}
	adminApp.Storage = storagetest.Wrap(store, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			s.sent++
			return next.Publish(ctx, o)
		},
	})
	current.Advance(24 * time.Hour)
	return s
}

func (s *interruptedAdmission) checkExpiredRetry(t *testing.T, published bool) {
	t.Helper()
	req := s.request
	if _, err := s.admin.InspectArtifactEnrollment(s.path, s.selected, req.Request); !apperr.Is(err, apperr.CodeEnrollmentExpired) {
		t.Fatalf("review no longer rejects expiry: %v", err)
	}
	if err := s.admin.AdmitArtifact(s.path, s.selected, req.Request, req.Device); !apperr.Is(err, apperr.CodeEnrollmentExpired) {
		t.Fatalf("approval no longer rejects expiry: %v", err)
	}
	state := "retryable"
	if published {
		state = "published"
	}
	status, err := s.admin.GetArtifacts(s.path, s.selected)
	if err != nil || status.Management == nil || status.Management.State != state {
		t.Fatalf("missing or incorrect management status: %+v, %v", status.Management, err)
	}
	id := status.Management.Control
	if err := s.admin.RetryArtifactControl(s.path, s.selected, s.location.Genesis); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("retried a different Control than the pending one: %v", err)
	}
	if err := s.admin.RetryArtifactControl(s.path, s.location.Genesis, id); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("retried after a selection mismatch: %v", err)
	}
	if s.sent != 0 {
		t.Fatalf("status and rejected attempts sent %d objects", s.sent)
	}
	if err := s.admin.RetryArtifactControl(s.path, s.selected, id); err != nil {
		t.Fatalf("resume exact saved update: %v", err)
	}
	if (s.sent == 0) != published {
		t.Fatalf("published=%t, retry sent %d objects", published, s.sent)
	}
	status, err = s.admin.GetArtifacts(s.path, s.selected)
	if err != nil || status.Management != nil {
		t.Fatalf("completed retry still appears pending: %+v, %v", status.Management, err)
	}
	if _, err := s.peer.GetArtifacts(s.path, s.selected); err != nil {
		t.Fatal(err)
	}
}

func TestStagedAdmissionDoesNotRetryAcrossNewSoleHead(t *testing.T) {
	t.Parallel()
	s := interruptAdmission(t, false)
	before, err := s.admin.GetArtifacts(s.path, s.selected)
	if err != nil || before.Management == nil || before.Management.State != "retryable" {
		t.Fatalf("missing staged admission to review: %v", err)
	}
	s.advanceFromAnotherInstallation(t)
	heads, err := s.admin.app.ArtifactBranches(t.Context(), s.location)
	if err != nil || len(heads) != 1 || heads[0].Head == s.location.Genesis || heads[0].Head == before.Management.Control {
		t.Fatalf("expected a new sole head distinct from the saved draft: %v", err)
	}
	after, err := s.admin.GetArtifacts(s.path, s.selected)
	if err != nil || after.Management == nil || after.Management.Control != before.Management.Control || after.Management.State != "stale" {
		t.Fatalf("expected the saved draft to remain visible: %v", err)
	}
	if err := s.admin.RetryArtifactControl(s.path, s.selected, after.Management.Control); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("superseded draft with only one current head was misclassified: %v", err)
	}
	if s.sent != 0 {
		t.Fatalf("looking at or retrying the superseded draft sent %d objects", s.sent)
	}
}

func (s *interruptedAdmission) advanceFromAnotherInstallation(t *testing.T) {
	t.Helper()
	// A separate local installation of the same authorized administrator
	// has no pending local operation, but uses the same verified workspace.
	otherApp, joinerApp := newTestApp(t), newTestApp(t)
	otherApp.Identities = s.admin.app.Identities
	otherApp.Runtime.Clock = s.admin.app.Runtime.Clock
	joinerApp.Runtime.Clock = otherApp.Runtime.Clock
	otherApp.Storage, joinerApp.Storage = s.admin.app.Storage, s.admin.app.Storage
	other, joiner := NewService(otherApp), NewService(joinerApp)
	other.repoPath, joiner.repoPath = s.path, s.path
	request, err := joiner.EnrollArtifact(s.path, s.selected)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.AdmitArtifact(s.path, s.selected, request.Request, request.Device); err != nil {
		t.Fatal(err)
	}
	s.sent = 0
}
