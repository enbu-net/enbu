package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
)

// runFlags are the options of one `enbu run`.
type runFlags struct {
	envName, file          string
	preserveEnv, noMasking bool
	allow                  []string
}

func newRunCommand(a *app.App) *cobra.Command {
	var f runFlags
	cmd := &cobra.Command{
		Use:   "run [flags] -- COMMAND [ARGS...]",
		Short: "Run a command with the secrets in its environment",
		Long: `Decrypts the variables of the environment's .env file (or of the file --file
names) and runs COMMAND with them as environment variables, without writing
the file. Secrets replace variables of the same
name unless --preserve-env is given. The command's exit status is returned.

When stdout or stderr is not a terminal, as in a CI job or a log, secret values
of 6 characters or more that the command prints there are replaced with
"<concealed by enbu>". A terminal is passed to the command as it is.
--no-masking turns this off.

Variables that change which program runs or what it loads first (PATH,
LD_PRELOAD, DYLD_*, NODE_OPTIONS, PYTHONPATH, BASH_ENV, GIT_SSH_COMMAND and
the like) are left out, since anyone who may change the environment could
use them to run code on your computer. Pass --allow NAME for each one you
expect.`,
		Args: appArgs(cobra.MinimumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if jsonEnabled(cmd) {
				return invalidArgument("--json cannot be used with run: the command owns stdout", nil)
			}
			all, err := f.variables(cmd, a)
			if err != nil {
				return err
			}
			secrets, dropped := withoutLoaderVariables(all, f.allow)
			if len(dropped) > 0 {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: not passed to the command, since they change what programs load: %s (pass --allow NAME for each one you expect)\n", strings.Join(dropped, ", "))
			}
			child := exec.Command(args[0], args[1:]...)
			release := bindToEnbu(child)
			defer release()
			child.Env = mergedEnv(os.Environ(), secrets, f.preserveEnv)
			child.Stdin = cmd.InOrStdin()
			// Wait has copied all output once it returns; what a masker
			// still holds is output that did not turn into a value. A value
			// left out is masked too: the command may hold the same value
			// from this shell, such as a proxy URL with a password.
			defer f.connectOutput(cmd, child, all)()
			return runChild(cmd, child)
		},
	}
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVarP(&f.envName, flagEnv, "e", "", usageEnv)
	cmd.Flags().BoolVar(&f.preserveEnv, "preserve-env", false, "Keep variables already set in the environment over secrets of the same name")
	cmd.Flags().BoolVar(&f.noMasking, "no-masking", false, "Do not conceal secret values in output that is not a terminal")
	cmd.Flags().StringArrayVar(&f.allow, "allow", nil, "Pass this variable although it changes what programs load, such as PATH or NODE_OPTIONS (repeatable)")
	cmd.Flags().StringVar(&f.file, "file", "", "Take the variables from this .env file of the environment instead of its own .env")
	return cmd
}

// variables are the variables of the environment's .env, or of f.file.
func (f *runFlags) variables(cmd *cobra.Command, a *app.App) (map[string]string, error) {
	result, err := a.PullEnvironment(cmd.Context(), f.envName)
	if err != nil {
		return nil, err
	}
	if f.file == "" {
		return result.Variables, nil
	}
	paths, err := folderPaths(a, []string{f.file})
	if err != nil {
		return nil, err
	}
	return result.FileVariables(paths[0])
}

// connectOutput gives child the command's output, masking secrets where it
// is not a terminal, and returns what flushes the maskers.
func (f *runFlags) connectOutput(cmd *cobra.Command, child *exec.Cmd, secrets map[string]string) func() {
	values := maskedValues(secrets)
	stdout := outputFor(cmd.OutOrStdout(), values, f.noMasking)
	stderr := stdout
	if !sameWriter(cmd.ErrOrStderr(), cmd.OutOrStdout()) {
		stderr = outputFor(cmd.ErrOrStderr(), values, f.noMasking)
	}
	child.Stdout = stdout
	child.Stderr = stderr
	return func() { flushMasked(stdout, stderr) }
}

// runChild runs child to its end and returns its exit status as an error.
//
// Ctrl-C reaches the whole foreground process group, so the command gets it
// directly and decides what it means; enbu only stays alive to report how it
// ended. Termination signals sent to enbu alone are passed on, so the
// command, which holds the secrets, is not left running on its own.
func runChild(cmd *cobra.Command, child *exec.Cmd) error {
	if err := containCommand(); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: the command may outlive enbu if enbu is killed: %v\n", err)
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, append([]os.Signal{os.Interrupt}, forwardedSignals...)...)
	defer signal.Stop(signals)
	name := child.Args[0]
	if err := child.Start(); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: running %s: %v\n", name, err)
		return &apperr.ExitError{Code: startFailureCode(err)}
	}
	done := make(chan struct{})
	go forwardSignals(child, signals, done)
	err := child.Wait()
	close(done)
	if code, ok := exitCode(err); ok {
		return &apperr.ExitError{Code: code}
	}
	if err != nil {
		return invalidArgument("running "+name, err)
	}
	return nil
}

// forwardSignals passes the termination signals enbu gets to child until
// done closes.
func forwardSignals(child *exec.Cmd, signals <-chan os.Signal, done <-chan struct{}) {
	for {
		select {
		case s := <-signals:
			if s != os.Interrupt {
				_ = child.Process.Signal(s)
			}
		case <-done:
			return
		}
	}
}

// sameWriter reports whether a and b are one writer, so stdout and stderr
// share a masker and keep their order. It never compares values whose type
// cannot be compared, which would panic.
func sameWriter(a, b io.Writer) bool {
	t := reflect.TypeOf(a)
	return t == reflect.TypeOf(b) && t != nil && t.Comparable() && a == b
}

func flushMasked(writers ...io.Writer) {
	for _, w := range writers {
		if m, ok := w.(*masker); ok {
			_ = m.Flush()
		}
	}
}

// forwardedSignals are passed on to the command when enbu receives them.
var forwardedSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}

// exitCode is the status a shell would report for the command: its exit
// code, or 128 plus the signal that ended it.
func exitCode(err error) (int, bool) {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return 0, false
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal()), true
	}
	return exit.ExitCode(), true
}

// startFailureCode follows the shell: 127 when the command is not found,
// 126 when it was found but could not be run.
func startFailureCode(err error) int {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return 127
	}
	return 126
}

// mergedEnv is base with secrets applied. Secrets win over base unless
// preserve is set. The result is sorted so it is stable.
func mergedEnv(base []string, secrets map[string]string, preserve bool) []string {
	return mergeEnv(base, secrets, preserve, runtime.GOOS == "windows")
}

// mergeEnv is mergedEnv with the platform's rule for names: with foldCase,
// names that differ only in case are one variable, as on Windows, and the
// spelling that wins is kept.
func mergeEnv(base []string, secrets map[string]string, preserve, foldCase bool) []string {
	type variable struct{ name, value string }
	key := func(name string) string {
		if foldCase {
			return strings.ToUpper(name)
		}
		return name
	}
	env := map[string]variable{}
	for _, kv := range base {
		if name, value, ok := cutEnv(kv); ok {
			env[key(name)] = variable{name, value}
		}
	}
	// Sorted, so when two secrets fold to one name the same one always wins.
	for _, name := range slices.Sorted(maps.Keys(secrets)) {
		value := secrets[name]
		k := key(name)
		if _, set := env[k]; set && preserve {
			continue
		}
		env[k] = variable{name, value}
	}
	out := make([]string, 0, len(env))
	for _, v := range env {
		out = append(out, v.name+"="+v.value)
	}
	sort.Strings(out)
	return out
}

// cutEnv splits NAME=VALUE. A leading '=' is part of the name: Windows keeps
// the working directory of each drive in hidden variables such as
// "=C:=C:\work", which must reach the command unchanged.
func cutEnv(kv string) (name, value string, ok bool) {
	if kv == "" {
		return "", "", false
	}
	i := strings.IndexByte(kv[1:], '=')
	if i < 0 {
		return "", "", false
	}
	return kv[:i+1], kv[i+2:], true
}
