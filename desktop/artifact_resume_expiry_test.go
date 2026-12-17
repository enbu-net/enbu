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
	status, err := s.admin.GetArtifacts(s.path, s.selected)
	if err != nil || status.Management == nil || status.Management.Published != published {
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
