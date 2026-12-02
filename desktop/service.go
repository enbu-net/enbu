package desktop

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/clock"
	gitprovider "github.com/enbu-net/enbu/pkg/provider/git"
)

// The shell supplies native dialogs, the OS browser and events to the
// frontend, so this package stays independent of the GUI toolkit.
type (
	DirectoryPicker func(context.Context) (string, error)
	BrowserOpener   func(string) error
	EventEmitter    func(name string, data any)
)

// EventProgress is the event that carries an operation's progress
// (app.ProgressStep) to the frontend.
const EventProgress = "enbu:progress"

// Service is everything the frontend can call: the desktop app binds its
// exported methods, and desktop/rpc serves the same methods to editor
// extensions. Every exported method is a frontend operation, and one that
// fails returns an *Error.
type Service struct {
	// log, when set, takes the service's own log lines instead of the
	// default logger, so a test reads them without changing a global.
	log        *slog.Logger
	clock      clock.Clock
	app        *app.App
	ctx        context.Context
	pickDir    DirectoryPicker
	openURL    BrowserOpener
	git        gitprovider.Client
	repoMu     sync.Mutex
	authMu     sync.Mutex
	repoPath   string
	sessions   map[string]*oauthSession
	authLogin  func(context.Context, auth.DevicePrompter) (*auth.StoredToken, error)
	accounts   accountStore
	emit       EventEmitter
	updater    AppUpdater
	updateMu   sync.Mutex
	AppVersion string
}

type oauthSession struct {
	cancel    context.CancelFunc
	expiresAt time.Time
	status    OAuthStatus
}

func NewService(a *app.App) *Service {
	s := &Service{
		clock:    clock.New(),
		app:      a,
		openURL:  auth.OpenBrowser,
		git:      a.Git,
		sessions: make(map[string]*oauthSession),
		accounts: savedAccounts{a},
	}
	if a.Runtime != nil && a.Runtime.Clock != nil {
		s.clock = a.Runtime.Clock
	}
	s.authLogin = func(ctx context.Context, prompt auth.DevicePrompter) (*auth.StoredToken, error) {
		return (auth.Client{Clock: s.clock, Accounts: auth.Accounts{DataDir: s.app.DataDir}}).Login(ctx, prompt)
	}
	if s.git == nil {
		s.git = gitprovider.NewClient()
	}
	a.Events = events{s}
	s.loadSelectedRepo()
	return s
}

// Host is what the shell running a Service supplies: a native folder dialog,
// the OS browser, and delivery of events to the frontend. A nil field is a
// feature the shell lacks.
type Host struct {
	PickDirectory DirectoryPicker
	OpenURL       BrowserOpener
	Emit          EventEmitter
	// Updater updates the desktop app; nil in an editor extension, which the
	// editor updates.
	Updater AppUpdater
}

// Attach gives s the context of the shell running it and what the shell
// supplies. Operations started from the frontend are cancelled with ctx.
func Attach(ctx context.Context, s *Service, host Host) {
	s.ctx = ctx
	s.pickDir = host.PickDirectory
	s.openURL = host.OpenURL
	s.emit = host.Emit
	s.updater = host.Updater
}

// events delivers the app's progress to the frontend.
type events struct{ s *Service }

func (e events) OnStepProgress(step app.ProgressStep) {
	if emit := e.s.emit; emit != nil {
		emit(EventProgress, step)
	}
}

func (s *Service) GetAppVersion() string {
	if s.AppVersion != "" {
		return s.AppVersion
	}
	return "(unset)"
}

func (s *Service) withRepo(fn func(*app.App) error) error {
	_, err := withRepoResult(s, func(a *app.App) (struct{}, error) {
		return struct{}{}, fn(a)
	})
	return err
}

// withRepoResult runs fn with an App for the selected repository. Each call
// gets its own App, so a long operation holds nothing up and a selection made
// meanwhile does not move it to another repository.
func withRepoResult[T any](s *Service, fn func(*app.App) (T, error)) (T, error) {
	path := s.selectedRepository()
	var zero T
	if path == "" {
		return zero, publicError(errors.New("select a workspace folder first"))
	}
	v, err := withRepoPathResult(s, path, fn)
	return v, publicError(err)
}

func withRepoPathResult[T any](s *Service, path string, fn func(*app.App) (T, error)) (T, error) {
	// A queued call can outlive the RPC connection.
	if err := s.context().Err(); err != nil {
		var zero T
		return zero, err
	}
	return fn(s.app.ForRepository(path))
}

// onShownRepo wraps, for withRepo, a change the frontend made on the screen of
// repoPath: it fails with CodeConflict when another repository is selected now.
func (s *Service) onShownRepo(repoPath string, fn func(*app.App) error) func(*app.App) error {
	return func(a *app.App) error {
		if !s.matchesSelectedRepository(repoPath) || a.RepositoryDir != repoPath {
			return errRepositoryChanged()
		}
		return fn(a)
	}
}

func (s *Service) selectedRepository() string {
	s.repoMu.Lock()
	defer s.repoMu.Unlock()
	return s.repoPath
}

// requireShown refuses a target without the workspace and environment the
// frontend showed: the app would write to whatever environment has the name.
func requireShown(target app.EnvironmentTarget) error {
	if target.WorkspaceID == "" || target.Environment == "" {
		return apperr.New(apperr.CodeInvalidArgument, "the workspace and environment on screen are required", nil)
	}
	return nil
}

func errRepositoryChanged() error {
	return apperr.New(apperr.CodeConflict, "the selected repository changed; look at it again", nil)
}

// matchesSelectedRepository reports whether path is the selected repository.
func (s *Service) matchesSelectedRepository(path string) bool {
	return path != "" && s.selectedRepository() == path
}

func (s *Service) context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

// logger is where the service logs: s.log, or the default logger.
func (s *Service) logger() *slog.Logger {
	if s.log != nil {
		return s.log
	}
	return slog.Default()
}
