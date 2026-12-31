# Format 5: the single-owner client

`pkg/next` and `cmd/enbu-next` implement this format. It is an experimental
client with its own storage prefix. It neither reads nor migrates enbu
workspaces.

**It is not an implementation of the protocol in [../README.md](../README.md).**
That document specifies Roots with a threshold, Grants, terms and a key tree.
Format 5 has one owner device and a flat member list. It shares only the
Commit, Changes, Snapshot row, Coverage and join request records of
`pkg/artifact/nextwire`. The Quint and Tamarin models in the parent directory
say nothing about this client.

[format-5.cddl](format-5.cddl) defines the records. `task spec/test` checks its
syntax. It is descriptive: the Go decoders decide what is accepted.

## What is trusted

- The owner device and every recovery device. Each reads all environments,
  including future ones. One recovery device alone can take over.
- The invitation, received over an authenticated channel. It carries the
  hashes of the genesis control and of a recent control.
- The comparison code, checked over a second channel before a device is
  admitted. It is the first 128 bits of the device ID.
- Members run an unmodified client on an uncompromised device. A member can
  always disclose what it can read.
- Storage gives strong reads after a create, exact listings and creates that
  never overwrite. See [Storage](#storage).

## Objects

Names below follow the workspace prefix (`{prefix}/enbu-next-5/` on S3).
Everything except `r-` and `e-` is addressed by content or by a random stream
ID. No object is ever changed in place.

| Name | Content | Written by | Visible to storage |
| --- | --- | --- | --- |
| `r-{number}` | Signed control | Owner; a recovery device taking over | All of it |
| `s-{sha256}` | Snapshot of one environment | Owner, recovery | ID of its access object, size |
| `a-{sha256}` | Scope key wrapped to each member, sealed roster | Owner, recovery | Device IDs of members, size |
| `l-{sha256}` | Sealed index leaf | Owner, recovery | Size |
| `p-{sha256}` | Sealed proof of included edits | Owner, recovery | Size |
| `g-{sha256}` | Names that may be deleted | Owner, recovery | All of it |
| `e-{anchor}-{route}-{id}` | Signed edit | Writers, owner | Author, environment, anchor, size |
| `e-cancel-{sha256}` | Encrypted request to erase an unpublished upload | Writers, owner | Size, number of recipients |
| `b-{scope}-{stream}-{n}` | Encrypted 4 MiB chunk `n` | Writers, owner | Environment, size |

`anchor` is the first 16 bytes, in hex, of the current snapshot's hash. A route
is three hex digits, HMAC-SHA-256 of the file ID under the scope key, or `mmm`
for an edit of several files. It lets a client list one file's edits without
publishing a hash that could be searched with a dictionary. The key, and so
the routes, change whenever the audience changes.

The number of environments and members, device IDs, the public cards of the
owner and recovery devices, authorship, timing and sizes are visible.
Environment names, device labels, roles, file names and contents are not.

## Signatures

Signatures use `pkg/signing`: ML-DSA-87 and a classical half, both required.

| Domain | Signs |
| --- | --- |
| `enbu.next.control.5` | A control |
| `enbu.next.cancel.5` | A cancellation |
| `enbu.sig.v1` | An edit or a join request, tagged with its kind |
| `enbu.next.journal.5` | The device journal |
| `enbu.next.maintenance.1`, `enbu.next.copy.5`, `enbu.next.copy-index.5`, `enbu.next.cancel-progress.2`, `enbu.next.unpublished.membership` | Other device files |

A signed edit names the workspace, environment, anchor and the SHA-256 of its
ciphertext, so it is valid in one inbox only.

## Encryption

Secrets are wrapped to devices with age hybrid recipients. Everything else is
AES-256-GCM with a random 12-byte nonce.

| Plaintext | Key | Additional data |
| --- | --- | --- |
| Snapshot, roster, changes | Scope key | `enbu.next.{snapshot,roster,changes}.1/` and the scope ID |
| Leaf | Scope key | `enbu.next.l-{route prefix}.1/` and the scope ID |
| Proof page | The receipt's own random key | `enbu.next.p-.1/` and the scope ID |
| Chunk `n` | HKDF-SHA-256(stream key, salt = stream ID, info = the additional data) | Stream ID and `n` as 64 bits, big-endian |

The scope key is 32 random bytes. The owner draws a new one whenever a device
is admitted or removed or the recovery devices change. It is not derived from
an earlier key. Changing a member between reader and writer keeps it.

A stream key is 32 random bytes and never leaves the uploading device before
the signed edit that carries it. The stream ID is SHA-256 of
`enbu.next.stream.1/`, the scope ID, the author, a 16-byte salt and the name.
The salt of an upload is the start of SHA-256 of a secret proof. Only the
uploader can open it, which is what a cancellation shows. A reader who knows
the published descriptor cannot ask for its deletion.

A file ID is the start of SHA-256 of `enbu.next.file.1/`, the scope ID and the
name. Two devices creating one name therefore meet as concurrent versions.
Names are NFC. A decoder refuses any other spelling and never normalizes.

## State

### Control

Control `n + 1` is accepted when its number and `previous` match the control
the device holds, its owner signed it, and

- the owner is unchanged, or the new owner was a recovery device in control
  `n` and the new control has no recovery device;
- every environment of `n` is still there;
- every environment has a new snapshot when the owner or the recovery devices
  changed, and no environment is added in that step.

A device never goes back behind the control it holds. A different valid record
in a slot it has accepted is `ErrFork`, and it stops.

A create whose reply was lost may still arrive after a read reported the slot
empty. The owner keeps the hash of every control it signed until another
control takes that slot. Its own late control is then an ordinary result.

Control `64k` may list the hashes of the 64 controls before it, if one owner
signed all of them. Its presence lets the owner delete controls `64k - 63` to
`64k - 1`. A device jumps to that boundary only when the list contains the
control it holds. Compaction needs exact deletes and runs on S3 only.

### Edit and checkpoint

An edit is applied when its author is a writer in the current roster, the
environment is not archived, its signature and structure are valid, and every
version it observed is known. It replaces exactly the versions it observed.
Any version it did not observe stays beside it as a conflict.

A checkpoint folds the inbox into a new snapshot, whose hash becomes the next
anchor. Before it publishes, the owner downloads every new body, checks its
digest, and lists the inbox again for edits that arrived meanwhile.

- **Quarantined**: an object no writer could have signed. It is counted,
  reported and never applied. It does not stop the checkpoint.
- **Withheld**: a signed edit whose dependency or body is missing or damaged.
  It is left out by name and gets no receipt. Its author keeps the draft.
- **Unreachable**: a transport failure. The checkpoint stops.

A receipt names the anchor it closed and proves which edits went in. A snapshot
keeps the last 128 receipts and the last 256 anchors closed with an empty
inbox. Closing an empty inbox does not age receipts or undo records.

An edit can reach an inbox just as it closes. The editor's device then finds
evidence for that anchor without its edit, and signs the edit again for the
current one. It does this only for an edit confirmed or sent for delivery, by
a device that still writes there, with the access object unchanged. It
observes only versions that are still current, so an intervening update shows
as a conflict. In every other case the draft waits for a person. If the device
never comes back, nobody else can publish the edit.

### Membership

| Change | Scope key | Existing streams |
| --- | --- | --- |
| Admit | New | Kept |
| Reader to writer, writer to reader | Kept | Kept |
| Remove | New | Re-encrypted in the background, starting now |
| Planned departure (`offboard`) | New | Re-encrypted, starting within 30 days |
| Add a recovery device | New | Kept |
| Withdraw a recovery device, take over | New in every environment | Re-encrypted in every environment |

A stream carries the generation it was made in. `rotation.minimum` is the
oldest generation allowed to remain. A removed device cannot read anything
published after its removal, but keeps access to any ciphertext it can still
fetch whose key it had, until re-encryption and deletion have finished.
Contents of at most 64 KiB live in the index and are sealed under the new key
at once.

`control.admission` changes whenever a role changes, a device is removed, a
recovery device changes or an environment is renamed or archived. Older join requests are then
refused. Ordinary checkpoints and admissions do not change it.

An upload keeps its confirmed chunks when the audience changes. It continues
only after its user confirms the new audience, and joins the current
generation.

### Deletion

Only the owner deletes, and only

- names in the plan pages of a control on the verified chain, after
  rereading the current snapshot. A name still in use by the index or undo
  history is skipped. The current inbox and current snapshots are refused;
- chunks of an upload or re-encryption that was never published. If a control
  that could name them is unsettled, or their use cannot be read, they stay;
- chunks in a cancellation opened by the author's own proof and not in use by
  the snapshot, undo history or inbox;
- compacted controls, by name and exact hash.

A former owner deletes nothing. It hands unfinished work to the current owner
as cancellations. Failed cleanup never blocks a revocation.

## Device state

Files are signed by the device and encrypted to itself. One process at a time
holds the lock.

| File | Content |
| --- | --- |
| `journal` | Held control, unconfirmed and abandoned controls, unsent and unacknowledged edits, one resumable upload, interrupted re-encryption, cleanup position |
| `maintenance` | Scheduling hints. Losing them is harmless |
| `unpublished-membership*` | Names to erase if a rights change is never published |
| `cancel-progress` | Position in the cancellation queue |
| `copies`, `copy-*` | For 64 local files: the shared version and text they came from |
| `cache-{scope}`, `download/` | Ciphertext from storage, authenticated on each use |

Restoring an old journal, or running two copies of one, can make the device
sign two controls with one number or repeat an edit.

## Storage

| Requirement | S3 | GHCR |
| --- | --- | --- |
| A create never replaces a different object | `If-None-Match: *` | No. It reads first, then writes the tag |
| Separate rights for controls and edits | By key prefix | Two packages: `e-` in one, everything else in `-control`. Writers need both, for chunks |
| Exact delete | Yes | Through the GitHub packages API |

On GHCR two administrators acting at once can replace each other's control, and
every writer can replace any control. Use it for trials.

## What an attacker can do

| Attacker | Cannot | Can |
| --- | --- | --- |
| Reads storage | Read names, labels or contents | See the metadata listed above |
| Creates `e-` and `b-` objects | Change or hide an edit, stop checkpoints | Use space and make the owner read and discard objects |
| Creates `r-` objects | Get a control accepted without an authorized key | Occupy the next slot, which stops every device until the storage administrator removes the object |
| Deletes or replaces objects | Forge contents | Destroy data. Hide edits, or show old state to a new device |
| Is a removed device | Read later contents, write, rejoin with an old request | Read old ciphertext it can still fetch. With `r-` rights, a removed recovery device can show a rival history to devices that have not seen its removal |
| Is a writer with a modified client | Impersonate another author, erase another's upload | Overwrite versions it has observed, publish bodies that are then withheld, use space |
| Holds the owner's or a recovery key | | Everything in the workspace |

A new device cannot tell that the invitation and storage were both rolled back
together. It needs a fresh reference from elsewhere. Devices that hold
different heads do not compare them with each other.

## Not in this format

Compared with [../README.md](../README.md): Roots, thresholds and several
administrators; Grants, terms and an administrator per environment; a normal
handover (only a recovery device can take over); the key tree and its
logarithmic cost; people as distinct from devices, suspension and resumption;
a Recovery Code; coverage horizons and import by a device other than the
author; history pages and grants; snapshot audits by members; fork evidence
exchanged between devices; storage without a create-only operation.

Admitting or removing a device rewrites the access object, about 6.4 KB per
member, and every member then downloads it. With 1,000 members this is 6.4 MB
for each change, against about 80 KB in the design with a key tree.

## Checks

| Model | Covers |
| --- | --- |
| `engine` | Epochs, rights, recovery and retirement |
| `offline` | Edits made offline and reviewed later |
| `reconcile` | Two sibling edits and a third arrival |
| `rotation` | Re-encryption after removals |
| `transfer` | Chunked uploads and cancellation |

They are small finite abstractions. They do not cover cryptography, encodings
or the Go code. The tests in `pkg/next` exercise the code with an in-memory
store, S3 and GHCR test servers. Nobody has audited this client independently.
