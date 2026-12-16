// Package runenv decides what `enbu run` hands a command: which variables
// pass (loader and account settings only when named each time), how they merge into the
// command's environment, and which values its output conceals. It never
// starts a process or reads the environment itself; cli does both.
package runenv

import (
	"maps"
	"slices"
	"sort"
	"strings"
)

// loaderVariables change which program runs or what code a program loads
// before its own: the dynamic linker, shells, language runtimes and Git.
// The same rule covers enbu configuration and its GitHub account override.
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
	"LUA_INIT": true, "LUA_PATH": true, "LUA_CPATH": true,
	"JAVA_TOOL_OPTIONS": true, "_JAVA_OPTIONS": true, "JDK_JAVA_OPTIONS": true,
	"DOTNET_STARTUP_HOOKS": true, "CORECLR_ENABLE_PROFILING": true, "CORECLR_PROFILER_PATH": true,
	"GIT_SSH_COMMAND": true, "GIT_SSH": true, "GIT_EXEC_PATH": true, "GIT_ASKPASS": true, "GIT_EDITOR": true, "GIT_PAGER": true,
	"GIT_SSH_VARIANT": true, "SSH_ASKPASS": true, "SUDO_ASKPASS": true, "GITHUB_TOKEN": true,
	"GIT_EXTERNAL_DIFF": true, "GIT_PROXY_COMMAND": true, "GIT_SEQUENCE_EDITOR": true, "GIT_TEMPLATE_DIR": true,
	"EDITOR": true, "VISUAL": true, "PAGER": true, "MANPAGER": true, "LESSOPEN": true, "LESSCLOSE": true, "BROWSER": true,
	"SHELL": true, "HOME": true, "XDG_CONFIG_HOME": true,
	"GOFLAGS": true, "RUSTC_WRAPPER": true, "RUSTFLAGS": true, "CC": true, "CXX": true, "MAKEFLAGS": true,
	"SSL_CERT_FILE": true, "SSL_CERT_DIR": true, "NODE_EXTRA_CA_CERTS": true, "CURL_CA_BUNDLE": true, "REQUESTS_CA_BUNDLE": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, "NO_PROXY": true,
}

// loaderPrefixes start the names of whole families of such variables.
var loaderPrefixes = []string{
	"LD_", "DYLD_", "GIT_CONFIG", "NPM_CONFIG_", "PIP_", "PYTHON", "CARGO_", "BUNDLE_", "RUBYGEMS_",
	"LUA_INIT_", "LUA_PATH_", "LUA_CPATH_", "ENBU_",
}

func IsLoaderVariable(name string) bool {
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

// Passed are the variables of all that --allow names, or that this
// device let pass and do not require per-run approval.
func Passed(all map[string]string, allowed, known map[string]bool) map[string]string {
	out := make(map[string]string, len(all))
	for name, value := range all {
		upper := strings.ToUpper(name)
		if allowed[upper] || (known[upper] && !IsLoaderVariable(name)) {
			out[name] = value
		}
	}
	return out
}

// Maskable is what run conceals in output: the variables it passed, and each
// one it left out whose value the command still has from the shell, under
// any name, such as a proxy URL with a password in HTTP_PROXY. A value left out that the
// command does not have, such as a teammate's HOME, is not concealed, so a
// path that happens to match it reads as it is.
func Maskable(all, passed map[string]string, env []string) map[string]string {
	out := maps.Clone(passed)
	for _, kv := range env {
		_, value, ok := CutEnv(kv)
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

// MergeEnv is base with secrets applied, sorted so it is stable; secrets
// win over base unless preserve is set. With foldCase,
// names that differ only in case are one variable, as on Windows, and the
// spelling that wins is kept.
func MergeEnv(base []string, secrets map[string]string, preserve, foldCase bool) []string {
	type variable struct{ name, value string }
	key := func(name string) string {
		if foldCase {
			return strings.ToUpper(name)
		}
		return name
	}
	env := map[string]variable{}
	for _, kv := range base {
		if name, value, ok := CutEnv(kv); ok {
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

// CutEnv splits NAME=VALUE. A leading '=' is part of the name: Windows keeps
// the working directory of each drive in hidden variables such as
// "=C:=C:\work", which must reach the command unchanged.
func CutEnv(kv string) (name, value string, ok bool) {
	if kv == "" {
		return "", "", false
	}
	i := strings.IndexByte(kv[1:], '=')
	if i < 0 {
		return "", "", false
	}
	return kv[:i+1], kv[i+2:], true
}
