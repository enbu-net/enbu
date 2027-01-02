# 💃 enbu

[Guide to the next desktop app and JSON CLI](cmd/enbu-next/README.md) (Japanese). The experimental client uses a separate storage location.

[日本語](README.ja.md)

Share encrypted files through an OCI registry or S3. Every device has a
signing key and an age identity. An administrator approves each device.
The CLI, desktop app and VS Code extension use the same repository.

**Breaking change within v1.** Use a fresh storage location and a new
`enbu.artifact.json`. Earlier repository formats have no compatibility
reader or automatic migration. Keep access to your original client and
data until you have verified the files in the new workspace.

## Install

```bash
go install github.com/enbu-net/enbu@latest
```

Or download a binary from [Releases](https://github.com/enbu-net/enbu/releases). On Linux,
Releases also has packages that install shell completions; the desktop app's `.deb` and
`.rpm` add it to the app menu.

```bash
sudo apt install ./enbu_vX.Y.Z_linux_amd64.deb          # Debian, Ubuntu
sudo dnf install ./enbu_vX.Y.Z_linux_amd64.rpm          # Fedora, RHEL
sudo apk add --allow-untrusted ./enbu_vX.Y.Z_linux_amd64.apk  # Alpine
sudo pacman -U ./enbu_vX.Y.Z_linux_amd64.pkg.tar.zst    # Arch
sudo apt install ./enbu-desktop_vX.Y.Z_linux_amd64.deb  # Desktop app (GTK 4, WebKitGTK 6.0)
```

On Windows, download `enbu-desktop_vX.Y.Z_windows_amd64.exe` (or `_arm64`) from Releases,
run it and press Install: it installs itself for the current user only, without an
administrator, opens, and appears in the Start menu and under Settings > Apps, where it
uninstalls. Updates are not automatic: in the app, open Settings > About, check for an
update, install it and restart enbu.

**Switching from the Windows desktop ZIP?** The old in-app updater can't install the EXE. Close the ZIP app, then download the Windows desktop EXE for your PC (x64 or Arm64) from the [official Releases page](https://github.com/enbu-net/enbu/releases) and install it once. For later updates, use Settings > About. This does not apply to the CLI or VS Code extension.

Check a download before installing it: every release asset is signed and attested by the
release workflow, and every asset can be rebuilt bit for bit from the tag (a `.dmg` by
its contents). See
[docs/reproducible-builds.md](docs/reproducible-builds.md).

```bash
gh attestation verify enbu_vX.Y.Z_linux_amd64.tar.gz --repo enbu-net/enbu \
  --signer-workflow enbu-net/enbu/.github/workflows/release-build.yaml
```

## Start a workspace

### Desktop (no CLI or Git required)

1. In the desktop app, select **Open folder…** and choose the folder for the new workspace. To join an existing workspace instead, open the folder containing the `enbu.artifact.json` shared by your team.
2. If prompted, select **Connect with GitHub** and finish signing in. The app then suggests a GitHub Container Registry (GHCR) URL in **Storage**.
3. Check that the URL names a package reserved for this new workspace, then select **Create workspace**. You can edit **Storage** before creating it. In particular, folders with no usable GitHub origin and no ASCII letters or digits in their name can all be offered `oci://ghcr.io/OWNER/workspace-enbu`. Give separate workspaces different package names, such as `accounting-enbu` and `sales-enbu`.

### CLI

Build this checkout with `task cli/build` to try the format before release.
From the project root, choose one storage URL. For GHCR sign in first.

```bash
enbu auth login
enbu init oci://ghcr.io/OWNER/REPO-enbu
```

For another registry or for S3, see [Storage](docs/storage.md).

### Give teammates access (desktop or CLI)

Give teammates access to the storage location. Share the generated
`enbu.artifact.json` through a trusted channel such as a reviewed Git
commit. Keep plaintext files out of Git.

## Share files

```bash
enbu add .env --merge-mode dotenv
enbu add tls/cert.pem --merge-mode opaque
enbu status
enbu push
```

`add` tracks the path locally. `push` sends changed tracked files together.
Choose `dotenv` for key-wise merging, `text` for line merging or `opaque`
for bytes that must stay together. `rm PATH` stops sharing and leaves the
local copy. `pull` verifies remote changes and asks before adding new paths.
Review local edits before replacing files.

In a Git working tree, `pull` and `checkout` add ignore rules for the output
and staging files to the destination directory's `.gitignore` before writing
plaintext. Git still includes already tracked files and files added with
`git add -f`. Check `git status` and the staged diff before committing.

```bash
enbu pull
enbu run -- my-command
```

`run` reads the verified dotenv view. Use `--file PATH` to select another
dotenv file. Approvals belong to the device and file. Loader variables
(including Git commands and Lua startup settings), `ENBU_*` and `GITHUB_TOKEN`
require `--allow NAME` each time, even if approved previously. This filters
the shared file; it does not clear values inherited from the shell.

### Edit .env variables in Desktop or VS Code

Track an existing .env file with **Use .env key-by-key merging** enabled, then choose
**Edit .env variables**. Values are hidden until you show them. You can add, edit
and remove entries of files up to 64 KiB. **Save a local copy** writes the result
to a new private file beside the original, which Git ignores, and changes neither
the working file nor what **Send changes** sends. Compare the copy, apply it
yourself, and delete it afterwards: it holds plaintext values.

If the working file changes while you are editing, choose **Save a local copy**
first. If enbu detects a conflict, it keeps your draft and does not create a
copy. Choose **Compare with the current file**, decide what to keep for each
difference, then select **Update draft**. This step does not write a file.
If you want a copy of the updated draft, choose **Save a local copy** again.

For a remote-only file, **Save to this device** first. Files tracked as opaque
retain their existing mode and are not converted automatically.

Use a drive that supports hard links for copies. On exFAT or FAT32, move
the workspace to a supported drive before editing. The editor never falls back
to replacing a file. If a GitHub sign-in interrupts Desktop, reopen the file
under the same account in the same window. The home screen keeps up to eight
drafts in memory only. Leaving it or quitting discards them.

Desktop and VS Code keep drafts in memory only. For GitHub-backed storage, VS Code drops remembered drafts when it detects a different account or sign-out. Workspaces that do not use GitHub login are unaffected by account switches.

## Invite a device

The new device opens the project with the shared descriptor and runs

```bash
enbu member request > request.json
enbu identity show --json
```

Send the request file to an administrator. Requests issued by this version
expire 24 hours after creation. The request command prints a comparison code
and the time on stderr, so redirecting stdout still writes just the request.
The administrator can view this information with `enbu member inspect-request request.json`
or the GUI’s **Review request** button. Compare the code as a quick check and
always verify the full device ID over an independent channel. The administrator
uses that separately verified ID and runs

```bash
enbu member approve request.json DEVICE
```

The new member can now run `enbu pull`. Approval starts a new key epoch
with the current contents. Grant older history separately with
`enbu member grant-history DEVICE KEYS`. Use `enbu member remove DEVICE`
to exclude a device from future writes. Previously obtained data stays
with its readers.

## Resolve or recover edits

`enbu status` shows the file IDs, versions, pending publications and recovery
work. To list readable history for one file, run `enbu history list ID`. It
shows current candidates, retained archived edits and deletions, not file
contents. Each version is listed before the versions it replaced; edits have
no trusted timestamp, so concurrent edits keep a fixed Commit ID order, not a
time order. The `export` field tells you whether to use
`enbu export ID COMMIT` or add `--history`; a deletion has no export. Pruned or
inaccessible history is omitted, and export still verifies that the material
is available. Listing checks the retained original for each archived edit, so
long histories can require many metadata reads.

Independent edits can produce a merged view. When candidates disagree,
inspect each with `enbu export ID COMMIT`. Resolve only the set you reviewed.

```bash
enbu resolve ID PATH --base A --base B
enbu resolve ID --take A --base A --base B
```

The first command publishes your file. The second keeps one candidate,
including a deletion. Choose one. For an interrupted upload use
`enbu retry OUTBOX`. If a membership change closed the epoch, inspect
`enbu recover COMMIT --preview` before replaying the change with
`enbu recover COMMIT`.

For administration, retention and the wire format, see the
[protocol](spec/artifact.md). See also the [trust assumptions](docs/threat-model.md)
and [test guide](docs/testing.md).

## Identity storage

New workspace identities prefer TPM 2.0 on Linux and Windows, and Secure Enclave on macOS.
Hardware P-256 private keys stay on the device. Encryption uses age Tagged Recipients;
X25519 recipients can be included in the same encrypted file.

New identities are post-quantum hybrids, so ciphertext stored today stays safe against a
future quantum computer: ML-KEM-768 + X25519 (`age1pq1…`) in the OS keyring, and
ML-KEM-768 + P-256 (`age1tagpq1…`) on hardware. TPMs cannot run ML-KEM yet, so the
P-256 half stays in the TPM and the ML-KEM seed is sealed by the TPM (on macOS it is
encrypted to the Secure Enclave key). Every identity is a hybrid; classical-only keys
are not supported, so a device made by an older enbu creates a new identity that an
admin approves.

| OS | Hardware | Fallback for new identities |
|----|----------|-----------------------------|
| Linux | TPM 2.0 (`/dev/tpmrm0`) | Secret Service (GNOME Keyring / KWallet) |
| Windows | TPM 2.0 through TBS | Credential Manager |
| macOS (Apple silicon) | Secure Enclave | Keychain |
| WSL | Windows' TPM, through the Windows enbu.exe (see [WSL](#wsl)) | Windows' Credential Manager |

In `auto` mode the fallback is used when there is no usable hardware (none, or a TPM
that lacks a required command); set `ENBU_IDENTITY_BACKEND=hardware` to refuse it.
Hardware this user may not open is never replaced. On Linux, `/dev/tpmrm0`
belongs to the `tss` group on most distributions; a user outside it gets an error
rather than a software key, so a permission mistake never lowers the protection.
`sudo usermod -aG tss $USER`, then log in again, lets enbu use the TPM. To use the
OS keyring anyway, set `ENBU_IDENTITY_BACKEND=keyring`.

Without a TPM, Linux needs an unlocked Secret Service. enbu checks it over D-Bus
before every use and never waits for an unlock prompt: a locked keyring (for
example over SSH, where no prompt can appear) fails at once with
`keyring_locked`, and a device without one fails with `identity_unavailable`.
There is no file-based fallback. `enbu doctor` reports which case applies.

```bash
enbu doctor                  # No authentication or persistent key creation
enbu identity show           # Device name, fingerprint and where its keys are kept (--json adds the recipient)
export ENBU_IDENTITY_BACKEND=auto  # Default: hardware if available, otherwise keyring
# Other choices: hardware (required), keyring (software key in the OS keyring)
```

Fallback is allowed only when hardware is unavailable before creation begins.
Creation errors and saved-key load errors never silently replace the key.
Hardware identities have no private-key export API. TPM metadata contains encrypted
child blobs bound to the original TPM; Secure Enclave metadata contains the key wrapped
by the Secure Enclave, which only the same Mac can use. Secure Enclave keys require the
device to be unlocked and do not prompt for Touch ID on every use.
On macOS the Secure Enclave keys are not stored in the Keychain: the data-protection
Keychain needs a provisioning profile that a standalone executable cannot carry, so
the wrapped key is kept in the metadata instead and works with unsigned builds.
`doctor` checks that a key can be created and restored, without saving anything.
Secure Enclave identities created by earlier versions (a Keychain reference) are not
loaded; create the identity again.

Version 1 metadata is stored under `identities/` in enbu's local data directory.
Old identities are not migrated or loaded. Plaintext Identity storage is removed.
See [GitHub credentials](#github-credentials) for token storage and migration.

enbu keeps its files where each OS expects them. The data directory holds identity
metadata, encrypted replicas, workspace state and the desktop app's repository list;
it stays on this device (Local, not Roaming, on Windows), because the keys are bound
to it. Pulled files go only to the working copy you chose.

| | Linux and other Unix | macOS | Windows |
|---|---|---|---|
| Data | `$XDG_DATA_HOME/enbu` (`~/.local/share/enbu`) | `~/Library/Application Support/enbu` | `%LOCALAPPDATA%\enbu` |
| Desktop logs | `$XDG_STATE_HOME/enbu/logs` (`~/.local/state/enbu/logs`) | `~/Library/Logs/enbu` | `%LOCALAPPDATA%\enbu\logs` |
| Update downloads | `$XDG_CACHE_HOME/enbu/update` (`~/.cache/enbu/update`) | `~/Library/Caches/enbu/update` | `%LOCALAPPDATA%\enbu\update` |

The desktop app removes a log 30 days after its last write.

Each data directory is its own device. The desktop app runs once per data directory:
started with another absolute `XDG_DATA_HOME` (on every OS), it opens a second window beside the first, with
that directory's identity, for example to try a two-member workspace on one computer.

Identity E2E runs on Linux, Windows and macOS with a pinned test-only vTPM SDK and
local OCI HTTP fixture. Run `task identity/test/e2e` with an unlocked OS keyring.
The normal CLI excludes the software TPM transport. On a real TPM or Secure Enclave
device, run `ENBU_TEST_NATIVE_IDENTITY=1 go test -v ./pkg/identity` for native integration tests.
Hardware device validation is separate from the required GitHub-hosted E2E matrix.
How TPM keys are generated, and which tests check it, is in [docs/identity.md](docs/identity.md).
On a real Linux or Windows TPM, run the complete CLI lifecycle against local HTTP
fixtures with `ENBU_TEST_NATIVE_IDENTITY=1 go test -v -count=1 -timeout=5m -tags=identitye2e -run '^TestNativeTPMCLI$' ./test/identitye2e`.
This uses a production CLI build, temporary repository data and the host TPM,
covering init/add/pull/edit/push/history and Identity reload between CLI processes.

### GitHub credentials

Sign-in requests `write:packages`. Only [pruning GHCR history](docs/storage.md#retention)
requests deletion separately. Existing grants and externally supplied
`GITHUB_TOKEN` permissions are not changed by upgrading.

| Environment | Default storage | Fallback |
| --- | --- | --- |
| Linux | TPM 2.0 through `/dev/tpmrm0` | Secret Service |
| Windows | TPM 2.0 through TBS | Credential Manager |
| macOS | Keychain | |
| WSL | Windows TPM 2.0 | Windows Credential Manager |
| Headless / CI | TPM 2.0, when available | Supply `GITHUB_TOKEN` if there is no usable persistent backend |

`ENBU_AUTH_BACKEND=auto` is the default. It falls back to the OS keyring when
the TPM is absent or lacks required features. Access errors and errors opening
an existing TPM store stop the operation. `hardware` requires the TPM and
`keyring` explicitly selects the OS keyring. These settings control GitHub
credentials independently of `ENBU_IDENTITY_BACKEND`. `GITHUB_TOKEN` takes
precedence over saved accounts and stays in the caller's environment.

On a Linux server, enable TPM 2.0 and check that your user can open
`/dev/tpmrm0`. On systems that grant access through the `tss` group, run
`sudo usermod -aG tss "$USER"` and start a new login session. `enbu auth login`
prints a device code you can enter from another machine's browser. TPM-backed
GitHub credentials work without a graphical session, D-Bus, or Secret Service.

After a TPM clear, replacement, or loss of the credential file, try restoring
the original TPM and files. If recovery is impossible, run
`enbu auth reset --yes` and sign in again. This clears the GitHub accounts in the
selected credential store. A legacy OS keyring entry can remain after a TPM reset.
If the TPM has been removed and you want to use the OS keyring, choose it with
`ENBU_AUTH_BACKEND=keyring enbu auth reset --yes` before signing in again.
See [TPM credential architecture](docs/identity.md#github-credential-store).

### WSL

Inside WSL (1 or 2), enbu keeps no keys in Linux. It starts the Windows enbu.exe
once per command (`enbu.exe identity bridge --stdio`) and asks it only to create
keys, decrypt file keys, sign, and keep the GitHub token. The private keys and the
TPM stay in Windows, so WSL gets the same protection as Windows,
and Windows and every distribution are one device with one sign-in. Storage, git,
`.env` files and `enbu run` stay in WSL; no file path crosses over.

Install enbu on Windows too, the same version as in WSL. enbu finds `enbu.exe` on
the PATH that WSL adds from Windows, or at `ENBU_WINDOWS_EXE`. Without it, or with
interop turned off (`[interop] enabled=false` in `/etc/wsl.conf`), enbu stops with
`identity_unavailable` and says which; it never falls back to a Linux keyring.
The WSL process runs the device flow. Windows opens the browser and supplies
the credential store, including migration and reset. The VS Code extension
works the same way in a WSL window.

Set `ENBU_AUTH_BACKEND` and `ENBU_IDENTITY_BACKEND` on Windows. To forward an
override from WSL, include its name in `WSLENV`. Set `GITHUB_TOKEN` in the WSL
caller to bypass the Windows credential store for authentication. Any Linux user in the
distribution can start enbu.exe as the same Windows user, as with any Windows
program.
