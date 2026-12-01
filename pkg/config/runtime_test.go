package config

import "testing"

func TestExplicitDeviceStateDirectoriesAreIndependent(t *testing.T) {
	t.Parallel()
	a, b := t.TempDir(), t.TempDir()
	const ws = "00000000-0000-4000-8000-000000000001"
	if err := SaveLocalStateTo(a, ws, &LocalConfig{Current: "production", Previous: "staging"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveLocalStateTo(b, ws, &LocalConfig{Current: "development"}); err != nil {
		t.Fatal(err)
	}
	first, err := LoadLocalStateFrom(a, ws)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadLocalStateFrom(b, ws)
	if err != nil {
		t.Fatal(err)
	}
	if first.Current != "production" || first.Previous != "staging" || second.Current != "development" || second.Previous != "" {
		t.Fatalf("state leaked: %+v %+v", first, second)
	}
}
func TestProjectUsesSuppliedIdentifiers(t *testing.T) {
	t.Parallel()
	cfg := NewProjectWithIDs(func() string { return "workspace" })
	if cfg.WorkspaceID != "workspace" {
		t.Fatalf("unexpected identifiers: %+v", cfg)
	}
}
