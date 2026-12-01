package main

// graph pins the module's package graph: for each package (a directory
// relative to the repository root), the packages of this module its non-test
// files may import. A new edge is a design change: add it here in the same
// pull request, where review sees it. Every edge must also follow the layers
// (rank).
var graph = map[string][]string{
	".":                       {"app", "cli", "pkg/apperr", "pkg/clock", "pkg/process"},
	"app":                     {"pkg/age", "pkg/apperr", "pkg/auth", "pkg/clock", "pkg/config", "pkg/dotenv", "pkg/fsutil", "pkg/identity", "pkg/keystore", "pkg/merge", "pkg/policy", "pkg/protocol", "pkg/provider/git", "pkg/provider/github", "pkg/signing", "pkg/storage", "pkg/winbridge", "pkg/wsp"},
	"app/apptest":             {"pkg/clock", "pkg/config", "pkg/identity", "pkg/signing", "pkg/storage", "pkg/wsp"},
	"assets":                  {},
	"cli":                     {"app", "desktop", "desktop/rpc", "pkg/age", "pkg/apperr", "pkg/auth", "pkg/clock", "pkg/config", "pkg/fsutil", "pkg/identity", "pkg/signing", "pkg/winbridge"},
	"desktop":                 {"app", "pkg/apperr", "pkg/auth", "pkg/clock", "pkg/config", "pkg/fsutil", "pkg/identity", "pkg/provider/git", "pkg/selfupdate"},
	"desktop/rpc":             {"desktop", "pkg/apperr"},
	"desktop/wails":           {"app", "assets", "desktop", "pkg/clock", "pkg/config", "pkg/process", "pkg/selfupdate", "pkg/winbridge", "web"},
	"pkg/age":                 {},
	"pkg/apperr":              {},
	"pkg/auth":                {"pkg/apperr", "pkg/clock", "pkg/config", "pkg/fsutil", "pkg/identity", "pkg/keystore", "pkg/provider/github", "pkg/winbridge"},
	"pkg/clock":               {},
	"pkg/config":              {"pkg/apperr", "pkg/fsutil"},
	"pkg/dotenv":              {},
	"pkg/fsutil":              {"pkg/clock"},
	"pkg/identity":            {"pkg/clock", "pkg/config", "pkg/fsutil", "pkg/keystore", "pkg/signing"},
	"pkg/keystore":            {"pkg/clock"},
	"pkg/merge":               {},
	"pkg/policy":              {"pkg/clock"},
	"pkg/process":             {},
	"pkg/protocol":            {},
	"pkg/provider":            {},
	"pkg/provider/git":        {"pkg/fsutil"},
	"pkg/provider/github":     {"pkg/provider"},
	"pkg/selfupdate":          {"pkg/clock", "pkg/fsutil"},
	"pkg/signing":             {},
	"pkg/storage":             {"pkg/fsutil"},
	"pkg/storage/storagetest": {"pkg/storage"},
	"pkg/winbridge":           {"pkg/age", "pkg/apperr", "pkg/clock", "pkg/identity", "pkg/keystore", "pkg/signing"},
	"pkg/wsp":                 {"pkg/age", "pkg/clock", "pkg/fsutil", "pkg/policy", "pkg/signing", "pkg/storage"},
	"web":                     {},
}

// rank orders the layers: a package imports only packages of a lower rank,
// except that pkg/ packages import each other along the pinned graph. Tests
// and tools stand outside the layers.
func rank(pkg string) int {
	switch {
	case pkg == "assets" || pkg == "web" || hasPathPrefix(pkg, pkgDir):
		return 0
	case hasPathPrefix(pkg, "app"):
		return 1
	case pkg == "desktop":
		return 2
	case pkg == "desktop/rpc":
		return 3
	case pkg == "cli" || pkg == "desktop/wails":
		return 4
	case pkg == ".":
		return 5
	default: // test/, tools/
		return 6
	}
}

// pure packages decide; they never touch files, the network, processes or
// the OS. Their tests drive them with plain values.
var pure = []string{
	"pkg/age",
	"pkg/apperr",
	"pkg/dotenv",
	"pkg/merge",
	"pkg/policy",
	"pkg/protocol",
	"pkg/signing",
}

// sideEffectImports are the standard and x/ packages a pure package may not
// import (a prefix covers its subpackages).
var sideEffectImports = []string{
	"io/fs",
	"io/ioutil",
	"net",
	"os",
	"path/filepath",
	"syscall",
	"unsafe",
	"golang.org/x/sys",
}

// processFiles may start another process. enbu holds decrypted secrets in
// memory, so every place that runs a program is reviewed: add a file here
// only with a reason.
var processFiles = map[string]string{
	"cli/run.go":                      "`enbu run` starts the user's command",
	"cli/run_child_linux.go":          "binds the child of `enbu run` to enbu's lifetime",
	"cli/run_child_other.go":          "binds the child of `enbu run` to enbu's lifetime",
	"desktop/wails/protocol_linux.go": "registers the enbu:// handler with xdg-mime",
	"pkg/auth/browser.go":             "opens the sign-in page in the browser",
	"pkg/selfupdate/install.go":       "mounts a macOS update image",
	"pkg/selfupdate/process.go":       "relaunches the updated app",
	"pkg/winbridge/client.go":         "starts the Windows enbu.exe bridge",
	"pkg/winbridge/wsl.go":            "finds the Windows enbu.exe from WSL",
	"tools/workflowlint/main.go":      "runs actionlint",
}

// unsafeFiles may import unsafe.
var unsafeFiles = map[string]string{
	"cli/run_windows.go":             "Job Object structures for `enbu run`",
	"pkg/identity/enclave_darwin.go": "Secure Enclave through CoreFoundation",
}

// testHelpers are the non-test packages that may import "testing".
var testHelpers = []string{"app/apptest", "pkg/storage/storagetest"}

// File length, in lines that hold code (not blank, not only a comment).
const (
	maxCodeLines     = 300
	maxTestCodeLines = 500
)

// longFiles are over the limit today. Each may not grow; remove its entry once
// it is split below the limit. Never add one.
var longFiles = map[string]int{
	"app/catalog.go":                         339,
	"app/environments.go":                    331,
	"app/history.go":                         343,
	"app/keys.go":                            460,
	"app/keys_test.go":                       511,
	"app/members_test.go":                    790,
	"app/push.go":                            442,
	"app/resource.go":                        390,
	"app/wsp_security_test.go":               664,
	"cli/member.go":                          362,
	"desktop/rpc/server.go":                  353,
	"pkg/auth/credential_store.go":           320,
	"pkg/auth/device_flow.go":                320,
	"pkg/auth/token_store.go":                323,
	"pkg/identity/enclave_darwin.go":         391,
	"pkg/identity/manager.go":                416,
	"pkg/identity/tpm.go":                    399,
	"pkg/merge/merge.go":                     370,
	"pkg/storage/oci.go":                     322,
	"pkg/storage/storagetest/storagetest.go": 319,
	"pkg/winbridge/bridge_test.go":           790,
	"pkg/winbridge/client.go":                442,
	"pkg/wsp/chain.go":                       500,
	"pkg/wsp/control.go":                     384,
	"pkg/wsp/control_merge.go":               376,
	"pkg/wsp/keys.go":                        326,
	"pkg/wsp/roster.go":                      435,
	"pkg/wsp/state.go":                       327,
	"test/scenario_test.go":                  616,
	"test/simulation/file_swarm.go":          594,
	"test/simulation/linearizability.go":     676,
	"test/simulation/protocol.go":            813,
	"test/simulation/scenarios.go":           859,
	"tools/apperrlint/main.go":               352,
	"tools/workflowlint/cache_test.go":       596,
}
