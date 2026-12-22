//go:build windows

package main

import (
	"log/slog"
	"os"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/selfupdate"
	"github.com/enbu-net/enbu/pkg/wininstall"
	"golang.org/x/sys/windows"
)

// installation is the app's installation: where the uninstall entry says,
// or the default folder.
func installation() (wininstall.Layout, error) {
	layout, err := wininstall.Locate()
	if err != nil {
		return wininstall.Layout{}, err
	}
	return wininstall.Registered(wininstall.Windows{}, layout), nil
}

// setupLayout is where the setup program installs the app; ok is false
// when this binary is a development build or the installed copy.
func setupLayout(version string) (layout wininstall.Layout, self string, ok bool) {
	if !productionBuild || !selfupdate.IsRelease(version) {
		return wininstall.Layout{}, "", false
	}
	layout, err := installation()
	if err != nil {
		slog.Warn("no installer: the installation folder is unknown", logKeyError, err)
		return wininstall.Layout{}, "", false
	}
	self, err = os.Executable()
	if err != nil || !isSetup(version, layout, self) {
		return wininstall.Layout{}, "", false
	}
	return layout, self, true
}

// runsAsSetup reports whether this binary runs as the setup program.
func runsAsSetup(version string) bool {
	_, _, ok := setupLayout(version)
	return ok
}

// newInstaller is the installer when this binary runs as the setup
// program, and nil otherwise.
func newInstaller(version string, quit func()) desktop.AppInstaller {
	layout, self, ok := setupLayout(version)
	if !ok {
		return nil
	}
	return &installer{
		sys:     wininstall.Windows{},
		layout:  layout,
		self:    self,
		version: version,
		tempDir: os.TempDir(),
		launch:  launchInstalled,
		quit:    quit,
	}
}

// refreshInstallation keeps the entry under Settings > Apps at the version
// that runs, after the installed app updated itself.
func refreshInstallation(version string) {
	layout, err := installation()
	if err != nil {
		return
	}
	self, err := os.Executable()
	if err != nil || !layout.Holds(self) {
		return
	}
	if err := wininstall.Refresh(wininstall.Windows{}, layout, version); err != nil {
		slog.Warn("updating the uninstall entry", logKeyError, err)
	}
}

// launchInstalled starts the installed app after the setup program exits,
// asking a copy that still runs to make way for it.
func launchInstalled(executable string) error {
	return selfupdate.Relaunch(executable, wininstall.ReplaceFlag)
}

// replaceRequested reports whether a second launch came from the setup
// program, which just replaced the app on disk.
func replaceRequested(args []string) bool {
	return slices.Contains(args, wininstall.ReplaceFlag)
}

// makeWay restarts the running app as the one now installed, as an update
// does; quit asks before discarding an open edit.
func makeWay(quit func()) {
	layout, err := installation()
	if err != nil {
		slog.Warn("no installation to restart into", logKeyError, err)
		return
	}
	if err := selfupdate.Relaunch(layout.Executable); err != nil {
		slog.Warn("restarting into the installed app", logKeyError, err)
		return
	}
	quit()
}

// uninstallRequested reports whether Settings > Apps started the app to
// uninstall it.
func uninstallRequested(args []string) bool {
	return slices.Contains(args, wininstall.UninstallFlag)
}

// uninstall asks before removing the installed app. It returns the process
// exit code.
func uninstall() int {
	text := uninstallTexts(preferredLanguage())
	if !confirm(text.title, text.confirm) {
		return 1
	}
	layout, err := installation()
	if err == nil {
		var self string
		if self, err = os.Executable(); err == nil {
			err = wininstall.Uninstall(wininstall.Windows{}, layout, self, os.TempDir())
		}
	}
	if err != nil {
		slog.Error("uninstall failed", logKeyError, err)
		show(text.title, text.failed, windows.MB_ICONWARNING)
		return 1
	}
	show(text.title, text.done, windows.MB_ICONINFORMATION)
	return 0
}

// idYes is MessageBox's answer for the Yes button (winuser.h IDYES).
const idYes = 6

func confirm(title, text string) bool {
	return messageBox(title, text, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2) == idYes
}

func show(title, text string, icon uint32) {
	messageBox(title, text, windows.MB_OK|icon)
}

func messageBox(title, text string, style uint32) int32 {
	t, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0
	}
	c, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0
	}
	answer, _ := windows.MessageBox(0, t, c, style|windows.MB_SETFOREGROUND)
	return answer
}

// preferredLanguage is the first display language the user chose, such as
// "ja-JP".
func preferredLanguage() string {
	languages, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(languages) == 0 {
		return ""
	}
	return strings.ToLower(languages[0])
}
