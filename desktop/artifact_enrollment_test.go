package desktop

import (
	"bytes"
	"encoding/json"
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

// A request whose signed issue time is ahead of the approving clock, or whose
// bytes were damaged in transit, is a problem with the pasted request. Neither
// should reach the reviewer as an unexpected internal error.
func TestEnrollmentReviewExplainsRejectedRequests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	adminClock, deviceClock := clock.NewFake(), clock.NewFake()
	deviceClock.Advance(10 * time.Minute)
	adminApp, newApp := newTestApp(t), newTestApp(t)
	adminApp.Runtime.Clock, newApp.Runtime.Clock = adminClock, deviceClock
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
	if _, err := admin.InspectArtifactEnrollment(dir, repo.Artifact, request.Request); !apperr.Is(err, apperr.CodeEnrollmentNotYetValid) {
		t.Fatalf("inspect a request from a clock ahead: %v", err)
	}
	if err := admin.AdmitArtifact(dir, repo.Artifact, request.Request, request.Device); !apperr.Is(err, apperr.CodeEnrollmentNotYetValid) {
		t.Fatalf("approve a request from a clock ahead: %v", err)
	}
	var document struct {
		Device  string `json:"device"`
		Request []byte `json:"request"`
	}
	if err := json.Unmarshal([]byte(request.Request), &document); err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func([]byte) []byte{
		"truncated": func(b []byte) []byte { return b[:len(b)/2] },
		"signature": func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
		"body":      func(b []byte) []byte { b[len(b)/2] ^= 1; return b },
	} {
		damaged := document
		damaged.Request = damage(bytes.Clone(document.Request))
		raw, err := json.Marshal(damaged)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := admin.InspectArtifactEnrollment(dir, repo.Artifact, string(raw)); !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Fatalf("inspect a %s request: %v", name, err)
		}
		if err := admin.AdmitArtifact(dir, repo.Artifact, string(raw), document.Device); !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Fatalf("approve a %s request: %v", name, err)
		}
	}
}
