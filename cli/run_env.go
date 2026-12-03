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
	"EDITOR": true, "VISUAL": true, "PAGER": true, "BROWSER": true,
}

// loaderPrefixes start the names of whole families of such variables.
var loaderPrefixes = []string{"LD_", "DYLD_", "GIT_CONFIG", "NPM_CONFIG_", "PIP_"}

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
