package desktop

import (
	"context"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// AppInstaller installs the running app for this user. The Windows setup
// program (the desktop app built as enbu-setup) sets one; every other build
// has none.
type AppInstaller interface {
	Status() (SetupStatus, error)
	Install(ctx context.Context) (SetupStatus, error)
	// Launch starts the installed app and quits the setup program.
	Launch() error
}

// SetupStatus is what the setup screen shows before and after installing.
type SetupStatus struct {
	// Action is what installing does now: install, update, reinstall or
	// downgrade (see wininstall.Action).
	Action string `json:"action"`
	// Version is the release the setup program carries.
	Version string `json:"version"`
	// InstalledVersion is the installed release, "" when none or unknown.
	InstalledVersion string `json:"installedVersion"`
	// Directory is where the app is installed.
	Directory string `json:"directory"`
	// Installed reports whether the app is installed.
	Installed bool `json:"installed"`
}

func errNoInstaller() error {
	return apperr.New(apperr.CodeInvalidArgument, "this build does not install itself", nil)
}

// GetSetupStatus says whether this is the setup program and, if so, what
// installing would do. Outside the setup program it fails with
// invalid_argument, so the frontend shows the app instead.
func (s *Service) GetSetupStatus() (SetupStatus, error) {
	if s.installer == nil {
		return SetupStatus{}, publicError(errNoInstaller())
	}
	status, err := s.installer.Status()
	return status, publicError(apperr.Normalize(err))
}

// InstallApp installs the app for this user. One installation runs at a
// time.
func (s *Service) InstallApp() (SetupStatus, error) {
	if s.installer == nil {
		return SetupStatus{}, publicError(errNoInstaller())
	}
	if !s.updateMu.TryLock() {
		return SetupStatus{}, publicError(apperr.New(apperr.CodeConflict, "an installation is already running", nil))
	}
	defer s.updateMu.Unlock()
	status, err := s.installer.Install(s.context())
	return status, publicError(apperr.Normalize(err))
}

// LaunchInstalledApp starts the installed app and closes the setup program.
func (s *Service) LaunchInstalledApp() error {
	if s.installer == nil {
		return publicError(errNoInstaller())
	}
	return publicError(apperr.Normalize(s.installer.Launch()))
}
