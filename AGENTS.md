# AGENTS.md

This file provides guidance to Agent tool when working with code in this repository.

## What is enbu

Keyless `.env` management. Encrypts secrets with age for each member's device key and stores only signed ciphertext in a storage the team chooses: any OCI registry (GHCR included) or an S3 bucket prefix. No shared master key: each device has its own age recipient and a separate signing key, and the member list is a signed Control rooted in `enbu.toml`. GitHub sign-in (Device Flow) is used only to reach GHCR.

## Notes

- After writing code, always write tests for the relevant areas.
- Force-pushes are prohibited.
- CI runs on pull requests only, plus one nightly run on main; merges do not run it again. `scripts/ci_changes.py` skips the build and test jobs for docs-only pull requests. The reproducible-build comparison is not part of CI; it runs in the release workflow and its dry run. Closing or merging a pull request cancels its runs through the concurrency groups: the `closed` event starts a run in the same group whose jobs all skip, so GitHub cancels the others without waiting for a runner.
- After changing code, always run `task all/build`, `task all/test`, and `task all/check`.
- When a Linear task is provided, use a branch name like `feat/enbu-01`.
- Manage local issues and architecture decisions with Kotowari in `.kotowari/`.
- Record design decisions as Kotowari ADRs, not Design Docs or Pages. Do not recreate `docs/design/`. ADR numbers cited below (ADR-12 to ADR-25) live in the local Kotowari workspace; the summary here is what a clone of the repository can rely on.
- Keep `.kotowari/` local and out of Git. Use `kotowari check` after editing workspace files directly.
- The Local storage backend (`local://`) is a test fixture: `local://` is accepted only by builds with `-tags fixture` (`app/storage_local.go`). `task` targets and CI pass the tag; add it to direct `go test` runs of tests that resolve a `local://` URL. Never expose `local://` in user docs or release builds. Do not tag-gate code in dependency packages: tobari drops custom-tagged files of dependencies in the unit coverage run.
- The web/ UI follows Modern Web Guidance (GoogleChrome/modern-web-guidance). Its browsers are the desktop webviews (WebView2, WKWebView, WebKitGTK) and VS Code's Chromium, so a feature Safari lacks needs a fallback. Modals are `components/modal-dialog.tsx` (native `<dialog>` with `showModal()`), menus are popovers, Enter submits through a `<form>` (an IME's confirming Enter does not), text sizes are rem, and index.html loads nothing from another origin. `task gui/check` enforces part of this with the scanner's `legacy-scan` (`web/scripts/legacy-scan.mjs`) and the `enbu/prefer-native-element` and `enbu/no-px-font-size` lint rules; `task gui/test` runs `web/src/index-html.test.ts` for the rest.

## Commands

```bash
task all/build          # Build CLI, GUI and the VS Code extension
task all/test           # All tests
task all/check          # Format and lint all code
task cli/build          # Build CLI
task cli/test           # All CLI tests
task cli/test/unit      # Unit tests
task cli/test/scenario  # Scenario tests
task cli/check          # Format and lint CLI code
task gui/build          # Build GUI desktop app (desktop/wails/build/bin)
task gui/run            # Run the desktop app against the Vite dev server
task gui/bindings       # Regenerate web/src/bindings after changing desktop.Service or its types
task gui/test           # GUI tests
task gui/check          # Format and lint GUI code (jsx-a11y included), fail on stale bindings, then run gui/a11y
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
cli/                     → cobra commands: auth, init, identity, doctor, member, switch, status, add, push, pull, rm, run, sync, resolve, history, completion
desktop/                 → desktop.Service, free of Wails: every exported method is a frontend operation, returning app result types directly, and the shell hands it the picker, browser, events and updater through desktop.Attach; desktop/wails is the Wails v3 app that binds it (macOS/Windows metadata in packaging/); desktop/rpc serves the same methods, found by reflection, as JSON-RPC over stdio (hidden `enbu rpc --stdio`) for editor extensions
vscode/                  → VS Code extension: shows the web/ UI (built with `build:vscode`) in a webview and relays its calls to `enbu rpc --stdio`; local and WSL, trusted workspaces only
web/                     → React frontend of the desktop app (and the browser preview and the VS Code extension): routes/ picks the screen, features/ holds each screen, lib/backend.ts is the only door to the backend (the generated bindings, by their Go method names, or the preview mock); UI strings are Paraglide JS messages in web/messages/{en,ja}.json (`m.<key>()` from the generated, Git-ignored src/paraglide), with error messages as `error_<code>`; colors only through the semantic tokens in web/panda.config.ts, each with a `_light` and a `_dark` value that meets WCAG 2.2 AA contrast for the pairs listed in lib/contrast.test.ts (add a pair when a token goes on a new background), which lib/theme.ts switches with the `.dark` class on `<html>` (light, dark, or system: the OS, or the editor's theme in VS Code)
app/                     → application layer (use-cases)
pkg/config/              → enbu.toml (shared), per-user local state, XDG data dir
pkg/storage/             → untrusted Storage: OCI (oras-go) and S3 backends, Local test fixture
pkg/wsp/                 → workspace security protocol: signed Control DAG, SignedState DAG, join requests, local checkpoints
pkg/merge/               → 3-way merge of concurrent revisions, conflicts
pkg/policy/              → Rego access policy (OPA): fixed actions, roles declared by the policy, deterministic evaluation, the embedded default policy (default.rego)
pkg/identity/            → device Identity: hardware P-256 (TPM / Secure Enclave) or a software key in the OS keyring, plus the signing key
pkg/signing/             → signing keys (P-256 / Ed25519), canonical signatures, DeviceID derivation
pkg/age/                 → encrypt/decrypt with age (hybrid ML-KEM-768 recipients, plus classical X25519 / P-256 tagged recipients)
pkg/keystore/            → OS keyring access; on Linux each use first checks the Secret Service over D-Bus (a missing one gives `identity_unavailable`, a locked one `keyring_locked`) so go-keyring never waits on an unlock prompt
pkg/winbridge/          → inside WSL, hands Identity and GitHub credential operations to the Windows enbu.exe (hidden `enbu identity bridge --stdio`, versioned JSON over stdio, no paths cross); WSL never uses the Linux keystore
pkg/dotenv/              → .env parsing and rendering
pkg/auth/                → GitHub Device Flow and OS-user credential store, TPM ECDH on Linux and Windows with keyring fallback, Keychain on macOS, Windows via winbridge on WSL
pkg/provider/git/        → finds the repository root and origin remote from .git files (never runs git)
pkg/provider/github/     → GitHub API client (the signed-in user)
pkg/process/             → hardens the process (no core dumps or ptrace on Linux)
pkg/fsutil/              → atomic file replacement (WriteFileAtomic) and a rename that retries transient Windows failures
pkg/clock/               → injectable clock for timeouts and timestamps
pkg/apperr/              → application error type, codes, and normalization helpers
pkg/selfupdate/          → desktop app updates: who updates an installation (Detect), the newest GitHub release, Sigstore verification of checksums.txt, replacing the binary or .app, relaunch
test/                    → scenario tests (build tag: scenario)
```

## Key design decisions

- Storage never overwrites: every update is an immutable revision (one OCI manifest holding the SignedState and the ciphertext) under a unique content-derived name `s-{scope}-{digest}` in the storage location `enbu.toml` names (Control `c-{digest}`, join request `r-{digest}`; see docs/storage.md). OCI has no atomic conditional update, so concurrent writers publish side by side instead of racing for one tag (ADR-12)
- Storage is untrusted: a ref is a locator, signatures are the authority. Storage write access must never grant membership or the right to publish secret state
- Members are the principals of the signed Control DAG, rooted at the `control_genesis` digest in `enbu.toml`. The age recipient set comes only from the verified Control. Besides the principals, a Control lists role bindings (device, role, optional environment), the environments the policy decides about (resource and labels; the app registers an environment the first time a Control change names it, such as its first compaction), and the policy (a Rego module; genesis: `policy.DefaultSource()`, founder `admin` + `member`). A child Control is valid only when its parent's policy allows the actions its diff needs (`wsp.requiredActions`: approve, remove, rename, role assign/unassign, env create/configure/purge, history compact, policy change), signed by its author; the result must still evaluate and leave someone allowed `policy.change`, and `policy.CheckWidening` holds. A mutation that changes nothing publishes nothing. Two changes at once fork the DAG; the next enbu operation of a device the policy of every head lets change the policy publishes the 3-way merge of the heads against their common ancestor (`wsp.Merge`: additions from every branch are kept, a removal wins, a branch with a Control whose author another head removed or stripped of a base role is discarded, the policy is the base's unless the branches that changed it agree; if that would let a device read an environment no head lets it read, or every branch is discarded, only what every head keeps remains); verifiers require a resolution to list exactly that merge, and every other device stops with `control_forked` until then. In the default policy admin manages devices, roles and the policy and gives no data access by itself
- Each device pins, in one `trust.json` beside the checkpoints (replaced atomically), the first `control_genesis` it verified per workspace ID and the first workspace per enbu.toml path (TOFU). A different root in `enbu.toml` stops every operation with `trust_root_changed` until `enbu init --accept-new-genesis`; a pinned device refuses to found a pinned workspace again, while founding a new workspace moves the repository pin. `enbu.toml` names a new genesis only after its publish returned; a founding retry adopts a genesis of this workspace in storage that this device's signing key signed (a lost reply), and refuses storage holding anyone else's (ADR-27)
- Each revision is a SignedState naming its `Parents` and the ciphertext; readers verify author and signature, set aside heads from non-members, and check the local checkpoint (the heads already accepted) before decrypting. Concurrent heads are merged 3-way (`pkg/merge`); a key changed differently stops reads and writes until `enbu resolve` (ADR-13). The signing key is separate from the encryption key and never stored in Storage
- New devices publish a self-signed join request `r-{digest}` (no authority); an admin approves it from a list after comparing the fingerprint out of band (`enbu member approve`). Approving or removing a member re-encrypts every environment
- `enbu.toml` holds only `version`, `workspace_id`, `control_genesis` and `storage`, one URL whose query carries backend options (`region`, `endpoint`, `path_style`, `plain_http`; `app/storage_url.go`). `enbu switch` manages environments (create, switch, delete, rename). Each environment is a resource `secrets/{random id}` whose name lives in its own encrypted SignedState under the reserved key `enbu:name` (`enbu:deleted` marks a deletion); dotenv keys cannot contain `:`, and `withoutMeta` strips them wherever secrets are shown. The catalog (`app/catalog.go`) finds environments from the checkpoint's resources plus `store.Scopes`, skips scopes no current member wrote, and keeps a resource this device accepted listed under its last known name (`*.names.json` beside the checkpoints) so storage hiding it reads as `rollback`. Two environments with one name are both suffixed with their id, so nobody can take a name over. Until `secrets/default` has a revision the implicit `default` stands for it. Output files are derived: `.env` for `default`, `.env.NAME` otherwise. The environment a person switched to, and the previous one, live in the per-user local state in the data directory, keyed by `workspace_id`; without one it is `default`, else the first name
- An environment is a set of files (the `.env` as much as certificates, keys, config files), each under the reserved key `enbu:file:PATH` with its bytes in base64, so files are encrypted, merged, conflicted and restored like variables (`app/files.go`; up to 64 KiB each, 1 MiB and 256 files per environment). The variables are the lines of the environment's own `.env` (`config.DefaultOutput`): while heads merge, that file is laid out as one key per variable under a name-independent layout key (`app/variables.go` explode/implode), so a `.env` merges by variable and any other text file by line (`mergeFileContents`). The CLI has one set of operations for every file: `add PATH` starts sharing, `push` sends what changed here (a terminal confirms the list), `pull` saves, `rm PATH` stops sharing and keeps the copy here, `status` compares (synced, changed, outdated, diverged, new, missing, untracked, removed); `run` reads the `.env` (or `--file`). The GUI has the same file list and a button to send changes. The per-user local state keeps, per environment resource and path, the digest of what enbu last wrote or sent and the revisions that held it (`config.FileRecord`); `push` merges 3-way against that content (merging the heads again when a pull took several), sends nothing and fails with `file_conflict` when a file does not merge unless `--force`, and writes a merge back over the copy here only while it is unchanged (`app/push.go`). `cleanFilePath` refuses absolute paths, `..`, names Windows or macOS read as another name (trailing dot or space, 8.3 short names, reserved names, `:`, format characters) and protected places (`.git`, `.vscode`, `.idea`, `.github`, `.husky`, `.envrc`, `.gitignore`, `.gitattributes`, `.gitmodules`, `enbu.toml`); a pull checks every path again, because any member can write the key directly. A pull writes files through `os.Root`, refusing paths whose folders are symbolic links (checked before the write and again before the rename, not atomically against a local process swapping folders), as private non-executable files, and only at paths this device confirmed (`pull --yes`, a terminal prompt, or the GUI's save button); a file changed here or not written by enbu is never replaced without `--replace`, and a file the environment dropped is removed only while it still holds what enbu wrote (`app/files_write.go`)
- Recipients are shared across environments for now: there are no per-environment recipient lists yet. `pkg/policy` decides which device may take which fixed action (`env.read`, `role.assign`, ...) on which target, roles are whatever the policy declares, and every device must decide alike (allowlisted pure builtins only, `rego.v1`, failures are errors, never decisions; `testdata/default_decision.golden.json` pins the default policy's decision). Control changes and the app's admin checks go through it; `env.read`/`env.write` are not enforced yet. Whatever a policy says, a change that lets a device read an environment must be signed by a device that could already read it (`policy.CheckWidening`)
- `sync` command re-encrypts for all recipients and merges any concurrent heads; the app re-checks storage just before publishing and retries a few times if heads keep changing
- A rename only rewrites the name inside the environment, so it keeps history, and re-creating a name starts a new resource. Deleting writes a tombstone and keeps the secrets; `--purge` (admin) writes a cleared tombstone and compacts to it, so the Control lists the records that excuse the removal. Revisions are never trimmed automatically; an admin removes old ones with `enbu history compact --keep N`, which first publishes a compaction record and a Control that lists it, so other devices do not see a rollback (ADR-15; only records the Control head lists count, so a removed admin cannot excuse anything), and reclaims a whole environment with `enbu switch --delete NAME --purge` (GHCR deletes through the GitHub Packages API)
- The trust root is the `control_genesis` digest in `enbu.toml`. The GUI does not edit `enbu.toml`; storage moves only through `ChangeStorage` (`enbu storage migrate`)
- Identities prefer hardware: P-256 in TPM 2.0 / Secure Enclave, encrypted to with age tagged recipients; without hardware, a software key in the OS keyring. Hardware that exists but this user may not open (a TPM outside the `tss` group) is an error, not a fallback. There is no file-based or plaintext Identity backend and no SSH key support. Inside WSL the keys live in Windows through `pkg/winbridge`, and a missing enbu.exe is an error, not a fallback
- Every identity is one key set per device and workspace (`identity.Device`: age identity plus signing key), hybrid ML-KEM-768 + X25519 (keyring) or ML-KEM-768 + P-256 (hardware, ML-KEM seed sealed by the TPM). There are no classical-only identities, no key-update requests and no Windows Hello gate; a lost or outdated key is replaced by a new identity an admin approves
- Frontends: the CLI has every operation, and the GUI (desktop app and VS Code extension) offers the same workspace operations, founding a workspace included (it suggests the same GHCR storage `enbu init` defaults to). `run`, `completion`, `rpc` and history compaction stay CLI only. Neither frontend runs `git init` or creates GitHub repositories; the GUI shows the commands instead
- The desktop app updates itself only when it was unpacked from a release archive into a place the user may write (`selfupdate.Detect`); Homebrew, .deb/.rpm and read-only installs get instructions, VS Code updates its extension, and development builds never update. An update installs only after `checksums.txt` verifies against the Sigstore signature of `release-build.yaml` in this repository (keyless, trusted root over TUF) and the archive matches its checksum
- The GUI's own settings (theme, font size, clipboard clearing) are one JSON object in localStorage per host (`web/src/lib/settings.ts`); the settings screen edits it as a form or as JSON. The language stays with Paraglide
- GitHub account storage is independent of Workspace Identity. `ENBU_AUTH_BACKEND=auto|hardware|keyring` controls persistence. `GITHUB_TOKEN` overrides saved accounts. TPM account data is encrypted under a dedicated TPM-generated ECDH key, shared across the OS user's data directories, and updated under a process lock. Active selection stays per data directory. Use `enbu auth migrate` to import legacy keyring accounts, and `enbu auth reset --yes` to recover an unreadable store. See [docs/identity.md](docs/identity.md#github-credential-store).
- No bot/CI decryption — re-encryption requires a human to run `enbu sync`

## Error handling

- Functions continue to return the standard `error` interface. `AppError` is a concrete implementation, not a separate return type.
- Every error leaving an exported `app` operation must be normalized to `AppError`. Unclassified errors use the `internal` code.
- Internal packages may return ordinary errors and add context with `%w`. Preserve the cause chain for `errors.Is` and `errors.As`.
- Assign a specific error code only when callers need to change behavior, such as retrying, selecting an exit code, translating a GUI message, or changing screens.
- Never inspect `err.Error()` to control behavior.
- Desktop UI error state and error component props must use `DisplayError`; never render `err.message`, `String(err)`, an HTTP response body, or an `AppError` payload message directly.
- Convert unknown frontend and backend failures with `toDisplayError`. Unknown or invalid codes must display the localized `internal` message; detailed causes belong only in logs.
- Access the generated Wails bindings (`web/src/bindings`, committed) only through `web/src/lib/backend.ts`, and the Wails runtime only through `web/src/lib/platform.ts` (in VS Code it routes the bindings' calls to the extension host). Every exported `desktop.Service` method that returns an error must return it through `withRepo`, `withRepoResult`, `publicError` or `publicInto` (apperrlint checks it), so it fails with a `desktop.Error`: the AppError payload, never an internal cause. The Wails app and desktop/rpc send `desktop.ErrorPayload`.
