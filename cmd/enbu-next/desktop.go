//go:build nextgui

package main

import (
	"context"
	"embed"
	"github.com/wailsapp/wails/v3/pkg/events"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"

	"github.com/enbu-net/enbu/assets"
	"github.com/enbu-net/enbu/pkg/process"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed ui
var frontend embed.FS

func assetsHandler(root fs.FS) http.Handler {
	files := application.AssetFileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/brand.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(assets.Icon)
			return
		}
		files.ServeHTTP(w, r)
	})
}

func main() {
	if err := desktop(); err != nil {
		log.New(os.Stderr, "", 0).Fatal("enbu を起動できませんでした。")
	}
}

func desktop() error {
	if err := process.Harden(); err != nil {
		log.Print("メモリの読み取り保護を有効にできませんでした。")
	}
	root, err := fs.Sub(frontend, "ui")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	host := &Desktop{session: &session{ctx: ctx}}
	var app *application.App
	guard := &closeGuard{host: host}
	app = application.New(application.Options{
		ShouldQuit: guard.allow,
		Name:       "enbu Next", Description: "暗号化ファイル共有", Icon: assets.Icon,
		Logger: slog.New(slog.DiscardHandler), Services: []application.Service{application.NewService(host)},
		Assets:     application.AssetOptions{Handler: assetsHandler(root)},
		OnShutdown: cancel,
	})
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "enbu", Width: 1100, Height: 754, MinWidth: 620, MinHeight: 520, URL: "/",
		BackgroundColour: application.NewRGB(250, 249, 247),
	})
	guard.app = app
	win.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		if !guard.allow() {
			event.Cancel()
		}
	})
	host.open = func() (string, error) {
		return app.Dialog.OpenFile().AttachToWindow(win).CanChooseFiles(true).CanChooseDirectories(false).PromptForSingleSelection()
	}
	host.many = func() ([]string, error) {
		return app.Dialog.OpenFile().AttachToWindow(win).CanChooseFiles(true).CanChooseDirectories(false).PromptForMultipleSelection()
	}
	host.directory = func() (string, error) {
		return app.Dialog.OpenFile().AttachToWindow(win).CanChooseFiles(false).CanChooseDirectories(true).PromptForSingleSelection()
	}
	host.save = func(name string) (string, error) {
		return app.Dialog.SaveFile().AttachToWindow(win).SetFilename(name).PromptForSingleSelection()
	}
	host.session.progress = func(n int64) { app.Event.Emit("progress", strconv.FormatInt(n, 10)) }
	err = app.Run()
	cancel()
	host.mu.Lock()
	defer host.mu.Unlock()
	host.session.close()
	closeKeys()
	return err
}

type closeGuard struct {
	app      *application.App
	host     *Desktop
	approved atomic.Bool
	asking   atomic.Bool
}

func (g *closeGuard) allow() bool {
	if g.approved.Load() || !g.host.needsWarning() {
		return true
	}
	if g.app != nil && g.asking.CompareAndSwap(false, true) {
		go g.prompt()
	}
	return false
}

func (g *closeGuard) prompt() {
	defer g.asking.Store(false)
	q := g.app.Dialog.Question().SetTitle("同期が終わっていません").SetMessage("この端末で共有スペースを開き直すと、自動更新を再開します。送信中のファイルは元の場所に残してください。")
	q.AddButton("続ける").SetAsCancel().SetAsDefault()
	q.AddButton("終了する").OnClick(func() {
		g.approved.Store(true)
		g.host.Cancel()
		go g.app.Quit()
	})
	q.Show()
}
