# Artifact repository protocol, version 2

This working specification describes a new repository format. The released clients
implement the workspace protocol described in README.md. The two formats have
separate roots, object namespaces and signature domains.

## Wire objects

Use the closed types in [artifact.cddl](artifact.cddl). Encode exactly one CBOR
item using RFC 8949 §4.2.1 core deterministic encoding. Reject duplicate keys,
unknown fields, invalid UTF-8, tags, non-shortest arguments, indefinite lengths
and trailing bytes. IDs are random 128-bit byte strings. Object links are the
48 bytes of SHA-384 over the complete encoded object as stored. A signature
uses the ASCII domain `enbu.artifact.v2`, one zero byte and the exact
deterministic statement bytes including the kind and version.
Use the device's composite signature and require both halves to verify. Verify
the pinned workspace, scope, kind, signer and authority before using any link.
Collections representing sets are unique and sorted by their element's ID bytes
(versions by Commit then Artifact). Manifest children retain byte order.

For OCI, publish one immutable artifact manifest per object under
`a2-<kind>-<96 lowercase hex digest>`, with its sole layer of media type
`application/vnd.enbu.artifact.v2+cbor` holding the encoded object.
Use the same basename as the S3 key beneath `<configured-prefix>/revisions/`, storing the raw CBOR object. A registry
descriptor digest authenticates transport bytes. The protocol digest authenticates
the layer. Discover Controls and Commits by listing these names, including on
GHCR. Missing pages, pagination limits or parser limits cannot authorize an
incomplete update. Local fixtures use the same object contract.

### OCI transport under development

Discovery enumerates signed Control and Commit records. Changes, manifest pages
and chunks are fetched through authenticated references. The current adapter
stores one tag per object. The replacement transport will tag each discoverable
record and retain the referenced objects through its OCI manifest graph.

Use bounded OCI image manifests as leaves of that graph, keeping encrypted
objects in their layers. Index nodes by descriptor digest and anchor the root
at the record tag. A reader verifies the transport descriptor and the v2
SHA-384 object link before decrypting. A durable upload queue saves both
digests, sizes and manifest bytes. Publish the record tag after every layer
and child manifest is readable. Store a paged index keyed by protocol digest
to map each dependency to its OCI descriptor. Treat the index as a transport
hint and verify every returned object against the authenticated protocol link.
Do not treat unreferenced uploads as durable:
after a retry, confirm the dependency graph and resend missing objects.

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
A device with no such administrator reports a fork requiring recovery.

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
New readers receive this baseline. Earlier epoch identities are accessible only
through separate administrator-approved, signed history grants to named devices.
A grant conveys all surviving content encrypted under that epoch key. Loss of a
grant or revocation cannot erase keys or plaintext already held on another device.

Commits name exactly one scope, Control and Keys. Check write access at that
Control. After a cut to new Keys, the old epoch is sealed at its baseline.
Old-epoch edits outside that cut stay discoverable as pending recovery. A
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
mutable head tag or conditional write. Query can inspect authenticated change metadata without downloading external
material. Show discovery, verified metadata and material readiness separately.
Advance the accepted register only after checking all Commit dependencies.
Present pending work alongside the accepted state. Preview pins the observed versions, outputs and local file digests.
Apply rechecks authority, local files and the preview's selected candidates.
Push leaves local bytes in place. Pull installs only confirmed clean outputs.
Sync reports both outcomes, including a successful push followed by a failed pull.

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
at the cut. Inventory leaf entries individually identify each causal receipt or object
selected for retirement so large uploads can span multiple pages.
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

## Command-line entry points

The v2 command group writes a repository descriptor containing only the storage
location, workspace ID, scope ID and genesis digest. Share the descriptor by a
trusted channel. Keep the device ID next to its signed enrollment request and
compare the ID with the joining device before approval.

- `enbu artifact init STORAGE` initializes a repository and its first scope.
- `enbu artifact add PATH --merge-mode dotenv` stages a new Artifact. Run `enbu artifact push` to publish queued changes.
- `enbu artifact status` lists IDs, candidates, current Keys and recovery work.
- `enbu artifact push ID PATH --base COMMIT` records the edit against the
  supplied base. Use `resolve` with the reviewed candidate Commit IDs.
- `enbu artifact export ID COMMIT` writes verified bytes to standard output.
- `enbu artifact retry OUTBOX` resumes an interrupted publication.
- `enbu artifact recover COMMIT` republishes a reviewed commit outside an epoch cut.
- `enbu artifact member request` creates a signed enrollment request.
  `member approve REQUEST DEVICE` and `member remove DEVICE` activate a cut.
- `enbu artifact member grant-history DEVICE KEYS` grants an earlier epoch.
  `artifact export ID COMMIT --history` reads retained material under that epoch.

For retention, `enbu artifact history prepare-prune` closes the active
epoch and writes a signed inventory of its accepted Commit dependencies.
`history prune CONTROL` confirms that exact active Control before deleting
its inventoried objects. The replacement baseline remains readable after
deleting the prior Commit records. Long-term removal of objects left behind
by membership cuts is a separate retention operation.

## Verification status

The CDDL and register model are protocol inputs. Passing register tests covers
the modeled data transitions. Interoperability, cryptographic transition proofs,
storage behavior, resource limits and performance require independent checks.
