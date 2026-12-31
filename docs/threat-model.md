# Trust boundaries

## Establishing trust

Obtain `enbu.artifact.json` through a trusted channel. A replacement
descriptor can select a different genesis. Verify the device ID through
an independent channel before approving a signed request. Storage access
and device membership are separate decisions. GitHub login supplies
credentials for GHCR only.

Control signatures, policy and the active epoch determine authority.
Each signing key combines ML-DSA-87 and a classical key. A reader uses
its device identity to open its epoch key. A cut copies live candidates
under fresh keys. Readers need an explicit grant for earlier epochs.
Revocation cannot recall material a device has already received.

## Untrusted storage

The provider can withhold objects, replay listings and observe object
sizes, timing, public membership metadata and relationships between
roots and layers. Clients verify content addresses, signatures and causal
dependencies before accepting changes. Locally accepted state constrains
future views. A fresh device cannot infer a hidden branch from the
descriptor alone. Separate writers can observe different heads.

A late write outside an epoch cut requires review and recovery. A
conflicting Control requires an authorized choice based on the current
heads. Retention can remove objects needed to reconstruct old edits.
It refuses to delete a Commit that no accepted history accounts for.

A signature is valid in one place only. A Commit names its Control, and
every Control descends from the genesis in the descriptor, so records
signed in one workspace have no effect in another. Putting back a pruned
Commit or an older Control changes nothing on a device that has accepted
the newer state. A removed device cannot write, regain a history grant or
pass edits through a fork that is resolved in favor of its removal.

A removed administrator can still sign a Control based on one from before
its removal. Signatures cannot tell this from two administrators acting at
once, so it shows as a fork: no device adopts it, but publishing stops
until the fork is resolved. If that Control removes every other
administrator, no one can resolve it. The app gives the administrator role
only to the founder, so this needs a workspace whose Controls were signed
by other means.

A successful deletion does not imply erasure from backups or other
devices.

## Local access

The operating system, running client, approved child processes and
device key store are trusted. Protect the data directory and plaintext
working files. Keep secrets out of Git and logs. Ignore rules created for new output
files do not untrack existing files or stop a forced add. CLI export buffers
only encrypted data on disk and retains its temporary key in memory. Inspect files before
passing them to a shell, build system or interpreter.

Pull checks portable paths and protected names (see
[pkg/environment/path.go](../pkg/environment/path.go)), refuses symlink
components and checks the local base before replacing a file. These checks
cannot prevent every race with another local process changing directories.
`enbu run` requires approval for variable names and explicit permission
each time for loader variables, `ENBU_*` and `GITHUB_TOKEN` from the shared file.
A program receiving a secret can disclose it. Output masking cannot prevent that program from transforming data.

## The experimental next client

`enbu-next` has different boundaries. One owner device holds all authority, and
each recovery device can read every environment and take over alone. Anyone
allowed to create control records in storage can stop the workspace, so storage
rights must separate writers from administrators, which GHCR cannot do. See
[format 5](../spec/next/runtime/README.md#what-an-attacker-can-do).

See [device storage](identity.md), [the repository protocol](../spec/artifact.md)
and [formal model scope](../spec/README.md).
