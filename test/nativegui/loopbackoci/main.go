//go:build nativeguifixture

// Command loopbackoci hosts a disposable registry or preselects a seeded GUI
// fixture. It does not read credentials or bind a non-loopback address.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/google/go-containerregistry/pkg/registry"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "native fixture:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && args[0] == "preselect" {
		workspace, err := os.Getwd()
		if err != nil {
			return err
		}
		return preselect(workspace, os.Getenv("XDG_DATA_HOME"))
	}
	if len(args) != 0 {
		return errors.New("unknown native fixture operation")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	return serve(ctx, os.Stdout)
}

func preselect(workspace, profile string) error {
	if !filepath.IsAbs(workspace) || !filepath.IsAbs(profile) ||
		filepath.Base(workspace) != "close-workspace" || filepath.Base(profile) != "profile" {
		return errors.New("expected an isolated workspace and profile")
	}
	for _, path := range []string{workspace, profile} {
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return errors.New("fixture directory is missing or is not an ordinary directory")
		}
	}
	root, err := os.Stat(filepath.Dir(workspace))
	if err != nil {
		return err
	}
	other, err := os.Stat(filepath.Dir(profile))
	if err != nil || !os.SameFile(root, other) {
		return errors.New("workspace and profile must be sibling fixture directories")
	}
	if descriptor, err := os.Lstat(filepath.Join(workspace, "enbu.artifact.json")); err != nil ||
		!descriptor.Mode().IsRegular() || descriptor.Size() == 0 {
		return errors.New("an existing regular fixture descriptor is required")
	}
	dataDir := config.DataDir(func(name string) string {
		if name == "XDG_DATA_HOME" {
			return profile
		}
		return ""
	})
	if info, err := os.Lstat(dataDir); err == nil && !info.IsDir() || err != nil && !os.IsNotExist(err) {
		return errors.New("invalid fixture application data directory")
	}
	if _, err := os.Lstat(filepath.Join(dataDir, "gui.toml")); !os.IsNotExist(err) {
		return errors.New("preselect will not replace an existing GUI config")
	}
	return config.SaveGUI(dataDir, &config.GUIConfig{SelectedRepo: workspace, RepoHistory: []string{workspace}})
}

func serve(ctx context.Context, ready io.Writer) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	// Existing Distribution test implementation; all objects live in this
	// process. Do not log registry requests or expose any credential options.
	quiet := log.New(io.Discard, "", 0)
	store := registry.New(registry.Logger(quiet))
	server := &http.Server{
		Handler:           http.MaxBytesHandler(store, 2<<20),
		ErrorLog:          quiet,
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       5 * time.Second,
	}
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	if _, err := fmt.Fprintf(ready, "oci://%s/native-smoke/close?plain_http=true\n", listener.Addr()); err != nil {
		return err
	}
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
