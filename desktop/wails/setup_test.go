package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/wininstall"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type fakeSystem struct {
	values []wininstall.Value
}

func (f *fakeSystem) EntryVersion() (string, bool) {
	for _, v := range f.values {
		if v.Name == "DisplayVersion" {
			return v.Text, true
		}
	}
	return "", f.values != nil
}

func (f *fakeSystem) WriteEntry(values []wininstall.Value) error {
	f.values = values
	return nil
}

func (f *fakeSystem) DeleteEntry() error {
	f.values = nil
	return nil
}

func (f *fakeSystem) CreateShortcut(shortcut, target, _ string) error {
	return os.WriteFile(shortcut, []byte(target), 0o600)
}

func (f *fakeSystem) ProtocolCommand() (string, bool) { return "", false }

func (f *fakeSystem) DeleteProtocol() error { return nil }

func testInstaller(t *testing.T) *installer {
	t.Helper()
	root := t.TempDir()
	self := filepath.Join(root, "Downloads", "enbu-setup.exe")
	if err := os.MkdirAll(filepath.Dir(self), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(self, []byte("the app"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "Programs", "enbu")
	return &installer{
		sys: &fakeSystem{},
		layout: wininstall.Layout{
			Dir:        dir,
			Executable: filepath.Join(dir, wininstall.ExecutableName),
			Shortcut:   filepath.Join(root, "enbu.lnk"),
		},
		self:    self,
		version: "v1.2.0",
	}
}

func TestInstallerInstalls(t *testing.T) {
	t.Parallel()
	i := testInstaller(t)
	status, err := i.Status()
	if err != nil || status.Action != string(wininstall.ActionInstall) || status.Installed || status.Directory != i.layout.Dir {
		t.Fatalf("Status() before installing = %+v, %v", status, err)
	}
	status, err = i.Install(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Installed || status.InstalledVersion != "1.2.0" || status.Action != string(wininstall.ActionReinstall) {
		t.Fatalf("Install() = %+v", status)
	}
	data, err := os.ReadFile(i.layout.Executable)
	if err != nil || string(data) != "the app" {
		t.Fatalf("installed app = %q, %v", data, err)
	}
}

func TestInstallerStopsWhenCancelled(t *testing.T) {
	t.Parallel()
	i := testInstaller(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := i.Install(ctx); err == nil {
		t.Fatal("Install() with a cancelled context succeeded")
	}
	if _, err := os.Stat(i.layout.Executable); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a cancelled install wrote the app: %v", err)
	}
}

func TestInstallerLaunchesInstalledApp(t *testing.T) {
	t.Parallel()
	i := testInstaller(t)
	var launched string
	quit := false
	i.launch = func(exe string) error {
		launched = exe
		return nil
	}
	i.quit = func() { quit = true }
	if err := i.Launch(); err != nil {
		t.Fatal(err)
	}
	if launched != i.layout.Executable || !quit {
		t.Fatalf("launched %q, quit %v", launched, quit)
	}
}

func TestInstallerKeepsRunningWhenLaunchFails(t *testing.T) {
	t.Parallel()
	i := testInstaller(t)
	boom := errors.New("no such file")
	i.launch = func(string) error { return boom }
	i.quit = func() { t.Error("quit after a failed launch") }
	if err := i.Launch(); !errors.Is(err, boom) {
		t.Fatalf("Launch() = %v", err)
	}
}

func TestIsSetup(t *testing.T) {
	t.Parallel()
	layout := wininstall.NewLayout(`C:\L`, `C:\P`)
	if !isSetup(setupMode, layout, `C:\Users\u\Downloads\enbu-setup.exe`) {
		t.Error("the downloaded setup program is not the setup program")
	}
	if isSetup(setupMode, layout, layout.Executable) {
		t.Error("the installed copy runs as the setup program")
	}
	if isSetup("", layout, `C:\Users\u\Downloads\enbu-desktop.exe`) {
		t.Error("the app from the archive runs as the setup program")
	}
}

func TestUninstallTexts(t *testing.T) {
	t.Parallel()
	if got := uninstallTexts("ja-jp"); got != uninstallTextsByLanguage["ja"] {
		t.Errorf("ja-jp gives %q", got.title)
	}
	for _, language := range []string{"", "en-us", "fr-fr"} {
		if got := uninstallTexts(language); got != uninstallTextsByLanguage["en"] {
			t.Errorf("%q gives %q", language, got.title)
		}
	}
	for language, text := range uninstallTextsByLanguage {
		if text.title == "" || text.confirm == "" || text.done == "" || text.failed == "" {
			t.Errorf("%s has an empty text", language)
		}
	}
}

func TestSetupWindow(t *testing.T) {
	t.Parallel()
	w := setupWindow()
	if w.URL != setupRoute || !w.DisableResize || w.Windows.BackdropType != application.Mica || w.BackgroundType != application.BackgroundTypeTranslucent {
		t.Fatalf("setupWindow() = %+v", w)
	}
	if appWindow().URL != "/" {
		t.Fatal("the app window does not open the app")
	}
}
