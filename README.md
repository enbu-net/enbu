# 💃 enbu

An end-to-end encrypted `.env` manager with independent Identity and Storage backends.

## Why

Development requires sensitive information like API keys and database passwords, but existing approaches have problems:

- Slack/Discord/Email lack E2EE
    - Confusing characters like `1`, `I`, `l` and italic rendering cause copy-paste errors
    - Every change requires notifying everyone manually
    - Even if you encrypt: the delivery channel for the password or decryption key is often insecure
- Dedicated secret managers?
    - External services come with cost and operational overhead
        - AWS/Google Cloud/1Password require contracts and account management
        - Significant organizational burden in both cost and operations
- Just commit it to Git!
    - Ciphertext persists permanently in Git history
    - Future algorithm weaknesses could allow retroactive decryption

## Features

- **Pluggable storage** — OCI registries or S3-compatible object storage
- **E2E encrypted** — Only each member's local private key can decrypt
- **Simple CLI** — After setup, edit your files and run `enbu push` and `enbu pull`

See [ROADMAP.md](ROADMAP.md) for planned features.

## Install

```bash
go install github.com/enbu-net/enbu@latest
```

Or download a binary from [Releases](https://github.com/enbu-net/enbu/releases). On Linux,
Releases also has packages that install shell completions; the desktop app's `.deb` and
`.rpm` add it to the app menu and register `enbu://` links:

```bash
sudo apt install ./enbu_vX.Y.Z_linux_amd64.deb          # Debian, Ubuntu
sudo dnf install ./enbu_vX.Y.Z_linux_amd64.rpm          # Fedora, RHEL
sudo apk add --allow-untrusted ./enbu_vX.Y.Z_linux_amd64.apk  # Alpine
sudo pacman -U ./enbu_vX.Y.Z_linux_amd64.pkg.tar.zst    # Arch
sudo apt install ./enbu-desktop_vX.Y.Z_linux_amd64.deb  # Desktop app (GTK 4, WebKitGTK 6.0)
```

Check a download before installing it: every release asset is signed and attested by the
release workflow, and every asset can be rebuilt bit for bit from the tag (a `.dmg` by
its contents). See
[docs/reproducible-builds.md](docs/reproducible-builds.md).

```bash
gh attestation verify enbu_vX.Y.Z_linux_amd64.tar.gz --repo enbu-net/enbu \
  --signer-workflow enbu-net/enbu/.github/workflows/release-build.yaml
```

## Quick Start

### 1. Choose storage

In a repository whose `origin` is on GitHub, sign in and run `init`. `auth login` uses
the GitHub Device Flow: it shows a code to enter at github.com/login/device, so it
works over SSH too. The workspace is stored on GHCR beside the repository, at
`oci://ghcr.io/OWNER/REPO-enbu`:

```bash
enbu auth login
enbu init
```

GHCR creates the package private to you. So that teammates can join, open the package's
settings on GitHub, connect the repository and turn on "Inherit access from repository";
`init` prints this reminder. A teammate whose GitHub account has no access yet is told
which package to ask an admin about, instead of a bare "access denied".

With more than one GitHub account, such as a work and a personal one, sign in with
each: `enbu auth login` adds the account and uses it, `enbu auth switch LOGIN` goes
back to another, `enbu auth status` lists them, and `enbu auth logout --user LOGIN`
signs out of one. The tokens live in the OS keyring; which account is in use belongs to
enbu's data directory, so another `XDG_DATA_HOME` keeps its own choice. `GITHUB_TOKEN`,
when set, is used instead of any account.

Sign-in asks GitHub only for `write:packages` (pull and push on GHCR) and
`delete:packages` (removing old revisions with `enbu history compact` and
`--purge`): enbu never touches your repositories. A `GITHUB_TOKEN` needs the same
scopes. An account signed in by an older enbu has broader scopes; sign in again
with `enbu auth login` to replace its token.

Anywhere else, name the storage with `--storage`. `ghcr.io` always uses enbu's GitHub
login; any other OCI registry uses the Docker credential configuration:

```bash
enbu init --storage oci://registry.example.com/team/secrets
```

For S3, create a bucket first and use the AWS SDK's default credential chain:

```bash
enbu init --storage "s3://your-bucket/team/workspace?region=ap-northeast-1"
```

For an S3-compatible service, add `&endpoint=https://s3.example.com&path_style=true` to the URL.
See [Storage configuration and tests](docs/storage.md).

### 2. Initialize each member's workspace

`init` creates or reuses a local Identity and a separate signing key, saves a generated
workspace UUID and storage configuration in `enbu.toml`, and updates `.gitignore`.
The first device to run `init` becomes the workspace admin and records `control_genesis`
in `enbu.toml`: the trusted digest every other device verifies the member list against.
If `init` stops after publishing the genesis, run it again: it recognises the genesis its own
signing key signed and continues with it.
To add a member, an admin runs `enbu member invite` (or chooses Invite on the desktop app's Members screen) and sends the code by chat. The member runs `enbu join CODE` in any folder (or pastes the code in the desktop app), which writes `enbu.toml` there (if a folder above it already has an `enbu.toml`, enbu uses that one instead), signs in to GitHub if the workspace is on GHCR, and shows a fingerprint to send back. The admin approves with `enbu member approve` once that fingerprint matches; `enbu join` waits for that, and then the member runs `enbu pull`. Git is not needed; committing `enbu.toml` works too, and then members run `enbu join` without a code.
The UUID binds local Identity and environment-switch state to the workspace, so
moving its folder or changing its storage URL does not select a new Identity.

### 3. Share files

An environment is a set of files: the `.env` and anything else the team needs,
such as certificates, keys and config files (up to 64 KiB each, 1 MiB in all).
Every file works the same way.

```bash
enbu add .env certs/server.pem   # start sharing these files
# ...edit .env or the certificate as you normally would...
enbu status                      # which files changed here or in the environment
enbu diff                        # which variables changed on each side (no values)
enbu push                        # send what you changed (shows the list first)
enbu rm certs/server.pem         # stop sharing it; your copy stays
```

A file of `KEY=VALUE` lines, whatever its name, can also be changed one
variable at a time, here and in the desktop app's Variables tab:

```bash
enbu set config/app.env PORT=8080   # set a variable (a new file starts with it)
enbu set .env API_TOKEN             # asks for the value without showing it
enbu unset config/app.env PORT      # remove it
```

A value given as `KEY=VALUE` stays in your shell history; leave out `=VALUE`
for secrets. Your copy is updated only while it still holds what enbu last
wrote there.

Each environment has its own files: `enbu add --env prod .env.prod`, and the
environment's own `.env` is `.env` for `default` and `.env.NAME` otherwise.

When someone else changed the same file since your last pull, `push` merges the
two: a file of `KEY=VALUE` lines merges by variable, whatever its name, and any
other text file by line. A change that does not merge sends nothing and names the file.
`enbu diff` shows which variables (or how many lines) each side changed, never values;
`enbu push --force` keeps your version only where the two disagree and keeps every
variable only the others changed, and `enbu pull --replace` takes theirs.

### 4. Pull

```bash
enbu pull            # save the environment's files in this folder
enbu pull --env dev  # another environment
```

A pull saves each file at its place in the folder, readable only by you, and
adds it to `.gitignore`. The first time a computer sees a path, enbu asks before
saving there (`enbu pull --yes` agrees without asking), so nobody in the team can
quietly place files on your computer. It never writes into `.git`, editor
settings such as `.vscode`, `.envrc` or other places that make tools run
commands, and never replaces a file you changed here or one it did not write
without `--replace`: push your change first. A file the environment no longer has
is removed, unless you changed it.

`enbu pull --stdout` prints the environment's `.env` instead of saving anything.
Two pushes that raced and changed one variable differently are a conflict to
settle with `enbu resolve`.

To use the secrets without writing them to disk at all, run the command through enbu:

```bash
enbu run -- npm start            # secrets become environment variables of npm
enbu run -e prod -- ./migrate    # another environment
enbu run --preserve-env -- make  # variables already set in the shell win
```

The command's exit status is returned as is.
When the command's output is not a terminal, as in CI or a log file, secret values of
6 characters or more are replaced with `<concealed by enbu>`. `--no-masking` turns
this off. Only the value as stored (and each line of a multi-line value) is matched;
a value the command transforms, such as base64- or URL-encoded, is printed as is.

`enbu run` passes only the variables you let pass on this computer. At a
terminal it lists the names it has not passed before and asks once, then remembers
your answer for that environment; without a terminal it leaves them out and names
them, and `--allow NAME` lets one pass. A teammate who adds a variable later cannot
slip it into your commands without you seeing its name.

Variables that change which program runs, what it loads first, or where it
connects, such as `PATH`, `LD_PRELOAD`, `DYLD_*`, `NODE_OPTIONS`, `PYTHONPATH`,
`BASH_ENV`, `GIT_SSH_COMMAND`, `HOME` or `HTTPS_PROXY`, are not passed: anyone who
may change the environment could otherwise run code on your computer through them.
`enbu run` names the ones it left out; pass `--allow NAME` for each one you expect,
every time, since a name let once would let a teammate change its value later.
The list is a safeguard, not a sandbox: only run commands you would run with these
values in your own shell.

### 5. Add a team member

Being able to write to storage does not make anyone a member. An admin runs `enbu member invite`
and sends the code by chat. The new member runs `enbu join CODE` in any folder, which leaves a
join request and prints the device fingerprint, for example `a1b2-c3d4-e5f6-0718-293a-4b5c-6d7e-8f90`. The
member sends that fingerprint back over another channel (chat, in person), and the admin picks
the request from a list:

```bash
enbu member approve     # choose the request, compare the fingerprint, confirm
enbu member requests    # list devices waiting for approval
enbu member reject      # delete a device's request; it may ask again
enbu member requests --delete-older-than 30   # delete stale requests
enbu member list        # list members
enbu member remove      # remove a member; the keys they could read are replaced (by you, or by the next reader to write)
```

Approving hands the new member the key of every environment they may read, so they can
`enbu pull` right away.
In scripts, pass `--device <fingerprint-or-device-id>` (and `--yes` to skip the prompt).
The desktop app has the same approval list on its Members screen.

Removing a member cannot revoke secrets that device already read: rotate them. `enbu history
exposed --env NAME` (and the app's History tab) lists the values, as they are now, that a
device which lost access could read; each leaves the list once it changes.

## Environments

Manage environments with `enbu switch`:

```bash
enbu switch -c dev          # Create and switch to dev
enbu switch -c prod         # Create and switch to prod
enbu switch dev             # Switch to dev
enbu switch -               # Switch back to previous
enbu switch -l              # List environments
enbu switch -d staging      # Delete an environment (its stored revisions stay)
enbu switch -d staging --purge         # Delete it and its stored revisions (admin)
enbu switch --purge-incarnation ID     # Reclaim what an earlier plain delete left (admin)
enbu switch -m old new      # Rename an environment (its secrets and history move with it)
```

Switching is personal: the environment you switched to is kept on your device. Until you
switch, enbu uses `default`, or the first environment when there is no `default`.

Environment names live inside each environment's encrypted data in storage, not in
`enbu.toml`, so creating, renaming or deleting one needs no Git commit and every member sees
it on their next command. Storage sees only random IDs. An environment you may not read is
left out of the list; `enbu switch -l` and the app only say how many are hidden. `enbu pull` writes `default` to `.env`
and any other environment to `.env.NAME`.

`enbu.toml` only says where the workspace is:

```toml
version = "v1alpha3"
workspace_id = "11111111-1111-4111-8111-111111111111"
control_genesis = "sha384:…"   # written by the first init; never edit it
storage = "oci://ghcr.io/your-org/your-repo-enbu"
```

Use `-e`/`--env` with `add`, `push`, `rm`, `status`, `run`, and `pull` to override the current environment. Without `-e`, enbu uses the environment set by `switch`.

### Who can read and write

By default every member reads and writes every environment, and an admin manages members.
To keep an environment such as `prod` to a few people, restrict it and give those people a
role on it:

```bash
enbu switch --restrict prod             # only prod's viewers and editors read it (you become its editor)
enbu member role editor --env prod      # pick a member who may read and change prod
enbu member role viewer --env prod      # pick a member who may only read prod
enbu member role viewer --env prod --remove   # take that away again
enbu member roles                       # the roles there are, and what each allows
enbu switch --unrestrict prod           # open prod to every member again
```

| Role | What it allows |
|---|---|
| `admin` | Approve and remove members, give and take roles, restrict environments, change the policy. It reads nothing by itself |
| `member` | Read and write every environment that is not restricted |
| `viewer` (per environment) | Read that environment |
| `editor` (per environment) | Read and write that environment |

The desktop app has the same choices: the Members screen gives roles, and each environment's
access dialog lists who may read it. Someone who may not read an environment does not see its
name; they see only how many environments are hidden.

The rules are enforced with keys, not by trusting the app:

- Each environment has its own key, wrapped only for the devices that may read it. Giving
  someone access wraps the current key for them; they can then read the environment's history
  too. Nothing is written again.
- Taking access away replaces the key, so the device cannot read anything written afterwards.
  It keeps what it already read: change those values where they come from. `enbu history
  exposed --env NAME` (or the History tab) lists them.
- A change that lets someone read an environment must come from a device that can already read
  it, so an admin cannot give themselves or anyone else access to an environment they cannot read.
- A viewer's revision is set aside by every reader, even when it reaches storage directly.

Who may do what is decided by a policy written in [Rego](https://www.openpolicyagent.org/docs/policy-language)
that the signed member list carries. The built-in one gives the roles above. To change it,
`enbu policy show` prints it, `enbu policy check FILE` shows who would gain or lose access
without changing anything, and `enbu policy set FILE` replaces it after showing the same list.
Every device evaluates the policy the same way, and a policy that leaves nobody able to change
it is refused.

### Concurrent edits and history

Two people pushing at the same time both keep their change. If they changed the same
variable, or the same lines of a file, differently, reading stops until someone chooses;
nothing is picked for you:

```bash
enbu resolve                               # list the conflicting versions and an ID
enbu resolve --seen ID API_KEY=sk-new      # use a value (or --pick KEY=N, --delete KEY)
enbu resolve --seen ID --pick file:certs/server.pem=2   # a file takes one of its versions
```

The desktop app shows the same choice on its Secrets screen.

Revisions are never deleted on their own; an admin removes old ones (on storage that can delete):

```bash
enbu history list               # revisions that changed the secrets, oldest first
enbu history diff 3 5           # keys added, removed or changed between two revisions
enbu history restore 3          # publish revision 3's content as a new revision
enbu history compact --keep 50  # admin: delete revisions older than the latest 50
```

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

`enbu doctor` also checks workspace configuration, GHCR token validity (when
applicable), storage read access, Control signatures and trust pins, device
membership, and every environment's retained history and ciphertext integrity.
It tests current-secret decryption and reports merge conflicts without printing
secret names or values or advancing trust/checkpoints. All retained ciphertext
is downloaded; write access is not tested. Outside a workspace, workspace checks
are skipped. `--json` includes `healthy` and per-item `checks` with
`ok`, `fail`, `warn`, or `skip` status. A completed diagnosis exits 0 even
when checks fail; inspect `healthy` and `checks`.

Fallback is allowed only when hardware is unavailable before creation begins.
Creation errors and saved-key load errors never silently replace the key.
`init` registers the saved recipient and reuses it after a registration failure.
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

Version 1 metadata is stored under `identities/` in enbu's local data directory
(`$XDG_DATA_HOME/enbu` when set; otherwise the platform's application data directory).
Old identities are not migrated or loaded. Plaintext Identity storage is removed.
See [GitHub credentials](#github-credentials) for token storage and migration.

Each data directory is its own device. The desktop app runs once per data directory:
started with another `XDG_DATA_HOME`, it opens a second window beside the first, with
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

`enbu doctor` reports the GitHub store separately from Identity.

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
the credential store, including migration and reset. `enbu doctor` shows the
Windows bridge and the credential backend it selected. The VS Code extension
works the same way in a WSL window.

Set `ENBU_AUTH_BACKEND` and `ENBU_IDENTITY_BACKEND` on Windows. To forward an
override from WSL, include its name in `WSLENV`. Set `GITHUB_TOKEN` in the WSL
caller to bypass the Windows credential store for authentication. Any Linux user in the
distribution can start enbu.exe as the same Windows user, as with any Windows
program.

## Recover an edit in a v2 Artifact repository

After a membership change or a history cleanup, `enbu artifact status` lists
edits from an earlier epoch under `recovery`. Choose a Commit ID from that list.

```bash
enbu artifact recover COMMIT --preview
```

The preview verifies all files in that edit and shows their IDs, names, tracked
paths, byte counts and deletions. File contents stay private. `conflict` means
another version will remain alongside the recovered edit. If `missingBase` is
true, review or recover the parent edit first. To publish the entire edit,
run `enbu artifact recover COMMIT` without `--preview`.

## JSON output

Pass `--json` to any command when invoking enbu from a process such as a VS Code extension.
The command writes exactly one JSON value to stdout.

```json
{"ok":true,"data":{"action":"add","environment":"dev","key":"API_KEY"},"warnings":[]}
{"ok":false,"error":{"message":"secret \"API_KEY\" already exists"}}
```

Successful commands exit with status 0.
Errors are also written to stdout as JSON and exit with status 1.
Errors enbu cannot classify show a generic message; set `ENBU_DEBUG=1` to print
the underlying cause on stderr.
`enbu pull --json` saves files like `enbu pull` and reports which it wrote, left alone or
still needs a confirmation (`--yes` agrees to new paths); it never prints values. Only
`enbu pull --stdout` prints the decrypted `.env`.
`enbu auth login --json` prints the Device Flow code on stderr; stdout holds only the JSON result.

## Test coverage

The Coverage workflow publishes Tobari reports for all Go unit tests, scenarios,
and Identity E2E, plus React coverage, every night on main (run it by
hand from the Actions tab for a branch). See [test coverage](docs/testing.md)
for local commands and report usage.

## How It Works

```
Storage (OCI registry / S3 prefix)
├── c-{digest}                          ← Signed member list (each one names its parent)
├── r-{order}-{digest}                  ← A device asking to join (carries no authority)
├── e-{scope}-{digest}                  ← A signed key bundle: an environment's key, wrapped for its readers
└── s-{scope}-{digest}                  ← A revision of one environment: signed state + ciphertext
```

Storage is untrusted. A name is only a locator; signatures are the authority:

- **Nothing is overwritten.** Every update is a new revision named after its own digest, so two
  people saving at the same time publish side by side and neither update is lost. The next
  reader merges them like Git: different secrets combine, and a secret changed in two ways
  stops until someone runs `enbu resolve`.
- **Signed Control** lists the trusted devices, their signing keys and age recipients, the roles
  given to them, the environments' labels (such as restricted) and the policy. Each new Control
  is signed by a device the policy of its parent allows to make that change, starting from the
  genesis digest in `enbu.toml`.
  If two admins change the members at once, the Control forks and everything waits until an
  admin of both changes runs enbu. That joins them with a 3-way merge: approvals and promotions
  from both sides are kept, a removal or demotion wins, and the concurrent changes of an admin
  the other side removed or demoted are discarded. A removed admin can still publish from an
  older Control, so when both sides are discarded, the device that joins them keeps the side it
  had already accepted. If the only two admins remove each other, nobody can join them and every
  command stops with `control_unjoinable`: an admin creates the workspace again. Keep at least
  three admins; the desktop app reminds admins while there are fewer.
  Every device reads the whole Control history, so it is bounded (10000 changes or 32 MiB, about
  3400 approvals). From 80% the desktop app warns admins (`enbu storage usage`), and
  `enbu storage refound` starts the workspace over in new storage with the same members, roles,
  environments and policy but no history; every device follows by itself and brings the current
  files it may write, so an environment the admin cannot read moves with a member who can.
- **Signed State** binds a ciphertext digest, its parent revisions and its key bundle to the
  device that wrote it. Readers verify the author and signature before decrypting, and set aside
  anything published by a non-member or by a device the policy does not let write the environment.
- **Key bundles** hold each environment's key, age-encrypted for exactly the devices the policy
  lets read it, plus the keys of the bundles before it, so a reader of the newest key reads the
  whole history and a device that lost access reads nothing newer. Adding a reader stores only
  that reader's wrap of the same key; removing one replaces the key.
- **Local checkpoints** remember the Control and State heads this device accepted, so storage
  cannot silently hide them. A delayed listing is retried, not treated as lost data.
- **Pinned trust root.** Each device remembers, in one local `trust.json`, the first
  `control_genesis` it verified for a workspace, and the workspace each checkout's `enbu.toml`
  first named. If a later
  `enbu.toml` names another one, every command stops with `trust_root_changed`; after an admin
  confirms out of band that they re-created the workspace, run `enbu init --accept-new-genesis`.
  A fresh clone in a new folder still trusts its first `enbu.toml`.
- The recipient set is built only from the verified Control. The signing key is a separate keypair
  from the encryption key and is never written to storage. It is ML-DSA-87 paired with a classical
  key (hardware P-256 when available, Ed25519 in the OS keyring otherwise), and a signature counts
  only when both halves verify.

Not covered: storage denying service, hiding the newest revision from a fresh device with no
checkpoint, a malicious admin, and stolen admin keys. A removed member who can still write to
storage can publish a revision that claims the control they knew; reads and history set it aside,
but a device that has not yet seen the removal still accepts it.

Per-environment access does not cover: what a device read before it lost access (change those
values), a viewer copying what it reads, an admin who cannot read an environment removing every
member who can (they cannot read it, but nobody can then), and a policy that says more than you
meant (it is enforced as written; `enbu policy check` shows its effect first). Storage sees the
policy, the roles, the labels and which devices each environment's key is wrapped for, but not
environment names or contents.

1. `enbu add PATH` — Starts sharing a file: encrypts the environment with its key (wrapped for the devices that may read it), signs a new revision, and publishes it
2. `enbu push` — Sends the files changed here, merged 3-way with changes others made since your last pull, as a new revision. With nothing changed here it still publishes when the environment has several heads to merge, and otherwise replaces a key not wrapped for exactly the current readers
3. `enbu rm PATH` — Stops sharing a file and publishes a new revision
   `enbu set PATH KEY[=VALUE]...` / `enbu unset PATH KEY...` — Change variables of a key-value file and publish a new revision
4. `enbu pull` — Merges the current revisions, decrypts with your private key, saves the files
5. `enbu member approve` / `enbu member remove` / `enbu member role` — Change the member list or the roles, then replace the key of every environment whose readers changed and that you may read. An environment you may not read gets its new key the next time one of its readers writes to it. If that stops part way, running the same command again finishes it
6. `enbu resolve` — Chooses between versions of a variable or a file that two people changed at the same time

### GitHub authentication & initialization flow

```mermaid
sequenceDiagram
    participant User
    participant CLI as enbu CLI
    participant GitHub as GitHub OAuth
    participant GHCR as Storage

    User->>CLI: enbu auth login
    CLI->>GitHub: Request a device code
    GitHub-->>CLI: User code
    CLI-->>User: Show the code, open github.com/login/device
    User->>GitHub: Enter the code and authorize
    CLI->>GitHub: Poll for the token
    GitHub-->>CLI: Access token
    CLI->>CLI: Store token in OS keychain
    CLI-->>User: ✓ Authenticated

    User->>CLI: enbu init
    CLI->>CLI: Create or load repository Identity and signing key
    CLI->>GHCR: Create the genesis Control (first device only)
    Note over GHCR: The genesis digest is saved in enbu.toml
    GHCR-->>CLI: Done
    CLI-->>User: ✓ Initialized
```

### Push Flow

```mermaid
sequenceDiagram
    participant User
    participant CLI as enbu CLI
    participant GHCR as Storage

    User->>CLI: enbu push
    CLI->>GHCR: Fetch the Control DAG and verify the signed chain
    GHCR-->>CLI: Verified members
    CLI->>GHCR: Fetch the current revisions
    CLI->>CLI: Merge each changed file with the environment's
    CLI->>CLI: Encrypt with age for the members' recipients
    CLI->>CLI: Sign the state with the signing key
    CLI->>GHCR: Publish a new revision beside the current ones
    GHCR-->>CLI: Done
    CLI-->>User: ✓ Files sent
```

### Member Addition Flow

```mermaid
sequenceDiagram
    participant New as New Member
    participant Admin as Admin
    participant CLI as enbu CLI
    participant GHCR as Storage

    New->>CLI: enbu init (shared enbu.toml)
    CLI->>GHCR: Verify Control from the genesis digest
    CLI->>GHCR: Publish a join request r-{order}-{digest} (no authority)
    CLI-->>New: Waiting for approval, fingerprint a1b2-c3d4-...

    New-->>Admin: Fingerprint, over another channel
    Admin->>CLI: enbu member approve
    CLI->>GHCR: List requests, show the fingerprint
    Admin->>CLI: Confirm the fingerprint matches
    CLI->>GHCR: Append a Control signed by the admin
    CLI->>GHCR: Wrap the keys of the environments the new member may read

    New->>CLI: enbu pull
    CLI->>GHCR: Verify Control and State
    CLI->>CLI: Decrypt with private key
    CLI-->>New: Write .env
```
