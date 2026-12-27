package desktop

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/selfupdate"
)

// AppInstaller installs the running app for this user. The Windows app sets
// one when it runs as a release download outside its installation; every
// other build has none.
type AppInstaller interface {
	Status() (SetupStatus, error)
	// SetDirectory installs into an enbu folder inside dir, a folder the
	// person picked.
	SetDirectory(dir string) (SetupStatus, error)
	// Install copies the app into its folder. When it fails, the status it
	// returns still names the folder it tried.
	Install(ctx context.Context) (SetupStatus, error)
	// Launch starts the installed app and quits the setup program.
	Launch() error
}

// SetupStatus is what the setup screen shows before and after installing.
type SetupStatus struct {
	// Action is what installing does now: install, update, reinstall or
	// downgrade (see wininstall.Action).
	Action string `json:"action"`
	// Directory is where installing puts the app.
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

// ChangeSetupDirectory lets the person pick where the app is installed.
// Cancelling the folder dialog changes nothing.
func (s *Service) ChangeSetupDirectory() (SetupStatus, error) {
	if s.installer == nil {
		return SetupStatus{}, publicError(errNoInstaller())
	}
	if s.pickDir == nil {
		return SetupStatus{}, publicError(apperr.New(apperr.CodeInvalidArgument, "directory picker is not available", nil))
	}
	dir, err := s.pickDir(s.context())
	if err != nil {
		return SetupStatus{}, publicError(apperr.Normalize(err))
	}
	if dir == "" {
		return s.GetSetupStatus()
	}
	status, err := s.installer.SetDirectory(dir)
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
	return status, publicError(installError(status, err))
}

// installError says why installing failed where the person can act on it:
// another enbu holds the installation, or the chosen folder is not
// writable. Anything else, a refused registry entry or shortcut included,
// stays an internal error: another folder would not help there.
func installError(status SetupStatus, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, selfupdate.ErrInUse):
		return apperr.Wrap(apperr.CodeInstallBusy, "installing the app", err, nil)
	case errors.Is(err, selfupdate.ErrNotWritable):
		if status.Directory != "" {
			return apperr.Wrap(apperr.CodeInstallFolderDenied, "installing the app", err, apperr.Params{"path": status.Directory})
		}
	}
	return apperr.Normalize(err)
}

// LaunchInstalledApp starts the installed app and closes the setup program.
func (s *Service) LaunchInstalledApp() error {
	if s.installer == nil {
		return publicError(errNoInstaller())
	}
	return publicError(apperr.Normalize(s.installer.Launch()))
}
