package desktop

import (
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestEnrollmentReviewAndAdmissionUseSignedDeadline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	current := clock.NewFake()
	adminApp, newApp := newTestApp(t), newTestApp(t)
	adminApp.Runtime.Clock, newApp.Runtime.Clock = current, current
	adminApp.Storage = storagetest.NewMemory()
	newApp.Storage = adminApp.Storage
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
	review, err := admin.InspectArtifactEnrollment(dir, repo.Artifact, request.Request)
	if err != nil || review != request.Review || review.ExpiresAt == "" {
		t.Fatalf("review %+v, error %v", review, err)
	}
	current.Advance(24 * time.Hour)
	if _, err := admin.InspectArtifactEnrollment(dir, repo.Artifact, request.Request); !apperr.Is(err, apperr.CodeEnrollmentExpired) {
		t.Fatalf("inspect at deadline: %v", err)
	}
	if err := admin.AdmitArtifact(dir, repo.Artifact, request.Request, request.Device); !apperr.Is(err, apperr.CodeEnrollmentExpired) {
		t.Fatalf("approve at deadline: %v", err)
	}
	fresh, err := device.EnrollArtifact(dir, repo.Artifact)
	if err != nil || fresh.Device != request.Device || fresh.Review.ExpiresAt == review.ExpiresAt {
		t.Fatalf("regeneration did not reuse identity and renew deadline: %v", err)
	}
	if err := admin.AdmitArtifact(dir, repo.Artifact, fresh.Request, fresh.Device); err != nil {
		t.Fatal(err)
	}
	if _, err := device.GetArtifacts(dir, repo.Artifact); err != nil {
		t.Fatal(err)
	}
}
