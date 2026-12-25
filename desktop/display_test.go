package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

func TestDisplayPreferencesSurviveServiceRestart(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	s := NewService(a)
	if got, err := s.GetDisplayPreferences(); got.Found || err != nil {
		t.Fatalf("missing preferences = %+v, %v", got, err)
	}
	gui := &config.GUIConfig{SelectedRepo: "workspace", RepoHistory: []string{"workspace"}}
	if err := config.SaveGUI(a.DataDir, gui); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.DataDir, "gui.toml")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := config.DisplayPreferences{Theme: "dark", SidebarWidth: 320, FontSize: 18, ClipboardClearSeconds: 0}
	if err := s.SaveDisplayPreferences(want); err != nil {
		t.Fatal(err)
	}
	invalid := want
	invalid.FontSize = 999
	if err := s.SaveDisplayPreferences(invalid); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("invalid save = %v", err)
	}
	other := NewService(newTestApp(t))
	if got, err := other.GetDisplayPreferences(); got.Found || err != nil {
		t.Fatalf("another profile's preferences = %+v, %v", got, err)
	}
	fresh := NewService(a)
	if got, err := fresh.GetDisplayPreferences(); err != nil || !got.Found || got.Preferences != want {
		t.Fatalf("relaunched preferences = %+v, %v; want %+v", got, err, want)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("saving display preferences changed workspace config: %v", err)
	}
}

func TestDisplayPreferencesDistinguishCorruptFileFromMissing(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	s := NewService(a)
	path := filepath.Join(a.DataDir, "display.json")
	corrupt := []byte("{")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetDisplayPreferences(); err == nil || got.Found {
		t.Fatalf("corrupt preference file = %+v, %v", got, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(corrupt) {
		t.Fatalf("failed read changed preference file: %v", err)
	}
}
