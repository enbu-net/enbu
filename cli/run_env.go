package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

// loaderVariables change which program runs or what code a program loads
// before its own: the dynamic linker, shells, language runtimes and Git.
// Every name run passes is one the person let pass (passed), and these need
// --allow each time besides, since letting the name pass once would let a
// teammate change its value later. Names compare case-insensitively, as
// Windows does.
var loaderVariables = map[string]bool{
	"PATH": true, "PATHEXT": true, "COMSPEC": true, "IFS": true,
	"BASH_ENV": true, "ENV": true, "ZDOTDIR": true, "PROMPT_COMMAND": true, "SHELLOPTS": true, "BASHOPTS": true, "PS4": true,
	"NODE_OPTIONS": true, "NODE_PATH": true,
	"PYTHONPATH": true, "PYTHONSTARTUP": true, "PYTHONHOME": true, "PYTHONINSPECT": true,
	"PERL5OPT": true, "PERL5LIB": true, "PERLLIB": true,
	"RUBYOPT": true, "RUBYLIB": true,
	"JAVA_TOOL_OPTIONS": true, "_JAVA_OPTIONS": true, "JDK_JAVA_OPTIONS": true,
	"DOTNET_STARTUP_HOOKS": true, "CORECLR_ENABLE_PROFILING": true, "CORECLR_PROFILER_PATH": true,
	"GIT_SSH_COMMAND": true, "GIT_SSH": true, "GIT_EXEC_PATH": true, "GIT_ASKPASS": true, "GIT_EDITOR": true, "GIT_PAGER": true,
	"GIT_SSH_VARIANT": true, "SSH_ASKPASS": true, "SUDO_ASKPASS": true,
	"EDITOR": true, "VISUAL": true, "PAGER": true, "MANPAGER": true, "LESSOPEN": true, "LESSCLOSE": true, "BROWSER": true,
	"SHELL": true, "HOME": true, "XDG_CONFIG_HOME": true,
	"GOFLAGS": true, "RUSTC_WRAPPER": true, "RUSTFLAGS": true, "CC": true, "CXX": true, "MAKEFLAGS": true,
	"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true, "CURL_CA_BUNDLE": true, "REQUESTS_CA_BUNDLE": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
}

// loaderPrefixes start the names of whole families of such variables.
var loaderPrefixes = []string{"LD_", "DYLD_", "GIT_CONFIG", "NPM_CONFIG_", "PIP_", "PYTHON", "CARGO_", "BUNDLE_", "RUBYGEMS_"}

func isLoaderVariable(name string) bool {
	upper := strings.ToUpper(name)
	if loaderVariables[upper] {
		return true
	}
	for _, p := range loaderPrefixes {
		if strings.HasPrefix(upper, p) {
			return true
		}
	}
	return false
}

// passed are the variables run gives the command: the names this device let
// pass for the environment (app.RunNames), and the ones --allow names. At a
// terminal it asks about names it has not let pass yet; elsewhere it leaves
// them out. A loader variable passes only when --allow names it, and is
// never remembered.
func (f *runFlags) passed(cmd *cobra.Command, a *app.App, pulled *app.PulledEnvironment, all map[string]string) (map[string]string, error) {
	allowed := map[string]bool{}
	for _, name := range f.allow {
		allowed[strings.ToUpper(name)] = true
	}
	known, err := a.RunNames(cmd.Context(), pulled, nil)
	if err != nil {
		return nil, err
	}
	var add, fresh, loaders []string
	for _, name := range slices.Sorted(maps.Keys(all)) {
		upper := strings.ToUpper(name)
		switch {
		case isLoaderVariable(name):
			if !allowed[upper] {
				loaders = append(loaders, name)
			}
		case known[upper]:
		case allowed[upper]:
			add = append(add, name)
		default:
			fresh = append(fresh, name)
		}
	}
	ok, err := askToPass(cmd, fresh)
	if err != nil {
		return nil, err
	}
	if ok {
		add, fresh = append(add, fresh...), nil
	}
	if len(add) > 0 {
		if known, err = a.RunNames(cmd.Context(), pulled, add); err != nil {
			return nil, err
		}
	}
	if len(fresh) > 0 {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: not passed to the command, since you have not let them pass on this computer: %s (run enbu run at a terminal, or pass --allow NAME)\n", strings.Join(fresh, ", "))
	}
	if len(loaders) > 0 {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: not passed to the command, since they change what programs load: %s (pass --allow NAME for each one you expect)\n", strings.Join(loaders, ", "))
	}
	return passedValues(all, allowed, known), nil
}

// askToPass asks at a terminal whether run may pass the names fresh, now and
// from now on.
func askToPass(cmd *cobra.Command, fresh []string) (bool, error) {
	if len(fresh) == 0 || !interactive(cmd) {
		return false, nil
	}
	cmd.PrintErrln("The environment has variables you have not passed to commands on this computer:")
	for _, name := range fresh {
		cmd.PrintErrf("  %s\n", name)
	}
	return confirmCancellable(cmd, "Pass them, now and from now on?")
}

// confirmCancellable is confirm that gives up when the command's context
// ends, as Ctrl-C ends it, so the command it asked about never starts.
func confirmCancellable(cmd *cobra.Command, question string) (bool, error) {
	type answer struct {
		ok  bool
		err error
	}
	answered := make(chan answer, 1)
	go func() {
		ok, err := confirm(cmd, question)
		answered <- answer{ok, err}
	}()
	select {
	case a := <-answered:
		return a.ok, a.err
	case <-cmd.Context().Done():
		cmd.PrintErrln()
		return false, cancelled(cmd)
	}
}

// passedValues are the variables of all that --allow names, or that this
// device let pass and change nothing programs load.
func passedValues(all map[string]string, allowed, known map[string]bool) map[string]string {
	out := make(map[string]string, len(all))
	for name, value := range all {
		upper := strings.ToUpper(name)
		if allowed[upper] || (known[upper] && !isLoaderVariable(name)) {
			out[name] = value
		}
	}
	return out
}

// maskable is what run conceals in output: the variables it passed, and each
// one it left out whose value the command still has from the shell, under
// any name, such as a proxy URL with a password in HTTP_PROXY. A value left out that the
// command does not have, such as a teammate's HOME, is not concealed, so a
// path that happens to match it reads as it is.
func maskable(all, passed map[string]string, env []string) map[string]string {
	out := maps.Clone(passed)
	for _, kv := range env {
		_, value, ok := cutEnv(kv)
		if !ok || value == "" {
			continue
		}
		for key, v := range all {
			if _, sent := passed[key]; !sent && v == value {
				out[key] = v
			}
		}
	}
	return out
}
