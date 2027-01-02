# AGENTS.md

This file provides guidance to Agent tool when working with code in this repository.

## What is enbu

Share encrypted files through an OCI registry (including GHCR) or an S3 bucket prefix. Each device has a hybrid age recipient and a separate signing key. A signed Control rooted in `enbu.artifact.json` determines membership. GitHub sign-in is only for GHCR.

## Notes

- After writing code, always write tests for the relevant areas.
- Lint rules: `.golangci.yaml` (mistakes that compile, gosec, hard-coded strings via goconst, an `http.Client` without a timeout, copies over 128 bytes and other performance checks, functions over 60 lines, cognitive complexity 25 or `if` nesting 5) and `tools/archlint` (`tools/archlint/rules.go`: the pinned package graph and its layers, pure packages that never touch files, network or processes, the files that may start a process, use unsafe or read the environment, and files over 300 lines of code, 500 for tests). A new package edge, process file, environment file or pure package is a design change made in `rules.go`. The exclusion lists in both are known debt: shrink them, never add to them. web/ and vscode/ have the same limits in their `vite.config.ts`, where oxlint (through Vite+, type-aware and type-checking with tsrs, the Rust port of the TypeScript 7 checker) also turns its correctness, suspicious and perf categories and the import, unicorn, promise and vitest plugins into errors, and UI text comes only from `m.<key>()` (`react/jsx-no-literals`). knip (`web/knip.json`, `vscode/knip.json`) fails `task gui/check` and `task vscode/check` on unused files, exports and dependencies: delete what it finds or stop exporting it rather than adding to its ignore lists.
- Force-pushes are prohibited.
- CI runs on pull requests only, plus one nightly run on main; merges do not run it again. A pull request's checks finish within five minutes 99% of the time: a job over about three needs splitting. macOS (`macos.yaml`) is not a pull request check, because GitHub often takes 5 to 15 minutes to find a macOS runner: it runs nightly on main, up to three times until a commit passes; run it by hand on a branch to test one before its merge. `scripts/ci_changes.py` skips the build and test jobs for docs-only pull requests, and runs one Windows job (core tests every time; Identity E2E, storage race tests and the native GUI checks only when a pull request touches them; Linux cross-builds the Windows app), and GUI properties, the Next client audit (`task next/audit`) and the Renovate check only when a pull request touches what they check; Windows ARM64 core tests run nightly only. Pull requests run go test without -shuffle so packages they do not change reuse the results main's nightly run cached (the nightly coverage run shuffles), and tests write temporary files to tmpfs (Linux) or a RAM disk (macOS, and x64 Windows through ImDisk, whose installer, pinned by its hash, the toolchain workflow copies to GHCR); the Linux jobs that test only fixture-tagged packages skip go test's vet, which golangci-lint's govet covers. Identity E2E (Linux), the storage E2E, the scenario tests and the scale check share one Integration job. The Go unit job leaves `pkg/artifact/repository` to a simulation shard's runner, and the web job runs every check and test of web/ and vscode/. A job on main that fails still saves its Go cache (`.github/actions/save-go`), or pull requests would compile everything until it passes. The protocol models (`spec.yaml`) run only when spec/ or their tools change, in parts on several runners. The deterministic simulation runs on pull requests (affected tests only) and nightly on main, not on every branch push. The nightly run on main runs everything. The reproducible-build comparison is not part of CI; it runs in the release workflow and its dry run. Linux jobs install Ubuntu packages through `.github/actions/apt-packages`, from GHCR bundles per runner image that `toolchain.yaml` publishes and attests from main (the files the packages install, unpacked over / in about a second) (the Ubuntu archive only when there is none), and the release pulls the `tools/release-linux` image the same way; the protocol model job takes Quint, Apalache, Tamarin and Maude from an attested bundle of `.github/actions/spec-tools` (pinned in its `tools.env`), and the jobs that run compose pull the zot and RustFS images from copies under `ghcr.io/enbu-net/mirror` by the digest the compose file pins (`.github/actions/images`). A job never installs from a package manager or download site at run time (`tools/workflowlint/external_test.go`): pin the tool, have `toolchain.yaml` copy it to GHCR, and keep the upstream download only as the fallback for a pull request that changes the pin. Closing or merging a pull request cancels its runs through the concurrency groups: the `closed` event starts a run in the same group whose jobs all skip, so GitHub cancels the others without waiting for a runner.
- After changing code, always run `task all/build`, `task all/test`, and `task all/check`.
- When a Linear task is provided, use a branch name like `feat/enbu-01`.
- Manage local issues and architecture decisions with Kotowari in `.kotowari/`.
- Record design decisions as Kotowari ADRs, not Design Docs or Pages. Do not recreate `docs/design/`. ADR numbers cited below (ADR-12 to ADR-25) live in the local Kotowari workspace; the summary here is what a clone of the repository can rely on.
- Keep `.kotowari/` local and out of Git. Use `kotowari check` after editing workspace files directly.
- The Local storage backend (`local://`) is a test fixture: `local://` is accepted only by builds with `-tags fixture` (`app/storage_local.go`). `task` targets and CI pass the tag; add it to direct `go test` runs of tests that resolve a `local://` URL. Never expose `local://` in user docs or release builds. Do not tag-gate code in dependency packages: tobari drops custom-tagged files of dependencies in the unit coverage run.
- web/ code is split three ways: pure modules (`features/**/*.ts`, `components/**/*.ts`: state as reducers and derivations, unit and fast-check property tests, no React, backend or host, which lint enforces), hooks (`use-*.ts`, the only files that may declare a `use…` function (`enbu/hook-in-hook-file`): reads through `lib/use-query.ts`, which lets only the newest read land, actions through `lib/use-action.ts`, settings through `lib/use-settings.ts`, the host and its links through `lib/use-host.ts`) and views (`*.tsx`, which render what hooks give them and may import neither the backend nor `lib/platform` or `lib/host`). Lint warnings fail `task gui/check` and `task vscode/check`; no file uses React's Effects (`useEffect`, `useLayoutEffect`, `useInsertionEffect`; `enbu/no-effect`, without exceptions): derive state during render, act in event handlers, reach the DOM through callback refs, and connect to anything outside React (the backend, timers, window events) through an external store read with `useSyncExternalStore`, which starts its work when subscribed and stops when the last subscriber leaves (`lib/use-query.ts`, `features/auth/login-flow.ts`, `lib/auth-refresh.ts`). web/ and vscode/ allow no `any`, written or inferred (`typescript/no-unsafe-*`, `no-unsafe-type-assertion` included): a value from JSON, the DOM, the host or enbu is narrowed with a type guard (`web/src/lib/guards.ts`), and the few casts left carry an `oxlint-disable-next-line` with the reason. TypeScript runs with `noUncheckedIndexedAccess`, `exactOptionalPropertyTypes`, `noImplicitOverride` and `noImplicitReturns`, and lint also refuses `!` non-null assertions, conditions the types already decide, `==`, non-exhaustive switches and promises passed where nothing awaits them; tests read a list item or a must-exist element through `nth` and `defined` (`web/src/test/must.ts`).
- The web/ UI follows Modern Web Guidance (GoogleChrome/modern-web-guidance). Its browsers are the desktop webviews (WebView2, WKWebView, WebKitGTK) and VS Code's Chromium, so a feature Safari lacks needs a fallback. Modals are `components/modal-dialog.tsx` (native `<dialog>` with `showModal()`), menus are popovers, Enter submits through a `<form>` (an IME's confirming Enter does not), text sizes are rem, and index.html loads nothing from another origin. `task gui/check` enforces part of this with the scanner's `legacy-scan` (`web/scripts/legacy-scan.mjs`) and the `enbu/prefer-native-element` and `enbu/no-px-font-size` lint rules; `task gui/test` runs `web/src/index-html.test.ts` for the rest.

## Commands

```bash
task all/build          # Build CLI, GUI and the VS Code extension
task all/test           # All tests
task all/check          # Format and lint all code
task cli/build          # Build CLI
task cli/test           # All CLI tests
task cli/test/unit      # Unit tests (cli/test/unit/packages, plus simulation/test/race with SHARD=i SHARDS=n splits; SKIP leaves packages out)
task cli/test/scenario  # Scenario tests
task perf/test          # Grow one workspace to ENBU_PERF_MEMBERS devices (100; CI: 100 per PR, 1000 nightly) and measure each operation (test/perf/README.md)
task perf/growth        # Admit devices one by one through an OCI registry behind a modeled network; fails when requests or round trips grow with history (12; CI: 12 per PR, 60 nightly)
task cli/check          # Format and lint CLI code
task spec/test          # Typecheck the Quint protocol model (spec/) and run its examples; needs quint
task spec/bmc MODULE=artifact_epoch LENGTH=7  # Check a Quint model with Apalache
task spec/simulate      # Explore all four Artifact models
task spec/tamarin       # Prove the symbolic enrollment and key wrapping lemmas
task next/audit         # Named scenarios and desktop screens of the next client (pkg/next, cmd/enbu-next) against its regression ledger
task next/properties    # Property tests of pkg/next: CHECKS trials for each of SEEDS (66,000 by default)
task next/model         # Runtime models of the next client (spec/next/runtime): examples, simulation, reachability probes and broken variants
task next/bmc           # The same models with Apalache up to a bounded depth
task simulation/smoke   # Deterministic regressions
task simulation/test    # Exploration and strict replays
task gui/build          # Build GUI desktop app (desktop/wails/build/bin)
task gui/run            # Run the desktop app against the Vite dev server
task gui/bindings       # Regenerate web/src/bindings after changing desktop.Service or its types
task gui/test           # GUI tests
task gui/check          # Format and lint GUI code (jsx-a11y included), fail on stale bindings, then run gui/a11y (CI: gui/check/bindings and gui/check/web in separate jobs)
task gui/a11y           # WCAG 2.2 AA check of the browser preview with axe-core in Chromium (light/dark, en/ja, narrow); runs `playwright install chromium` first unless ENBU_A11Y_CHROMIUM names an installed Chromium
task gui/bombadil       # Property-based exploration of the browser preview with Bombadil (web/bombadil/spec.ts) for ENBU_BOMBADIL_TIME_LIMIT (1m; CI: 1m per PR, 10m nightly); a failure leaves web/bombadil-trace.bin for `bombadil browser inspect`. Linux and macOS arm64 only
task vscode/build       # Build the VS Code extension (vscode/dist, vscode/media)
task vscode/package     # Package the extension with this machine's enbu (vscode/enbu-vscode.vsix)
task vscode/test        # VS Code extension tests
task vscode/check       # Format and lint VS Code extension code
task release/build VERSION=vX.Y.Z  # Build the reproducible release assets of a tag on HEAD for this platform into dist/
task release/verify PUBLISHED=DIR  # Compare published assets with the ones release/build just built
```

The desktop app uses Wails v3. On Linux it builds against GTK 4 and WebKitGTK 6.0 (`libgtk-4-dev libwebkitgtk-6.0-dev`), which every Go build of `./...` needs. The `wails3` CLI is pinned in `tools/wails3/go.mod`, apart from the main module.

## Releasing

Cut releases from the GitHub web UI: Actions > Release > Run workflow on `main`, then pick `patch`, `minor` or `major`. The workflow tags HEAD of `main` with the next version (svu), builds, signs, attests and publishes the release, and dispatches the homebrew-tap update. If a run fails after tagging, run it again: it reuses the unreleased tag on HEAD instead of bumping. Edit the release notes on the release page afterwards if needed. Check "Dry run" to build and compare every asset without tagging, signing or publishing; it runs on any branch.

Every release asset must stay bit-for-bit reproducible (docs/reproducible-builds.md; a `.dmg` by its contents): `task release/build` is the only build definition, the release refuses to publish unless a second, cache-free build of each platform matches (`task release/verify`), and a dry run of the release workflow runs the same comparison without tagging, signing or publishing: run one before a release, and on a branch that changes how assets are built. Never let the clock, the checkout path, the build user or the runner's toolchain reach those bytes: take times from `SOURCE_DATE_EPOCH`, write archives with `tools/reproarchive`, build the Linux desktop app only in `tools/release-linux`, keep the Xcode pinned (`XCODE_VERSION`), and pin every tool version.

## Architecture

```
main.go                  → version injection, signal handling, delegates to cli/
cli/                     → auth, init, identity, doctor, member, status, add, push, pull, checkout, sync, rm, run, resolve, retry, recover, export, control, history and completion
desktop/                 → desktop.Service, free of Wails: every exported method is a frontend operation, returning app result types directly, and the shell hands it the picker, browser, events and updater through desktop.Attach; desktop/wails is the Wails v3 app that binds it (macOS/Windows metadata in packaging/); desktop/rpc serves the same methods, found by reflection, as JSON-RPC over stdio (hidden `enbu rpc --stdio`) for editor extensions
vscode/                  → VS Code extension: shows the web/ UI (built with `build:vscode`) in a webview and relays its calls to `enbu rpc --stdio`; local and WSL, trusted workspaces only
web/                     → React frontend of the desktop app (and the browser preview and the VS Code extension): routes/ picks the screen, features/ holds each screen, lib/backend.ts is the only door to the backend (the generated bindings, by their Go method names, or the preview mock); UI strings are Paraglide JS messages in web/messages/{en,ja}.json (`m.<key>()` from the generated, Git-ignored src/paraglide), with error messages as `error_<code>`; colors only through the semantic tokens in web/panda.config.ts, each with a `_light` and a `_dark` value that meets WCAG 2.2 AA contrast for the pairs listed in lib/contrast.test.ts (add a pair when a token goes on a new background), which lib/theme.ts switches with the `.dark` class on `<html>` (light, dark, or system: the OS, or the editor's theme in VS Code)
app/                     → application layer (use-cases)
pkg/config/              → descriptor discovery, per-device approvals and data directories
pkg/storage/             → immutable content-addressed objects and the Store contract. OCI, S3 and the local fixture implement it.
pkg/artifact/            → pure decisions on register transitions, causal dependencies, checkpoints, recovery and merge views
pkg/artifact/repository/ → signed Control and Commit records, epoch keys, staged publication, verification, replica and retention over Store
pkg/artifact/nextwire/   → records of the next protocol (spec/next): deterministic CBOR codecs, IDs and single signatures; not used by the product yet
pkg/artifact/nexttrust/  → pure checks of the next protocol: Root, Grant and Anchor chains, handover, coverage and replay; not used by the product yet
pkg/artifact/next{repo,pinlocal,issuancelocal,fixtureoci}/, internal/nextcandidate/ and nexttrust/candidate_* → experiments that author, publish to a loopback registry and read back next-protocol records; not used by the product, not a design commitment
pkg/next/, cmd/enbu-next/ → experimental single-owner file sharing client (format 5, spec/next/runtime): its own storage prefix, CLI and Wails app, no migration from or to workspaces. It does not implement spec/next's Root, Grant and key tree. Not part of a release
pkg/merge/               → line-based three-way merge
pkg/policy/              → Rego access policy (OPA): fixed actions, roles declared by the policy, deterministic evaluation, the embedded default policy (default.rego)
pkg/identity/            → device Identity: hardware P-256 (TPM / Secure Enclave) or a software key in the OS keyring, plus the signing key
pkg/signing/             → composite signing keys (ML-DSA-87 + P-256 / Ed25519, both halves must verify), canonical signatures, DeviceID derivation (SHA-384)
pkg/age/                 → encrypt/decrypt with age (hybrid ML-KEM-768 recipients, plus classical X25519 / P-256 tagged recipients)
pkg/keystore/            → OS keyring access; on Linux each use first checks the Secret Service over D-Bus (a missing one gives `identity_unavailable`, a locked one `keyring_locked`) so go-keyring never waits on an unlock prompt
pkg/winbridge/          → inside WSL, hands Identity and GitHub credential operations to the Windows enbu.exe (hidden `enbu identity bridge --stdio`, versioned JSON over stdio, no paths cross); WSL never uses the Linux keystore
pkg/dotenv/              → .env parsing and rendering
pkg/runenv/              → what `enbu run` hands a command (pure): which variables pass (loader variables only with --allow), how they merge into its environment, and the masker that conceals values in its output
pkg/environment/         → portable working-copy path checks and dotenv input limit for run
pkg/auth/                → GitHub Device Flow and OS-user credential store, TPM ECDH on Linux and Windows with keyring fallback, Keychain on macOS, Windows via winbridge on WSL
pkg/provider/git/        → finds the repository root and origin remote from .git files (never runs git)
pkg/provider/github/     → GitHub API client (the signed-in user)
pkg/secretmem/           → runs code that handles key material (age wrapping, sealing, signing) through runtime/secret, so its temporaries are erased; Taskfile.yaml (its release container build included) and CI build with GOEXPERIMENT=runtimesecret, and other builds only call the code; Go erases only on linux/amd64 and linux/arm64, so macOS and Windows assets get no erasure
pkg/process/             → hardens the process: not dumpable on Linux, PT_DENY_ATTACH on macOS, a DACL that keeps other same-user processes out of its memory on Windows; a failure is a warning
pkg/fsutil/              → atomic file replacement (WriteFileAtomic) and a rename that retries transient Windows failures
pkg/clock/               → injectable clock for timeouts and timestamps
pkg/apperr/              → application error type, codes, and normalization helpers
pkg/wininstall/          → the Windows app installing itself for one user: folder, Start menu shortcut, Settings > Apps entry, uninstall
pkg/selfupdate/          → desktop app updates: who updates an installation (Detect), the newest GitHub release, Sigstore verification of checksums.txt, replacing the binary or .app, relaunch
spec/                    → Artifact CDDL, Quint register, epoch, lifecycle and replica models and Tamarin enrollment model (see spec/README.md)
test/                    → scenario tests (build tag: scenario); test/simulation the deterministic simulation; test/perf performance at scale
```

## Key design decisions

- The v1 Artifact format is a breaking change. The project descriptor contains only the storage URL, workspace ID, scope ID and genesis digest. Do not introduce parallel readers or a command group for earlier workspaces.
- `cmd/enbu-next` is a trial outside the product path, so the product's frontend and error conventions do not apply to it: its UI is plain JavaScript in Japanese (`cmd/enbu-next/ui`), and its errors are its own JSON codes instead of `AppError` and `DisplayError`. It still shares Identity, signing and encryption with the product, and WSL keys stay in Windows. Before it becomes the product it moves to `app/`, `desktop/` and `web/`.
- A name locates data. Verify signatures, authority, object digests, parent dependencies and accepted device state before using it. S3 uses flat immutable objects. OCI tags only Control and Commit roots and locates dependencies through manifests.
- The application owns local transactions. One generation check and device lock protect a pin with accepted proofs, an encrypted replica and encrypted working-copy metadata. Paths, file digests and observed versions belong to one checkout. A retry acknowledges only the checkout that staged the edit.
- Each edit names the Artifact versions it observed. Independent edits may produce a merged read view. Conflicts require a reviewed choice. Preserve interrupted publications in the outbox and offer recovery for work outside an epoch cut.
- Membership changes rotate epoch keys and carry live candidates forward. Older epochs need explicit history access. Only the repository retention operation may delete inventoried objects, after checking current authority and references.
- The protocol, limitations and verification coverage are described in spec/artifact.md and spec/README.md.
- Identities prefer hardware: P-256 in TPM 2.0 / Secure Enclave, encrypted to with age tagged recipients; without hardware, a software key in the OS keyring. Hardware that exists but this user may not open (a TPM outside the `tss` group) is an error, not a fallback. There is no file-based or plaintext Identity backend and no SSH key support. Inside WSL the keys live in Windows through `pkg/winbridge`, and a missing enbu.exe is an error, not a fallback
- Every identity is one key set per device and workspace (`identity.Device`: age identity plus signing key), hybrid ML-KEM-768 + X25519 (keyring) or ML-KEM-768 + P-256 (hardware, ML-KEM and ML-DSA-87 seeds sealed to the hardware ECDH key). There are no classical-only identities, no key-update requests and no Windows Hello gate; a lost or outdated key is replaced by a new identity an admin approves
- CLI, desktop and VS Code use the same application operations. The GUI supports setup, enrollment, file operations, conflict resolution and recovery. Neither frontend initializes Git or creates a GitHub repository.
- The desktop app updates itself only when it runs from a release asset in a place the user may write (`selfupdate.Detect`): unpacked from the archive, or on Windows the release executable, which installs itself per user (`pkg/wininstall`) when run as a download; Homebrew, .deb/.rpm and read-only installs get instructions, VS Code updates its extension, and development builds never update. An update installs only after `checksums.txt` verifies against the Sigstore signature of `release-build.yaml` in this repository (keyless, trusted root over TUF) and the archive matches its checksum
- The GUI's own settings (theme, font size, clipboard clearing) are one JSON object in localStorage per host (`web/src/lib/settings.ts`); the settings screen edits it as a form or as JSON. The language stays with Paraglide
- GitHub account storage is independent of Workspace Identity. `ENBU_AUTH_BACKEND=auto|hardware|keyring` controls persistence. `GITHUB_TOKEN` overrides saved accounts. TPM account data is encrypted under a dedicated TPM-generated ECDH key, shared across the OS user's data directories, and updated under a process lock. Active selection stays per data directory. Use `enbu auth reset --yes` to recover an unreadable store. See [docs/identity.md](docs/identity.md#github-credential-store).
- No bot/CI decryption — keys are replaced only on a person's device, when they change access or write

## Error handling

- Functions continue to return the standard `error` interface. `AppError` is a concrete implementation, not a separate return type.
- Every error leaving an exported `app` operation must be normalized to `AppError`. Unclassified errors use the `internal` code.
- Internal packages may return ordinary errors and add context with `%w`. Preserve the cause chain for `errors.Is` and `errors.As`.
- Assign a specific error code only when callers need to change behavior, such as retrying, selecting an exit code, translating a GUI message, or changing screens.
- Never inspect `err.Error()` to control behavior.
- Desktop UI error state and error component props must use `DisplayError`; never render `err.message`, `String(err)`, an HTTP response body, or an `AppError` payload message directly.
- Convert unknown frontend and backend failures with `toDisplayError`. Unknown or invalid codes must display the localized `internal` message; detailed causes belong only in logs.
- Access the generated Wails bindings (`web/src/bindings`, committed) only through `web/src/lib/backend.ts`, and the Wails runtime only through `web/src/lib/platform.ts` (in VS Code it routes the bindings' calls to the extension host). Every exported `desktop.Service` method that returns an error must return it through `withRepo`, `withRepoResult`, `publicError` or `publicInto` (apperrlint checks it), so it fails with a `desktop.Error`: the AppError payload, never an internal cause. The Wails app and desktop/rpc send `desktop.ErrorPayload`.
