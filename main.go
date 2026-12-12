package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime/debug"

	"github.com/enbu-net/enbu/app"
	enbucli "github.com/enbu-net/enbu/cli"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/process"
	"github.com/spf13/cobra"
)

var (
	Version string
)

func main() {
	// Before anything decrypts: keeps same-user processes out of enbu's memory.
	if err := process.Harden(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Warning: other processes of this user may read enbu's memory: %v\n", err)
	}
	os.Exit(execute())
}

// execute runs the command and returns the exit code, so that its deferred
// calls run before main exits.
func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	// The first interrupt cancels ctx; a second one ends the process, even
	// when a call that ignores ctx (such as a Windows enbu.exe stuck on a
	// prompt) is still running.
	go func() {
		<-ctx.Done()
		stop()
	}()

	service := app.New(clock.New(), config.DataDir(os.Getenv), os.Getenv)
	wd, err := os.Getwd()
	if err == nil {
		service.RepositoryDir = repositoryDir(wd)
	}
	command := enbucli.New(getVersion(), service, enbucli.Process{Environ: os.Environ(), Dir: wd})
	if err := executeCommand(ctx, command); err != nil {
		return apperr.ExitCode(err)
	}
	return 0
}

func runCommand(ctx context.Context, command *cobra.Command) error {
	if err := command.ExecuteContext(ctx); err != nil {
		err = apperr.Normalize(err)
		log.SetFlags(0)
		enbucli.RenderExecutionError(command, err, os.Args[1:], os.Getenv("ENBU_DEBUG") != "")
		return err
	}
	return nil
}

func getVersion() string {
	if Version != "" {
		return Version
	}

	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "(devel)" {
			return info.Main.Version
		}

		if v, ok := getVCSBuildVersion(info); ok {
			return v
		}
	}

	return "(unset)"
}

func getVCSBuildVersion(info *debug.BuildInfo) (string, bool) {
	var (
		revision string
		dirty    string
	)

	for _, v := range info.Settings {
		switch v.Key {
		case "vcs.revision":
			revision = v.Value
		case "vcs.modified":
			if v.Value == "true" {
				dirty = " (dirty)"
			}
		}
	}

	if revision == "" {
		return "", false
	}

	return revision + dirty, true
}

// repositoryDir is the folder holding the workspace descriptor at or above wd, or wd when
// there is none. Paths are relative to it, wherever below it the command
// runs, so a file shared from a subfolder lands at the same place on every
// device.
func repositoryDir(wd string) string {
	if dir, err := config.FindProject(wd); err == nil {
		return dir
	}
	return wd
}
