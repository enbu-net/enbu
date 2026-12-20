package main

import (
	"context"
	"errors"
	"os"

	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/wininstall"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// Mode is "setup" in the Windows setup program (enbu-setup_*.exe): the same
// app, built with -X main.Mode=setup, that offers to install itself. Once
// installed, the copy runs as the app.
var Mode string

const setupMode = "setup"

// setupRoute is the frontend screen of the setup program.
const setupRoute = "/setup"

// isSetup reports whether this binary runs as the setup program: built as
// one, and not the installed copy.
func isSetup(mode string, layout wininstall.Layout, self string) bool {
	return mode == setupMode && !layout.Holds(self)
}

// installer installs the running setup program for this user.
type installer struct {
	sys     wininstall.System
	layout  wininstall.Layout
	self    string
	version string
	// launch starts the installed app (selfupdate.Relaunch in the app).
	launch func(executable string) error
	quit   func()
}

var _ desktop.AppInstaller = (*installer)(nil)

func (i *installer) Status() (desktop.SetupStatus, error) {
	_, err := os.Stat(i.layout.Executable)
	installed := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return desktop.SetupStatus{}, err
	}
	version, _ := i.sys.EntryVersion()
	if !installed {
		version = ""
	}
	return desktop.SetupStatus{
		Action:           string(wininstall.Plan(installed, version, i.version)),
		Version:          i.version,
		InstalledVersion: version,
		Directory:        i.layout.Dir,
		Installed:        installed,
	}, nil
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
	if err := wininstall.Install(i.sys, i.layout, self, i.version); err != nil {
		return desktop.SetupStatus{}, err
	}
	return i.Status()
}

func (i *installer) Launch() error {
	if err := i.launch(i.layout.Executable); err != nil {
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
