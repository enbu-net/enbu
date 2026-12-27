# Artifact repository protocol, version 1

The CLI, desktop app and editor extension use this repository format. The
descriptor and the signed genesis identify a workspace. This revision of v1
breaks compatibility with earlier storage layouts.

## Wire objects

Use the closed types in [artifact.cddl](artifact.cddl). Encode exactly one CBOR
item using RFC 8949 §4.2.1 core deterministic encoding. Reject duplicate keys,
unknown fields, invalid UTF-8, tags, non-shortest arguments, indefinite lengths
and trailing bytes. IDs are random 128-bit byte strings. Object links are the
48 bytes of SHA-384 over the complete encoded object as stored. A signature
uses the ASCII domain `enbu.artifact.v1`, one zero byte and the exact
deterministic statement bytes including the kind and version.
Use the device's composite signature and require both halves to verify. Verify
the pinned workspace, scope, kind, signer and authority before using any link.
Collections representing sets are unique and sorted by their element's ID bytes
(versions by Commit then Artifact). Manifest children retain byte order.

Control and Keys envelopes larger than 1 MiB use an ordered page table.
Split the signed envelope into consecutive 1 MiB pages with only the last
page allowed to be shorter. The address of the record is the SHA-384 of
the canonical table containing the total size and the SHA-384 of each raw
page. The maximum logical size is 32 MiB. Verify the table, page sizes and
digests, then verify the reconstructed signed statement. Publish pages
before their root. A small envelope remains its own root.

S3 uses `a1-<kind>-<96 lowercase hex digest>` beneath the configured
`revisions/` prefix. Discover Controls and Commits. Fetch dependencies by
address. A missing page or a partial listing cannot authorize an update.

### OCI transport

The graph adapter publishes a tag for each Control and Commit. Layer zero
holds the signed record or its page table. The other layers retain the
dependencies for that publication in object-name order. A manifest holds
up to 128 layers. Larger groups use an OCI index of at most 1,024 manifests
pushed by digest. The root tag is published last. Each descriptor carries
the logical name in `net.enbu.object`. Check each layer against both the
transport digest and the requested protocol address. Retry a staged Commit
with its original encrypted dependencies. The local HTTP registry tests
cover the boundary sizes, an interrupted publication, cold reads and the
loss of a different record sharing a layer.

The protocol must support retrieving each retained object without enumerating
tags or reading its sibling layers. Before enabling this layout on GHCR,
exercise manifest-by-digest publication, index reachability, package-version
deletion, and a reconnect after interrupted uploads on a test repository.
Deletion removes an exact retained root only after confirming no active root
needs it. Report registry-level reclamation separately from losing a tag.

## Control and keys

Genesis names its founder, policy and initial scopes. A child names all Control
heads the author observed. Verify membership and every changed role, policy,
scope, recipient set, history grant and retention action against each parent's
policy. A Control must leave at least one administrator. Pin accepted Controls
on disk. When Controls fork, clients keep local edits in their outbox and pause
publication until an administrator authorized under every head signs a
resolution. Display divergent rosters and grants for explicit approval.
The resolution takes the data of every head, but a Commit the selected head
does not already carry counts only if its author may write under the selected
roster. A device removed there still holds the other branch's key and could
publish under it until the fork is resolved. Its Commits, and the edits based
on them, stay outside the new cut like any late edit, and one of its Commits
that stays pending does not block the resolution. A Commit missing from
storage counts as pruned only if a signed retirement plan on the other branch
lists it, and the authors of that plan and of the branch's last cut must be
such writers. The resolution is refused if a pruned Commit would be left out,
or if a version live again without a barred edit no longer has its original
Commit. The administrator can then select the other head and repeat the change.
A device with no such administrator reports a fork requiring recovery.

Before compiling a replacement policy, verify the author and the
`policy.change` permission under every parent whose policy it replaces.
Evaluate the new roster and authorize the full change against every parent.
A writer must also be a reader. Adding a reader or promoting a reader to
writer requires the signature of a reader under each affected parent.
The default policy reserves `env.create` for administrators. The current
management workflow publishes only Controls for the existing single scope.
Replay still recognizes authorized scope additions already present in signed
history. A new scope has no checkpoint; it cannot replace or drop an
existing scope.
An invalid discovered Control cannot advance a branch. Invalid genesis or
pinned Controls, local cancellation and evaluation timeouts fail the load.
If storage reports corruption or exceeds a transport read limit before the
addressed Control bytes can be verified, the load fails rather than selecting
an older head. Bytes that match the digest but violate the frame format
invalidate only that record unless pinned. An unlisted successor cannot be
detected without stronger discovery.

Each scope has its own Keys object. Its wraps contain the same newly generated
hybrid age identity, individually age-encrypted to the verified readers. Wrap
plaintext binds the workspace, scope, epoch and expected device. Derive the
hybrid recipient from the opened epoch identity and compare it with the public
epoch recipient in the signed Keys statement. Check the
signed reader list against the resulting policy. The parent Control list binds
a proposed Keys change without creating a circular link to the child Control.
Restrict the Keys signer to an authorized key manager with read access. Unchanged
reader sets may reuse Keys. Every addition or removal installs fresh Keys.

To activate new Keys, an authorized reader and writer prepares a baseline of
every live version in that scope, including concurrent alternatives and delete
candidates. Re-encrypt all material with the new key, preserving each version's
ID and byte digest. The Control activates the baseline and Keys together after
their dependencies are durable. An unavailable candidate blocks the transition.
A pending Commit blocks it too, except for a cut that removes a device.
Storage cannot tell a Commit that will never resolve (one observing a version
that never existed, or one whose changes are absent) from a slow listing, so
a writer could otherwise keep its own device from ever being removed. A
removal cut leaves pending Commits out. They become old-epoch edits like any
other outside a cut: the removed device's are never accepted, and another
writer's stay discoverable as pending recovery.
New readers receive this baseline. Earlier epoch identities are accessible only
through separate administrator-approved, signed history grants to named devices.
A grant ends when its device is removed. Approving the device again does not
bring it back: some line of Controls from the approval to the current head must
keep the device a member throughout. A device admitted again needs a new grant.
A grant conveys all surviving content encrypted under that epoch key. Loss of a
grant or revocation cannot erase keys or plaintext already held on another device.

Commits name exactly one scope, Control and Keys. Check write access at that
Control. After a cut to new Keys, the old epoch is sealed at its baseline.
Old-epoch edits outside that cut stay discoverable as pending recovery when
their author may still write under the current Control. Edits by any other
device, and edits whose changes cannot be read, are never offered, and an
unreadable one never stops a device from loading. A device that had already
accepted such an edit before the removal reached it keeps the edit in its own
recovery, like any accepted Commit the cut leaves out. A
current writer with access to their bytes may explicitly import them under the
new epoch. Never trust a timestamp to establish that an edit preceded revocation.
When only write access is revoked, seal the scope with the same cut procedure.

## Data and publication

Within one scope a Commit carries at most one change per Artifact. A version is
the pair (signed Commit digest, Artifact ID). An edit lists the versions of that
Artifact the user edited from. Creation uses a fresh ID and an empty list.
Concurrent first writes to the same ID produce alternatives. An observed version
must resolve within the same workspace, scope and Artifact, including a baseline
receipt for history removed by retention. A delete writes a tombstone.

The register's live versions equal all accepted versions minus the union of
their observed references. Applying a validated change removes its listed
versions and inserts its own version. Replay an already applied Commit as a
no-op. Stage out-of-order Commits until all causal dependencies validate.
During discovery, isolate an invalid Commit and its dependent edits without
dropping independent history. A reference to an available Commit that did not
edit the named Artifact is invalid, unlike a missing dependency, which remains
pending. A checkpoint must still validate as a whole.
Validate every change and material dependency before making any of the Commit
visible. Update the durable applied-ID set, live versions and checkpoint in one
local transaction. Never interpret a missing object as an empty Artifact.
Resolution replaces exactly the candidates the user reviewed. A new concurrent
candidate survives a resolution prepared before it arrived.

The artifact name is metadata. A rename keeps the ID and writes a new version.
Two IDs with the same name both remain visible, qualified by ID. Output mappings
are local and keyed by ID. A path collision blocks both writes until the user
assigns distinct safe paths. Preserve native path checks and overwrite approval.

Material identity is the plaintext byte count and SHA-384, independent of
its encrypted representation. Derive it from inline bytes or verify it
against the external blob during materialization. Keep it within encrypted
objects. Store the original bytes. Inline material is part of the encrypted changes.
For external material, encrypt fixed-size reads into separate age files for the
scope's epoch recipient. Encrypt manifests bottom-up. Level zero links to chunks,
level N links to level N−1. Verify the encrypted object kind, workspace, scope,
key, each child length, the total length and the final plaintext SHA-384.
Stream to a private temporary file and install only after verification. Limit
metadata frames to 1 MiB, inline values to 32 KiB, chunks to 4 MiB plaintext and
fan-out to 256. Larger material uses more chunks and manifest levels. Reject
overflow, repeated traversal cycles and inconsistent levels. All counts are byte
counts. Plaintext names and digests remain inside encrypted payloads.

Stage the confirmed input and observed versions. Persist chunk ciphertext,
manifests, changes, signed bytes and the target ID in a device-protected outbox
before the first remote upload. The durable outbox owns the entire transfer.
Upload chunks, manifests and changes first, then the signed Commit. Acknowledge
only after confirming the published record. Release the queued material after
recording acknowledgment and updating the local base atomically. A lost reply is an unknown result. Retry by digest, reading and
verifying the object before completing the outbox item. Publication uses no
mutable head tag or conditional write. Query inspects authenticated change metadata without downloading external
material. Show discovery, verified metadata and material readiness separately.
Advance the accepted register only after checking all Commit dependencies.
Present pending work alongside the accepted state. A preview never
advances the device pin. The local CBOR pin holds the confirmed Control,
whole-Commit proofs, pending recovery IDs, encrypted working-copy records
and a replaceable encrypted view of up to 16 MiB. A matching view skips
known Commits when reopening the repository. OCI uses the verified association
between a blob manifest and its owning Commit to rebuild layer locators on
demand. Baseline layers are anchored by their Control. A larger or unavailable view falls back to
replay. Discovery still lists the remote roots. Preview pins the observed versions, outputs and local file digests.
Apply rechecks authority, local files and the preview's selected candidates.
Push leaves local bytes in place. Pull installs only confirmed clean outputs.
Sync reports both outcomes, including a successful push followed by a failed pull.

Management changes have their own pending publication in the device pin.
Before uploading any part of a membership change, history grant, prune plan
or fork resolution, persist the signed Control and every referenced new
object. Bind the attempt to the repository selection, request and parent
set. A retry with those parents sends the same bytes. If the new Control
has already become the sole head, verify its dependencies before recording
success. A normal data push never publishes a management change.

Each device holds its update lock only during local transitions. Writers
prepare large inputs in separate leased directories. A writer must still
hold the current device generation when committing its draft or installing
a file. After a crash the next scan reclaims unleased drafts, keeping the
one referenced by any pending management publication.

## Merging and local bases

Keep an encrypted local copy or immutable reference to the exact confirmed base
for each dirty Artifact and pending outbox entry. Release it after the edit is
acknowledged and no preview or outbox item references it. Two live successors of
the same single base may be merged automatically when metadata changes agree
or affect disjoint fields, tags or annotation keys. Opaque values merge only by equality or when one side
retained the base. Text merges disjoint line edits. Dotenv merges disjoint
variable edits only when the editor can preserve unaffected bytes, comments,
quoting and line endings. Both inline and external material use the same
plaintext rules. An automatic merge compares at most 1 MiB per input. Treat ambiguous parsing, conflicting format-only edits,
missing bases, delete/edit races, incompatible modes and wider forks as explicit
conflicts. A read may use a deterministic derived view after verifying the selected
material. A derived view has no published version ID. Publishing a resolution
requires a preview and explicitly records the candidates it replaces. An
operation on selected Artifacts only needs a resolution for conflicts in that
selection. Push can always publish
its independent edit while a merge needs review.

## Retention and offline recovery

Physical pruning is an explicit scope operation requiring retention authority
and write access. Prepare a fresh epoch and a signed checkpoint. Its baseline
contains every live candidate. Its inventory commits to the exact old Commits
included in the cut. Retain authenticated causal receipts for their edits and
observed versions. Readers with pinned versions verify coverage or a causal path
to a retained version before accepting the checkpoint. A locally accepted Commit wholly outside the cut goes into recovery. A cut
that includes only some edits of a known Commit is invalid. Verify availability
of every omitted Commit and save its signed metadata and material to protected
local recovery storage before installing the cut. If any required evidence is
unavailable, keep the prior checkpoint and defer the cut. Persist the Control chain, Keys, grants,
checkpoints, receipts and baseline dependencies needed for recovery.

Publish and verify the replacement baseline before activating it by Control.
Delete only old data objects explicitly inventoried and copied or superseded
at the cut. Refuse a plan that lists a Commit the current register has no
receipts for: it was never accepted, may still be waiting for recovery, and
later edits based on it could no longer be verified. Controls, Keys, grants and
checkpoints are never deletion targets. Separate encrypted page trees hold causal receipts and deletion
targets. Each has its own 65,536-entry limit. A signed Checkpoint binds
both roots. A recovery Commit lists the source and all previous recovery
attempts in digest order inside its encrypted changes. Preserve that list in
the receipts and the local proof so a later child can refer to the corresponding
imported parent even after another cut. Ambiguous imports require review.
Each Commit owns its newly encrypted material objects. Replay of
the same Commit can share those objects. Other Commits must freshly encrypt
their material, including when reusing unchanged bytes. This lets a writer
racing the cut retain its own copy even if the listing omitted it. Exclude all
retained objects and current dependencies from deletion. Delete by exact digest,
retry partial deletion, and report undeletable registry objects. The operation
removes addressable storage copies where the backend permits it. Backend
backups, old clones and independently retained plaintext have separate lifetimes.

On reconnect, first preserve pending outbox bytes, dirty files and their bases.
Verify the Control chain from the local pin, the cut and its causal receipts,
then stage and verify the baseline. Advance the checkpoint and record the
recovery queue in the same local transaction. Match
outbox IDs against the inventory to detect already accepted edits. For an edit
outside the cut, preview its complete material as a new candidate. Preserve
the original observed versions that the receipts authenticate. If any base is
unknown, require explicit review and retain the edit locally. An offline device
that lost write access can recover its local work without publishing it.

A device records its own encrypted working-copy intent before marking a
publication ready. Acknowledging an import advances a tracked file only if
its recorded base still matches and the accepted bytes and metadata match
the intended edit. Importing another device's edit leaves this device's
working copy unchanged. An already installed version may be rebound to a
unique identical import while preserving later edits on disk.

## Epoch cost and retention generations

The implemented age profile re-encrypts live material on a cut. A future
envelope profile may wrap one per-representation content key for the new
epoch and retain unchanged bytes. Admission would share only the live keys
and must avoid revealing earlier versions that reuse a key. Revocation must
rotate keys for subsequent writes. Any material the removed device already
decrypted stays accessible to that device. Validate both profiles against the
same history grant and pruning invariants before choosing a replacement.

Material pruning retains authenticated causal receipts. A future generation
compaction may discard old receipts after publishing a new trust anchor with
explicit coverage for retained versions. Intake of older edits would then
require manual recovery when a causal base can no longer be authenticated.
The current cut preserves causal receipts across successive epochs.

Every receipt ever accepted in a scope, superseded ones included, goes into
the receipt tree of each later cut, so the count only grows. A cut holds at
most 65,536. A device refuses its own writes from 4,096 below that limit, so
honest writes from several devices still fit. Intake never accepts a Commit
that would take the count past 65,536: replaying a batch in one causal order
that depends only on the Commits, not on listing order, a device drops such
a Commit and its descendants as it drops an invalid one, also descendants
still waiting on another parent. A Commit it already accepted stays: it is
replayed first and never dropped, also on a reload without the local
replica. A writer that skips the check, such as an older client, a modified
one or a leaked device, can therefore fill the scope but cannot stop an
administrator's cut, so its device can still be removed.

Once a scope is full, Commits past the limit are lost whoever wrote them.
Devices that saw Commits in a different order may keep different ones near
the limit; the next cut carries the cutting device's receipts, and another
device moves a Commit it accepted but the cut left out to its recovery
archive, as for any Commit outside a cut. A full scope accepts no more
writes, so such an edit can only be redone in a new workspace. Honest
devices reach this only when more than 4,096 edits arrive concurrently near
the limit. `enbu status` reports the count and warns from
80 % of the limit, and the desktop app shows the same warning. A scope near
the limit is moved to a new workspace; the next protocol drops cumulative
receipts.

## Command-line entry points

A device shares accepted proofs, the replica and the publication queue across
checkouts of one workspace. The encrypted working-copy map is keyed by the
digest of each checkout's absolute directory. File paths, digests and observed
versions belong to that checkout. A retry in any checkout acknowledges only the
one that staged the edit. Base cleanup retains versions referenced by any copy.

The CLI writes an `enbu.artifact.json` descriptor containing only the storage
location, workspace ID, scope ID and genesis digest. Share the descriptor by a
trusted channel. Compare the full device ID with the joining device over an
independent channel before approval. Version 2 enrollment signs the workspace,
principal and Unix issue time. The approving client checks that its local clock
is within the request’s 24-hour lifetime and at most five minutes before issue
time. The supplemental six-digit comparison code is derived from the signed
bytes; it is not an authentication factor or a substitute for checking the full
ID. It does not make requests one-time credentials; an already authorized,
staged Control update may still be retried through the normal management
operation after the request expires. Legacy version 1 requests
have no signed deadline or short code and still require the same full-ID check;
the review UI calls this out and suggests regeneration. Use updated clients on
both ends, since an old client cannot accept the version 2 request structure.

- `enbu init STORAGE` initializes a repository and its first scope.
  Inside that workspace, use `enbu add`, `enbu push`, `enbu status` and
  the other subcommands directly, including from a subdirectory.
- `enbu rm PATH` stops tracking a file. It observes only the local
  base and keeps the working copy.
- `enbu add PATH --merge-mode dotenv` tracks a file locally.
  `enbu push` retries interrupted uploads first. Otherwise it reads
  all changed tracked files and publishes them as one Commit.
- `enbu pull` refreshes tracked files. New paths require confirmation or
  `--yes`. If any reviewed candidate changes, repeat the preview before writing.
- `enbu pull PATH...` saves selected files after verifying the local
  copy is unchanged. `checkout ID PATH` gives a distinct output to an ID
  with a conflicting name.
- `enbu sync PATH...` reports the sent Commit and the outputs
  already written, even when a subsequent output fails.
- `enbu export ID` reads a verified current or merged view.
  Use `--outbox OUTBOX` to retrieve an unsent edit on its original device
  without contacting the repository.
- `enbu control heads` shows each branch's members, roles, policy
  and grants. `control resolve SELECTED OTHER...` requires all current heads.
  It uses the selected roster and policy and combines the branches' data
  under new Keys if every parent authorizes the operation.
- Desktop and VS Code detect `enbu.artifact.json` in the selected repository.
  Their shared screen supports setup, signed device requests and approval,
  tracking, sending, saving, recovery and conflict resolution through the same
  application operations. Resolving a conflict leaves local files untouched.
- `enbu run` reads the verified dotenv view for `.env` or `--file PATH`.
  Saved approvals are scoped to the workspace, genesis, scope and Artifact.
  Loader variables require explicit permission on every invocation.
- `enbu status` lists IDs, candidates, current Keys and recovery work.
- `enbu push ID PATH --base COMMIT` records the edit against the
  supplied base. For a conflict, use `resolve ID PATH --base A --base B` to
  publish a file, or `resolve ID --take A --base A --base B` to retain an
  entire assignment, including its metadata or deletion. Include every
  reviewed candidate. A change to that set before staging requires new review.
  A concurrent publication after staging remains an independent candidate.
- `enbu export ID COMMIT` writes verified bytes to standard output.
- `enbu retry OUTBOX` resumes an interrupted publication.
- `enbu control retry CONTROL` resumes the exact pending publication
  shown in the `management` field of status.
- `enbu recover COMMIT --preview` shows affected files, deletions,
  concurrent alternatives and missing bases. `recover COMMIT` republishes
  the reviewed changes outside an epoch cut.
- `enbu member request` creates a signed enrollment request.
  `member approve REQUEST DEVICE` and `member remove DEVICE` activate a cut.
- `enbu member grant-history DEVICE KEYS` grants an earlier epoch.
  `export ID COMMIT --history` reads retained material under that epoch.

For retention, `enbu history prepare-prune` closes the active
epoch and writes a signed inventory of its accepted Commit dependencies.
`history prune CONTROL` confirms that exact Control before deleting
its inventoried objects. The replacement baseline remains readable after
deleting the prior Commit records. The plan includes retained Commits from earlier epochs that the
administrator can still verify. Resuming it after a later cut requires current
authority and another check of live references. On OCI only tagged roots
are delete targets. The reported count covers successful delete responses
in this invocation and excludes explicit missing-object responses.
The provider decides when
unreferenced physical bytes are reclaimed.

## Verification status

The CDDL and register model are protocol inputs. Passing register tests covers
the modeled data transitions. Interoperability, cryptographic transition proofs,
storage behavior, resource limits and performance require independent checks.
