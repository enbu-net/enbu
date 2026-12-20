package main

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/winbridge"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/assets"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/process"
	"github.com/enbu-net/enbu/pkg/selfupdate"
	"github.com/enbu-net/enbu/web"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

var Version string

// desktopID is the app's GTK application ID on Linux, and the name of its
// desktop entry and icon. Wayland matches a window to the desktop entry of the
// same name, which gives the window its icon. GLib also uses it as the program
// name, so WebKit keeps its own data under it, apart from enbu's data
// directory.
const desktopID = "net.enbu.desktop"

// appName names the app window, its log and cache folders.
const appName = "enbu"

// logKeyError is the attribute that carries a failure in log records.
const logKeyError = "error"

// singleInstance keeps one app running per user and data directory. On Linux
// Wails finds the running app over the D-Bus session bus and stops with a fatal
// error when there is none, so without a session bus a second window is the
// lesser harm.
func singleInstance(goos string, getenv func(string) string, dataDir, defaultDir string, onSecond func(application.SecondInstanceData)) *application.SingleInstanceOptions {
	if goos == "linux" && getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		slog.Warn("no D-Bus session bus; more than one enbu window may open")
		return nil
	}
	return &application.SingleInstanceOptions{
		UniqueID:               singleInstanceID(dataDir, defaultDir),
		OnSecondInstanceLaunch: onSecond,
	}
}

// singleInstanceID is desktopID for the default data directory, and one
// derived from the directory for any other: each data directory holds its own
// identity and local state, so an app started with another one is another
// device and runs beside the first. Paths are compared after resolving
// symlinks, so two spellings of one directory share one app. The suffix starts
// with a letter because D-Bus names allow no leading digit.
func singleInstanceID(dataDir, defaultDir string) string {
	dir := resolvedDir(dataDir)
	if dir == resolvedDir(defaultDir) {
		return desktopID
	}
	sum := sha512.Sum384([]byte(dir))
	return desktopID + ".d" + hex.EncodeToString(sum[:6])
}

// resolvedDir is dir with symlinks resolved. Before the directory exists, its
// nearest existing ancestor is resolved, so the ID does not change when the
// app creates it.
func resolvedDir(dir string) string {
	dir = filepath.Clean(dir)
	var missing []string
	for {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(append([]string{resolved}, missing...)...)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return filepath.Join(append([]string{dir}, missing...)...)
		}
		missing = append([]string{filepath.Base(dir)}, missing...)
		dir = parent
	}
}

func setupLogger() *os.File {
	// The log never goes to a shared temporary directory: without a private
	// cache directory the app logs to stderr only.
	dir, err := os.UserCacheDir()
	if err != nil {
		slog.Warn("no log file: the cache directory is unknown", logKeyError, err)
		return nil
	}
	dir = filepath.Join(dir, appName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		slog.Warn("no log file: the log directory cannot be created", logKeyError, err)
		return nil
	}
	name := filepath.Join(dir, fmt.Sprintf("enbu-%s-%d.log", clock.New().Now().Format("20060102-150405"), os.Getpid()))
	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		slog.Warn("no log file", logKeyError, err)
		return nil
	}
	h := slog.NewTextHandler(f, &slog.HandlerOptions{
		Level:     slog.LevelDebug,
		AddSource: true,
	})
	slog.SetDefault(slog.New(h))
	slog.Info("enbu desktop starting", "log", name)
	return f
}

// minLevel drops records below min, whatever the wrapped handler accepts.
type minLevel struct {
	slog.Handler
	min slog.Level
}

func (h minLevel) Enabled(ctx context.Context, level slog.Level) bool {
	return level >= h.min && h.Handler.Enabled(ctx, level)
}

func (h minLevel) WithAttrs(attrs []slog.Attr) slog.Handler {
	return minLevel{h.Handler.WithAttrs(attrs), h.min}
}

func (h minLevel) WithGroup(name string) slog.Handler {
	return minLevel{h.Handler.WithGroup(name), h.min}
}

// wailsLogger is the app's logger without debug records: at debug level Wails
// logs every binding call with its arguments and result, which include secret
// values.
func wailsLogger(logger *slog.Logger) *slog.Logger {
	return slog.New(minLevel{logger.Handler(), slog.LevelInfo})
}

// marshalError is the cause the frontend receives with a failed call: the
// AppError payload, never an internal cause.
func marshalError(err error) []byte {
	data, err := json.Marshal(desktop.ErrorPayload(err))
	if err != nil {
		return nil
	}
	return data
}

// window is the part of the main window that activation needs.
type window interface {
	Show() application.Window
	UnMinimise()
	Focus()
}

// activate brings the window to the front when a second launch or an enbu://
// link reaches the running app.
func activate(w window) {
	w.Show()
	w.UnMinimise()
	w.Focus()
}

func main() {
	// Before anything decrypts: keeps same-user processes out of enbu's memory.
	hardened := process.Harden()
	os.Exit(start(hardened))
}

// start runs the app with its log file open, closes the file, and returns the
// exit code. hardened is what process.Harden returned.
func start(hardened error) int {
	logFile := setupLogger()
	if hardened != nil {
		slog.Warn("other processes of this user may read the app's memory", logKeyError, hardened)
	}
	if logFile != nil {
		defer func() {
			_ = logFile.Close()
		}()
	}
	if uninstallRequested(os.Args[1:]) {
		return uninstall()
	}
	// After an update, the app that installed it may still hold the
	// single-instance lock for a moment.
	selfupdate.WaitForPrevious(clock.New(), 15*time.Second)
	setup := runsAsSetup(Version)
	// The setup program runs from the download folder; only the installed
	// app handles enbu:// links.
	if !setup {
		if err := registerProtocolHandler(); err != nil {
			slog.Warn("registering enbu protocol handler", "err", err)
		}
		refreshInstallation(Version)
	}
	if err := run(setup); err != nil {
		slog.Error("desktop app failed", "err", err)
		return 1
	}
	return 0
}

// run shows the app, or the setup screen when setup is set.
func run(setup bool) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	core := desktop.NewService(app.New(clock.New(), config.DataDir(os.Getenv), os.Getenv))
	core.AppVersion = Version

	var mainWindow *application.WebviewWindow
	wailsApp := application.New(appOptions(core, cancel, &mainWindow, setup))
	host := desktop.Host{
		PickDirectory: func(ctx context.Context) (string, error) {
			return pickDirectory(ctx, wailsApp, mainWindow)
		},
		OpenURL: wailsApp.Browser.OpenURL,
	}
	window := setupWindow()
	if setup {
		host.Installer = newInstaller(Version, wailsApp.Quit)
	} else {
		host.Updater = newUpdater(Version, wailsApp.Quit)
		window = appWindow()
	}
	desktop.Attach(ctx, core, host)

	mainWindow = wailsApp.Window.NewWithOptions(window)
	mainWindow.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if desktop.DotenvEditorOpen(core) {
			event.Cancel()
		}
	})
	wailsApp.Event.OnApplicationEvent(events.Common.ApplicationLaunchedWithUrl, func(*application.ApplicationEvent) {
		slog.Info("URL opened")
		activate(mainWindow)
	})

	return wailsApp.Run()
}

// appWindow is the app's main window.
func appWindow() application.WebviewWindowOptions {
	return application.WebviewWindowOptions{
		Title:  appName,
		Width:  1100,
		Height: 760,
		// The sidebar hides below 768px, so half-screen windows can shrink further.
		MinWidth:         640,
		MinHeight:        520,
		URL:              "/",
		BackgroundColour: application.NewRGB(0xfa, 0xfa, 0xfa),
	}
}

// appOptions configures the app around core. A second launch brings
// *mainWindow forward once it exists, or, when the setup program just
// replaced the app, restarts into the new copy; shutting down calls cancel.
// The setup program takes its own single-instance lock instead of the
// app's, so it never hands itself to a running app and two never install
// at once.
func appOptions(core *desktop.Service, cancel context.CancelFunc, mainWindow **application.WebviewWindow, setup bool) application.Options {
	options := application.Options{
		Name:        appName,
		Description: "End-to-end encrypted file sharing",
		Icon:        assets.Icon,
		Logger:      wailsLogger(slog.Default()),
		Services: []application.Service{
			application.NewService(core),
		},
		MarshalError: marshalError,
		Assets: application.AssetOptions{
			Handler: frontendHandler(application.AssetFileServerFS(web.FrontendFS())),
		},
		SingleInstance: singleInstance(runtime.GOOS, os.Getenv, config.DataDir(os.Getenv), config.DefaultDataDir(os.Getenv), func(data application.SecondInstanceData) {
			slog.Info("second instance launch", "args", data.Args, "cwd", data.WorkingDir)
			if replaceRequested(data.Args) {
				makeWay(application.Get().Quit)
				return
			}
			if *mainWindow != nil {
				activate(*mainWindow)
			}
		}),
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		Linux: application.LinuxOptions{
			ApplicationID: desktopID,
		},
		ShouldQuit: func() bool { return !desktop.DotenvEditorOpen(core) },
		OnShutdown: func() {
			cancel()
			if winbridge.InWSL() {
				_ = winbridge.Shared().Close()
			}
		},
	}
	if setup {
		// One setup program at a time, apart from the app's own lock.
		options.SingleInstance = &application.SingleInstanceOptions{
			UniqueID: desktopID + setupInstanceSuffix,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if *mainWindow != nil {
					activate(*mainWindow)
				}
			},
		}
	}
	return options
}
