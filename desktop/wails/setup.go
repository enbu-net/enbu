package main

import (
	"context"
	"errors"
	"net/http"
	"os"

	"sync"

	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/selfupdate"
	"github.com/enbu-net/enbu/pkg/wininstall"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// setupRoute is the frontend screen of the setup program.
const setupRoute = "/setup"

// setupInstanceSuffix names the setup program's single-instance lock.
const setupInstanceSuffix = ".setup"

// frontendHandler serves the embedded frontend. The setup route exists only
// in the frontend's router, so it gets index.html, which routes it; the
// file server alone answers 404.
func frontendHandler(files http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == setupRoute {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	})
}

// isSetup reports whether this binary runs as the setup program: a release
// download that is not the installed copy. On Windows the release asset is
// the app itself, and it offers to install itself until it runs from its
// installation; a development build always runs as the app.
func isSetup(version string, installed wininstall.Layout, self string) bool {
	return selfupdate.IsRelease(version) && !installed.Holds(self)
}

// installer installs the running setup program for this user.
type installer struct {
	sys     wininstall.System
	self    string
	version string
	tempDir string
	// launch starts the installed app (selfupdate.Relaunch in the app).
	launch func(executable string) error
	quit   func()

	mu sync.Mutex
	// layout is where Install puts the app: the current installation, the
	// default, or the folder the person picked.
	layout wininstall.Layout
}

var _ desktop.AppInstaller = (*installer)(nil)

func (i *installer) Status() (desktop.SetupStatus, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.status()
}

func (i *installer) status() (desktop.SetupStatus, error) {
	version, installed := i.sys.EntryVersion()
	if installed {
		_, err := os.Stat(wininstall.Registered(i.sys, i.layout).Executable)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return desktop.SetupStatus{}, err
		}
		installed = err == nil
	}
	if !installed {
		version = ""
	}
	return desktop.SetupStatus{
		Action:    string(wininstall.Plan(installed, version, i.version)),
		Directory: i.layout.Dir,
		Installed: installed,
	}, nil
}

func (i *installer) SetDirectory(dir string) (desktop.SetupStatus, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.layout = i.layout.Moved(wininstall.ChosenDir(dir))
	return i.status()
}

// Install copies the running program, which is the app itself, into place.
func (i *installer) Install(ctx context.Context) (desktop.SetupStatus, error) {
	if err := ctx.Err(); err != nil {
		return desktop.SetupStatus{}, err
	}
	self, err := os.Open(i.self)
	if err != nil {
		return desktop.SetupStatus{}, err
	}
	defer func() { _ = self.Close() }()
	i.mu.Lock()
	defer i.mu.Unlock()
	if err := wininstall.Install(i.sys, i.layout, self, i.version, i.tempDir); err != nil {
		return desktop.SetupStatus{Directory: i.layout.Dir}, err
	}
	return i.status()
}

func (i *installer) Launch() error {
	i.mu.Lock()
	executable := i.layout.Executable
	i.mu.Unlock()
	if err := i.launch(executable); err != nil {
		return err
	}
	i.quit()
	return nil
}

// setupWindow is the setup program's window: small, fixed, and on Windows
// 11 drawn over the Mica backdrop (the page leaves its background clear).
func setupWindow() application.WebviewWindowOptions {
	return application.WebviewWindowOptions{
		Title:               appName,
		Width:               520,
		Height:              600,
		DisableResize:       true,
		MaximiseButtonState: application.ButtonHidden,
		URL:                 setupRoute,
		BackgroundType:      application.BackgroundTypeTranslucent,
		Windows: application.WindowsWindow{
			BackdropType: application.Mica,
		},
	}
}
