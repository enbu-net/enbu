package simulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// fileLifecycle verifies the data written to disk, not merely a successful
// return. A change made here is never overwritten by a pull, and reaches the
// environment only through a push, merged with what others changed meanwhile.
func (w *World) fileLifecycle(ctx context.Context) error {
	a, b := w.Devices[0].App, w.Devices[1].App
	path := filepath.Join(a.RepositoryDir, ".env")
	if _, err := a.PullToFolder(ctx, "default", app.PullOptions{ConfirmAll: true}); err != nil {
		return err
	}
	if err := w.checkOutput("first-pull", path, map[string]string{"BASE": "original"}); err != nil {
		return err
	}
	// A change here survives a pull of someone else's change.
	if err := os.WriteFile(path, []byte("BASE=original\nLOCAL=mine\n"), 0600); err != nil {
		return err
	}
	if err := b.AddVariable(ctx, app.Env("default"), "", "TOKEN", "shared"); err != nil {
		return err
	}
	written, err := a.PullToFolder(ctx, "default", app.PullOptions{ConfirmAll: true})
	if err != nil {
		return err
	}
	if err := checkWritten(written, nil, []string{".env"}); err != nil {
		return err
	}
	if err := w.checkOutput("pull-keeps-change", path, map[string]string{"BASE": "original", "LOCAL": "mine"}); err != nil {
		return err
	}
	// A push merges both changes, here and in the environment.
	pushed, err := a.PushFiles(ctx, app.Env("default"), app.PushOptions{})
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(pushed.Merged, []string{".env"}) {
		return fmt.Errorf("push summary: %+v", pushed)
	}
	merged := map[string]string{"BASE": "original", "LOCAL": "mine", "TOKEN": "shared"}
	if err := w.checkOutput("push-merges", path, merged); err != nil {
		return err
	}
	w.Model["default"] = merged
	// Without a change here, a pull follows the environment.
	if err := b.DeleteVariable(ctx, app.Env("default"), "", "TOKEN"); err != nil {
		return err
	}
	delete(merged, "TOKEN")
	written, err = a.PullToFolder(ctx, "default", app.PullOptions{ConfirmAll: true})
	if err != nil {
		return err
	}
	if err := checkWritten(written, []string{".env"}, nil); err != nil {
		return err
	}
	if err := w.checkOutput("pull-follows", path, merged); err != nil {
		return err
	}
	// --replace takes the environment's file over a change here.
	if err := os.WriteFile(path, []byte("BASE=handwritten\n"), 0600); err != nil {
		return err
	}
	if _, err := a.PullToFolder(ctx, "default", app.PullOptions{Replace: true, ConfirmAll: true}); err != nil {
		return err
	}
	if err := w.checkOutput("replace", path, merged); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if strings.Contains(string(data), "handwritten") {
		return fmt.Errorf("replace kept the change here")
	}
	return w.Check(ctx, "default")
}

func checkWritten(got *app.WrittenFile, written, blocked []string) error {
	if !reflect.DeepEqual(nonEmpty(got.Files.Written), written) || !reflect.DeepEqual(nonEmpty(got.Files.Blocked), blocked) {
		return fmt.Errorf("file summary: got %+v want written %v blocked %v", got.Files, written, blocked)
	}
	return nil
}

func nonEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

func (w *World) checkOutput(label, path string, want map[string]string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	got, err := dotenv.Parse(data)
	if err != nil {
		return err
	}
	if err := w.Tape.Observe("output-file", []any{label, want}, got); err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("%s: output got %v want %v", label, got, want)
	}
	return nil
}
