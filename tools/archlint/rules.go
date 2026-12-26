package main

const (
	artifactPkg               = "pkg/artifact"
	artifactRepoPkg           = artifactPkg + "/repository"
	artifactCausalPkg         = artifactPkg + "/internal/causal"
	artifactNextWirePkg       = artifactPkg + "/nextwire"
	artifactNextCandidatePkg  = artifactPkg + "/internal/nextcandidate"
	artifactNextTrustPkg      = artifactPkg + "/nexttrust"
	artifactNextRepoPkg       = artifactPkg + "/nextrepo"
	artifactNextPinLocalPkg   = artifactPkg + "/nextpinlocal"
	artifactNextMemberPkg     = artifactPkg + "/nextmemberlocal"
	artifactNextMemberFlowPkg = artifactPkg + "/nextmemberflow"
	artifactNextIssuePkg      = artifactPkg + "/nextissuancelocal"
	artifactNextFixtureOCIPkg = artifactPkg + "/nextfixtureoci"
	storagePkg                = "pkg/storage"
)

// graph pins the module's package graph: for each package (a directory
// relative to the repository root), the packages of this module its non-test
// files may import. A new edge is a design change: add it here in the same
// pull request, where review sees it. Every edge must also follow the layers
// (rank).
var graph = map[string][]string{
	".":                       {"app", "cli", "pkg/apperr", "pkg/clock", "pkg/config", "pkg/process"},
	"app":                     {"pkg/age", "pkg/apperr", artifactPkg, artifactRepoPkg, artifactNextIssuePkg, artifactNextTrustPkg, artifactNextWirePkg, artifactNextMemberFlowPkg, "pkg/signing", "pkg/auth", "pkg/clock", "pkg/config", "pkg/dotenv", "pkg/environment", "pkg/fsutil", "pkg/identity", "pkg/keystore", "pkg/provider/git", storagePkg, "pkg/storage/local", "pkg/storage/oci", "pkg/storage/s3", "pkg/winbridge"},
	"app/apptest":             {"pkg/fsutil", "pkg/identity", "pkg/signing"},
	"assets":                  {},
	"cli":                     {"app", "desktop", "desktop/rpc", "pkg/apperr", artifactPkg, "pkg/auth", "pkg/clock", "pkg/fsutil", "pkg/identity", "pkg/runenv", "pkg/winbridge"},
	"desktop":                 {"app", "pkg/apperr", "pkg/auth", "pkg/clock", "pkg/config", "pkg/fsutil", "pkg/identity", "pkg/provider/git", "pkg/selfupdate"},
	"desktop/rpc":             {"desktop", "pkg/apperr"},
	"desktop/wails":           {"app", "assets", "desktop", "pkg/clock", "pkg/config", "pkg/process", "pkg/selfupdate", "pkg/winbridge", "pkg/wininstall", "web"},
	"pkg/age":                 {"pkg/secretmem"},
	"pkg/apperr":              {},
	artifactCausalPkg:         {},
	artifactNextWirePkg:       {"pkg/age", artifactPkg, "pkg/signing"},
	artifactNextTrustPkg:      {artifactPkg, artifactNextWirePkg, artifactNextCandidatePkg, "pkg/signing", "pkg/age", "pkg/secretmem"},
	artifactNextFixtureOCIPkg: {artifactPkg, artifactNextTrustPkg, artifactNextWirePkg},
	artifactNextRepoPkg:       {artifactPkg, artifactNextTrustPkg, artifactNextWirePkg, artifactNextCandidatePkg, "pkg/age", "pkg/secretmem", "pkg/signing"},
	artifactNextCandidatePkg:  {artifactPkg, artifactNextWirePkg},
	artifactNextPinLocalPkg:   {artifactPkg, artifactNextTrustPkg, "pkg/clock", "pkg/fsutil"},
	artifactNextMemberPkg:     {artifactPkg, artifactNextTrustPkg, artifactNextWirePkg, "pkg/clock", "pkg/fsutil"},
	artifactNextMemberFlowPkg: {artifactPkg, artifactNextTrustPkg, artifactNextWirePkg, artifactNextMemberPkg, artifactNextFixtureOCIPkg, "pkg/signing"},
	artifactNextIssuePkg:      {artifactPkg, artifactNextTrustPkg, artifactNextPinLocalPkg, artifactNextFixtureOCIPkg, "pkg/signing", artifactNextWirePkg},
	artifactPkg:               {artifactCausalPkg, "pkg/dotenv", "pkg/merge"},
	artifactRepoPkg:           {"pkg/age", artifactPkg, "pkg/policy", "pkg/signing", storagePkg},
	"pkg/auth":                {"pkg/apperr", "pkg/clock", "pkg/config", "pkg/fsutil", "pkg/identity", "pkg/keystore", "pkg/provider/github", "pkg/winbridge"},
	"pkg/clock":               {},
	"pkg/config":              {"pkg/fsutil"},
	"pkg/dotenv":              {},
	"pkg/environment":         {"pkg/apperr"},
	"pkg/fsutil":              {"pkg/clock"},
	"pkg/identity":            {"pkg/clock", "pkg/fsutil", "pkg/keystore", "pkg/secretmem", "pkg/signing"},
	"pkg/keystore":            {"pkg/clock"},
	"pkg/merge":               {},
	"pkg/policy":              {"pkg/clock"},
	"pkg/process":             {},
	"pkg/provider":            {},
	"pkg/provider/git":        {"pkg/fsutil"},
	"pkg/runenv":              {},
	"pkg/provider/github":     {"pkg/provider"},
	"pkg/secretmem":           {},
	"pkg/selfupdate":          {"pkg/clock", "pkg/fsutil"},
	"pkg/wininstall":          {"pkg/selfupdate"},
	"pkg/signing":             {"pkg/secretmem"},
	storagePkg:                {},
	"pkg/storage/local":       {"pkg/fsutil", storagePkg},
	"pkg/storage/oci":         {storagePkg},
	"pkg/storage/s3":          {storagePkg},
	"pkg/storage/storagetest": {storagePkg},
	"pkg/winbridge":           {"pkg/age", "pkg/apperr", "pkg/clock", "pkg/identity", "pkg/keystore", "pkg/signing"},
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
	artifactPkg,
	artifactRepoPkg,
	artifactCausalPkg,
	artifactNextWirePkg,
	artifactNextCandidatePkg,
	artifactNextTrustPkg,
	artifactNextRepoPkg,
	"pkg/age",
	"pkg/apperr",
	"pkg/dotenv",
	"pkg/environment",
	"pkg/merge",
	"pkg/policy",
	"pkg/runenv",
	"pkg/secretmem",
	"pkg/signing",
	storagePkg,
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

// envFiles may read the process environment. Every variable enbu reads is a
// setting a person can change without enbu asking, so they are kept in a few
// reviewed places; everything else takes the value as a parameter.
var envFiles = map[string]string{
	"desktop/wails/main.go":                 "hands the environment to the App; the single-instance lock follows the data directory variables",
	"main.go":                               "hands the environment to the App and the CLI (`enbu run`, ENBU_DEBUG)",
	"desktop/wails/protocol_linux.go":       "XDG directories and AppImage path for the enbu:// handler",
	"main_coverage.go":                      "where coverage builds write their profile",
	"pkg/identity/hardware_identitytest.go": "the TPM simulator of identity tests",
	"pkg/selfupdate/process.go":             "the relaunched app keeps the environment",
	"pkg/storage/s3/s3.go":                  "the AWS region variables",
	"pkg/winbridge/wsl.go":                  "WSL's own variables tell that enbu runs inside WSL",
}

// unsafeFiles may import unsafe.
var unsafeFiles = map[string]string{
	"pkg/identity/enclave_api_darwin.go": "Secure Enclave through CoreFoundation",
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
var longFiles = map[string]int{}

// Control verification and key planning also stay free of Store access
// inside the repository. The whole parent package is checked by graph.
var artifactDecisions = []string{
	"ack.go", "commit.go", "control.go", "control_index.go", "control_policy.go",
	"enrollment.go", "grant.go", "keys.go", "replica.go",
}
