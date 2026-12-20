package desktop

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

type fakeInstaller struct {
	status   SetupStatus
	err      error
	installs int
	launched bool
	picked   string
	started  chan struct{}
	block    chan struct{}
}

func (f *fakeInstaller) Status() (SetupStatus, error) { return f.status, f.err }

func (f *fakeInstaller) SetDirectory(dir string) (SetupStatus, error) {
	f.picked = dir
	f.status.Directory = dir + `\enbu`
	return f.status, f.err
}

func (f *fakeInstaller) Install(context.Context) (SetupStatus, error) {
	f.installs++
	if f.block != nil {
		f.started <- struct{}{}
		<-f.block
	}
	return f.status, f.err
}

func (f *fakeInstaller) Launch() error {
	f.launched = true
	return f.err
}

func TestSetupWithoutInstaller(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	if _, err := s.GetSetupStatus(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Errorf("GetSetupStatus() = %v, want invalid_argument", err)
	}
	if _, err := s.InstallApp(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Errorf("InstallApp() = %v, want invalid_argument", err)
	}
	if _, err := s.ChangeSetupDirectory(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Errorf("ChangeSetupDirectory() = %v, want invalid_argument", err)
	}
	if err := s.LaunchInstalledApp(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Errorf("LaunchInstalledApp() = %v, want invalid_argument", err)
	}
}

func TestSetupInstallsAndLaunches(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	installer := &fakeInstaller{status: SetupStatus{Action: "install", Directory: `C:\enbu`}}
	Attach(t.Context(), s, Host{Installer: installer})
	status, err := s.GetSetupStatus()
	if err != nil || status.Action != "install" {
		t.Fatalf("GetSetupStatus() = %+v, %v", status, err)
	}
	installer.status = SetupStatus{Action: "reinstall", Installed: true}
	status, err = s.InstallApp()
	if err != nil || !status.Installed || installer.installs != 1 {
		t.Fatalf("InstallApp() = %+v, %v after %d installs", status, err, installer.installs)
	}
	if err := s.LaunchInstalledApp(); err != nil || !installer.launched {
		t.Fatalf("LaunchInstalledApp() = %v, launched %v", err, installer.launched)
	}
}

func TestSetupChangesDirectory(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	installer := &fakeInstaller{status: SetupStatus{Action: "install", Directory: `C:\enbu`}}
	picked := ""
	Attach(t.Context(), s, Host{
		Installer:     installer,
		PickDirectory: func(context.Context) (string, error) { return picked, nil },
	})
	status, err := s.ChangeSetupDirectory()
	if err != nil || status.Directory != `C:\enbu` || installer.picked != "" {
		t.Fatalf("cancelled ChangeSetupDirectory() = %+v, %v; picked %q", status, err, installer.picked)
	}
	picked = `D:\Apps`
	status, err = s.ChangeSetupDirectory()
	if err != nil || status.Directory != `D:\Apps\enbu` || installer.picked != picked {
		t.Fatalf("ChangeSetupDirectory() = %+v, %v; picked %q", status, err, installer.picked)
	}
}

func TestSetupFailureIsInternal(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	Attach(t.Context(), s, Host{Installer: &fakeInstaller{err: errors.New(`C:\secret path is locked`)}})
	_, err := s.InstallApp()
	if !apperr.Is(err, apperr.CodeInternal) {
		t.Fatalf("InstallApp() = %v, want internal", err)
	}
}

func TestSetupRunsOneInstallAtATime(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	installer := &fakeInstaller{started: make(chan struct{}), block: make(chan struct{})}
	Attach(t.Context(), s, Host{Installer: installer})
	done := make(chan error)
	go func() {
		_, err := s.InstallApp()
		done <- err
	}()
	<-installer.started
	if _, err := s.InstallApp(); !apperr.Is(err, apperr.CodeConflict) {
		t.Errorf("a second InstallApp() = %v, want conflict", err)
	}
	close(installer.block)
	if err := <-done; err != nil {
		t.Fatalf("first InstallApp() = %v", err)
	}
}
