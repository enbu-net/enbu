package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

const artifactSetupStorage = "s3://artifact-setup"

func TestArtifactSetupRefusesExistingConfiguration(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"enbu.toml", app.ArtifactDescriptor} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, file)
			if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			a := newTestApp(t)
			store := storagetest.NewMemory()
			a.Storage = store
			s := NewService(a)
			s.repoPath = dir
			if err := s.InitArtifact(dir, artifactSetupStorage); !apperr.Is(err, apperr.CodeConflict) {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "existing" {
				t.Fatal(string(data), err)
			}
			if ids, err := store.Discover(t.Context(), storage.ArtifactControl); err != nil || len(ids) != 0 {
				t.Fatal(ids, err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestArtifactSetupReleasesFailedReservation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := NewService(newTestApp(t))
	s.repoPath = dir
	if err := s.InitArtifact(t.TempDir(), artifactSetupStorage); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	if err := s.InitArtifact(dir, "invalid"); err == nil {
		t.Fatal("accepted invalid storage")
	}
	if _, err := os.Stat(filepath.Join(dir, app.ArtifactDescriptor)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestArtifactSetupApprovesOnlyConfirmedDevice(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := newTestApp(t), newTestApp(t)
	a.Storage = storagetest.NewMemory()
	b.Storage = a.Storage
	admin, member := NewService(a), NewService(b)
	admin.repoPath, member.repoPath = dir, dir
	if err := admin.InitArtifact(dir, artifactSetupStorage); err != nil {
		t.Fatal(err)
	}
	l, err := app.ReadArtifactLocation(filepath.Join(dir, app.ArtifactDescriptor))
	if err != nil || l.Storage != artifactSetupStorage {
		t.Fatal(l, err)
	}
	sel := l.Selection()
	if _, err := member.GetArtifacts(dir, sel); !apperr.Is(err, apperr.CodeEnrollmentRequired) {
		t.Fatalf("fresh device should need approval: %v", err)
	}
	if _, err := member.EnrollArtifact(dir, "stale"); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	request, err := member.EnrollArtifact(dir, sel)
	if err != nil {
		t.Fatal(err)
	}
	var wire app.ArtifactEnrollment
	if err := json.Unmarshal([]byte(request.Request), &wire); err != nil || wire.Device != request.Device || len(wire.Request) == 0 {
		t.Fatal(err)
	}
	if err := admin.AdmitArtifact(dir, "stale", request.Request, request.Device); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatal(err)
	}
	for _, bad := range []string{"", strings.Repeat("x", 1<<17), request.Request + "{}"} {
		if err := admin.AdmitArtifact(dir, sel, bad, request.Device); !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Fatal(err)
		}
	}
	wrong := strings.Repeat("0", len(request.Device))
	if err := admin.AdmitArtifact(dir, sel, request.Request, wrong); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatal(err)
	}
	if err := admin.AdmitArtifact(dir, sel, strings.Replace(request.Request, request.Device, wrong, 1), wrong); err == nil {
		t.Fatal("trusted a changed request label")
	}
	if _, err := member.GetArtifacts(dir, sel); !apperr.Is(err, apperr.CodeEnrollmentRequired) {
		t.Fatalf("device should still need approval: %v", err)
	}
	if err := admin.AdmitArtifact(dir, sel, request.Request, request.Device); err != nil {
		t.Fatal(err)
	}
	if _, err := member.GetArtifacts(dir, sel); err != nil {
		t.Fatal(err)
	}
}
