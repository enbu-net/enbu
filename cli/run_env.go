package cli

import (
	"maps"
	"slices"
	"strings"
)

// loaderVariables change which program runs or what code a program loads
// before its own: the dynamic linker, shells, language runtimes and Git. A
// member who may write the environment could otherwise run code on every
// teammate's computer that uses `enbu run`, so run leaves them out unless the
// person names them with --allow. Names compare case-insensitively, as
// Windows does. The list is a best effort, not a sandbox: a tool can read
// settings from a variable nobody listed here, and the program run gets every
// other variable as written. Only run what you would run with these values in
// your own shell.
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

// isLoaderVariable reports whether name changes what programs load or run.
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

// withoutLoaderVariables returns secrets less the loader variables not named
// in allow, and the names it left out, sorted.
func withoutLoaderVariables(secrets map[string]string, allow []string) (map[string]string, []string) {
	allowed := map[string]bool{}
	for _, name := range allow {
		allowed[strings.ToUpper(name)] = true
	}
	out := make(map[string]string, len(secrets))
	var dropped []string
	for _, name := range slices.Sorted(maps.Keys(secrets)) {
		if isLoaderVariable(name) && !allowed[strings.ToUpper(name)] {
			dropped = append(dropped, name)
			continue
		}
		out[name] = secrets[name]
	}
	return out, dropped
}

// maskable is what run conceals in output: the variables it passed, and each
// one it left out that the command still has with the same value from the
// shell, such as a proxy URL with a password. A value left out that the
// command does not have, such as a teammate's HOME, is not concealed, so a
// path that happens to match it reads as it is.
func maskable(all, passed map[string]string, env []string) map[string]string {
	out := maps.Clone(passed)
	for _, kv := range env {
		name, value, ok := cutEnv(kv)
		if !ok {
			continue
		}
		for key, v := range all {
			if _, sent := passed[key]; !sent && v == value && strings.EqualFold(key, name) {
				out[key] = v
			}
		}
	}
	return out
}
