package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestScopedApprovalRejectsInvalidSelectionBeforeChangingWorkspace(t *testing.T) {
	t.Parallel()
	s := storagetest.NewMemory()
	owner := &app.App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: s}
	if _, _, err := run(t, owner, "", "init", "s3://scoped-enrollment"); err != nil {
		t.Fatal(err)
	}
	loc, err := owner.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	current := clock.NewFake()
	owner.Runtime.Clock = current
	peer := &app.App{DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: s, Runtime: app.Runtime{Clock: current}}
	req, err := peer.ArtifactRequestDocument(t.Context(), loc)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "request.json")
	if err := os.WriteFile(path, []byte(req.Request), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, options := range [][]string{
		{"--role", "viewer"},
		{"--scope", loc.Scope},
		{"--role=", "--scope="},
		{"--role", "member", "--scope", loc.Scope},
		{"--role", "viewer", "--scope", strings.Repeat("a", len(loc.Scope))},
	} {
		args := append([]string{"member", "approve", path, req.Device}, options...)
		if _, _, err := run(t, owner, "", args...); err == nil {
			t.Fatalf("invalid scoped choice accepted: %q", options)
		}
	}
	current.Advance(24 * time.Hour)
	args := []string{"member", "approve", path, req.Device, "--scope", loc.Scope, "--role", "viewer"}
	if _, _, err := run(t, owner, "", args...); !apperr.Is(err, apperr.CodeEnrollmentExpired) {
		t.Fatalf("scoped approval must use the signed deadline: %v", err)
	}
	roots, err := s.Discover(t.Context(), storage.ArtifactControl)
	if err != nil || len(roots) != 1 || roots[0].Encoded() != loc.Genesis {
		t.Fatalf("failed to preserve genesis on invalid approval: %v, %v", roots, err)
	}
	fresh, err := peer.ArtifactRequestDocument(t.Context(), loc)
	if err != nil || fresh.Device != req.Device {
		t.Fatalf("refreshing the request: %v", err)
	}
	if err := os.WriteFile(path, []byte(fresh.Request), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := run(t, owner, "", args...); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.ArtifactQuery(t.Context(), loc); err != nil {
		t.Fatal(err)
	}
}
