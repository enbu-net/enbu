# Next protocol: Checkpointed Artifact Repository (draft)

Status: architecture decided by the maintainer on 2026-12-12; this document
is the decision record and the specification draft. No product implements
it. The current protocol is [../artifact.md](../artifact.md).
Compatibility with it is out of scope.

The experimental client in `pkg/next` and `cmd/enbu-next` uses a different,
simpler format with one owner and a flat member list, specified in
[runtime/](runtime/README.md). The requirements, guarantees and models in this
directory do not apply to it.

| File | Content |
| --- | --- |
| [protocol.cddl](protocol.cddl) | Wire records and pack payloads |
| [next_authority.qnt](next_authority.qnt) | Trust plane: Root, Grant (active, historical, inactive), term, Anchor, read and write rights, emergency recovery, revocation, equivocation |
| [next_cut.qnt](next_cut.qnt) | Data plane: per-device views, one acceptance rule, multi-artifact Commits, creates and tombstones, cuts racing edits, Coverage horizon, auto-import, completion certified by the Authority, reviewed recovery, exact pruning |
| [next_recovery.qnt](next_recovery.qnt) | Replacing the Recovery Code across scopes, three times in a row: interruption at any step, scopes created meanwhile or missed, the old kit's destruction gate |
| [next_gc.qnt](next_gc.qnt) | Retention across terms: deletion plans, Snapshot and Commit roots, Coverage and plan roots apart from the Anchor, carry roots, an old Authority still deleting, a stale handover base, emergency terms |
| [next_history.qnt](next_history.qnt) | `previous` across reader additions: a new reader never decrypts a value replaced before it joined, late Commits included |
| [keys.md](keys.md) | Membership and key distribution, the only one: device identity, person keys, roster pages, a 4-ary key tree (rLKH over `crypto/hpke`), taint, suspension by an admin and resume, catching up |
| [next_keys.qnt](next_keys.qnt) | The key tree symbolically: who can open which secret from every wrap ever published; removal, suspension, resume, a distrusted Authority device, a device asleep for many generations and catching up by `approval`; eight broken variants that `safety` must catch |
| [next_display_history.qnt](next_display_history.qnt) | Display history across cuts: bounded history pages, historical audience keys, explicit shares, independent retention and a retry frontier (abstract model) |
| [next_catchup.qnt](next_catchup.qnt) | Catching up, the one way a pin moves: skip links within a term and the chain across terms, equivocating Authorities and stale bases; three broken variants that `safety` must catch |
| [next_tree.spthy](next_tree.spthy) | Tamarin: the key tree's removal (with and without the taint rule) and join secrecy, for unbounded sessions |
| [next_root.spthy](next_root.spthy) | Tamarin: automatic following of Root updates and Grants needs a device key's signature; with only the Recovery Code a person's review is the only way in |
| [next_threshold.spthy](next_threshold.spthy) | Tamarin: a Root of two device keys with threshold 2; one stolen key moves nothing |
| [next_handover.spthy](next_handover.spthy) | Tamarin: Anchors are accepted only from the Authority their Grant names; an ended Authority's Anchors never count for a later term |
| [performance.md](performance.md) | Benchmark targets and acceptance conditions (not part of the wire format) |
| [loadsim/](loadsim) | Load simulator: the records as sized objects, discovery, catching up and membership changes against an in-memory store; requests, bytes and round trips per operation (`task spec/load`) |

## Why

The current repository keeps growing with total history:

- `artifact.Register` keeps every applied Commit, receipt and origin, and
  every cut copies all receipts into the next Inventory (`completeCut`).
- Checkpoint, Baseline, Inventory and the re-encrypted candidates are layers
  of the Control root, and Control roots are never deleted, so no baseline
  is ever reclaimed on OCI.
- Every open verifies the Control DAG from genesis, with fixed limits
  (1024 deep, 20000 Controls).
- Every cut re-encrypts all live material because cuts and key rotation are
  one operation.

## Requirements

- Storage: GHCR is the first supported backend; the protocol itself is
  storage-agnostic (OCI, S3, local fixture). No backend needs
  compare-and-swap, locks or a server. A backend that has them may use them
  as an optimization only.
- Concurrent edits are never overwritten silently; deterministic state
  transitions; KISS and DRY.
- Ordinary edits need no agreement. Only irreversible operations (history
  deletion, authority changes) need a single confirming signer.
- Cost of daily operations is proportional to new changes, not to history.
  No fixed limit on cumulative Commits, Anchors or cuts.

## Decisions

| Area | Decision |
| --- | --- |
| Trust root | Root: a set of hardware-backed device keys plus an optional Recovery Code key, with a threshold k. Plain signatures, no threshold cryptography |
| Administration | One Authority per scope, appointed by a Root-signed Grant with a term |
| Ordinary edits | Immutable Commits, MV-Register inside the current Anchor |
| History | Snapshot plus the Commits since it; exact Coverage; no cumulative receipts |
| Transfer | CBOR packs (restic-style aggregation) |
| Encryption | AES-256-GCM packs, per-version data keys (envelope), a key tree per scope (keys.md); age wraps secrets to devices |
| Identity | One identifier for every device and Recovery Code key: the device ID, SHA-256 of its device card |
| Late edits | Auto-import with one Origin link; every reader accepts Commits by one rule; the Authority certifies completion at a cut |
| Local state | Encrypted CBOR in generation directories behind a `CURRENT` pointer |
| Storage | Storage contract; GHCR first |
| Hashes | SHA-256 wherever the protocol hashes: object and statement IDs, device IDs, commitments, HKDF, HMAC and the HPKE KDF (decided 2026-12-25); only the software signing key format keeps its own SHA-384 (see Records). Not CNSA 2.0 compliant (see Records) |
| Not adopted | DVV, MST, Prolly tree, Hypercore logs, SQLite (until measured), consensus protocols, text CRDTs, the Control DAG, cumulative receipts |

## Records

Five record kinds ([protocol.cddl](protocol.cddl)):

| Record | Signed by | Created when |
| --- | --- | --- |
| Root | k Root signers of the previous Root and k of the new one | Root signers, the Recovery Code, active Grants or scope registrations change |
| Grant | k Root signers | An Authority is appointed |
| Anchor | The scope Authority | Readers, writers, keys or a cut change |
| Commit | A writer | An edit is published |
| Pack | Nobody (content-addressed, referenced by a signed record) | Data is stored |

- A statement ID is SHA-256 of the signed body; an object ID is SHA-256 of
  the stored record. Different signature sets over one body are one
  statement. Forks are judged by statement ID.
- One hash, SHA-256 (decided 2026-12-25). An object ID is exactly the
  digest OCI addresses a blob by, so a `pack-ref` or a record's object ID
  fetches the blob from its repository with no second digest and no
  search; S3 and the fixture use it as the key. Nothing else the protocol
  computes uses another hash: device IDs, statement IDs, the roster
  commitment, the artifact ID, the Recovery Code check, HKDF for every
  derived key, the HMAC of `snapshot-digest`, and the HPKE suite's KDF
  (HKDF-SHA256). Signature algorithms keep their own internal hashes
  (ML-DSA-87's SHAKE, P-256 and Ed25519), and age keeps its format. The one
  derivation left on SHA-384 is how `pkg/signing` expands a software key's
  seed into its two halves (Recovery Code, below): it is part of that key
  format, never leaves the device, and a second implementation must follow
  it to get the same keys.
  Security: 128-bit collision resistance and 256-bit preimage resistance.
  A collision would let two different bodies share a statement ID and
  hide a fork, but finding one costs about 2^128 work. Quantum collision
  search gives no practical speed-up over that, and Grover leaves
  preimages at 2^128. Every key derived with HKDF-SHA-256 is at most
  32 bytes, within its strength. CNSA 2.0 requires SHA-384 or SHA-512, so
  the next protocol is not CNSA 2.0 compliant. The current protocol is
  not compliant either. Becoming compliant would mean changing `digest`
  to 48 bytes, the HKDF and HMAC hash, and the HPKE KDF, a format change
  for every record.
- Signatures use `pkg/signing` unchanged: `Signer.Sign("enbu.sig.v1",
  tagged-body)`, where tagged-body is deterministic CBOR `[kind, body]`,
  so a signature never moves between kinds and the boundary is explicit.
  A public key is `signing.PublicKey` (`alg`, `key`).
- Root and Grant need at least `threshold` distinct Root signers. Distinct
  cards are not enough: a Root in which two cards (device or Recovery Code)
  hold the same signing public key is invalid, so one key never fills two
  threshold places. Anchor and Commit carry exactly one signature.
- Encrypted packs use one rule, AES-256-GCM with a random 12-byte nonce and
  the pack header as AAD (`pack-aead` in the CDDL); age is used only to
  wrap secrets to device recipients.
- The workspace ID is the first 16 bytes of the genesis Root's statement
  ID; the genesis Root itself has no workspace field. `enbu.toml` keeps the
  genesis reference, as today.
- The key tree, seat and path packs are not encrypted: a device needs them
  before it holds the data key (keys.md).
- Every device, and every Recovery Code key, is named by one identifier,
  its device ID: SHA-256 of its device card (signing key and age
  recipient). Signatures, authors, the Grant's Authority, Root signers,
  seats and seals all use it; a verifier fetches the card by it.

## Trust plane

```
Root (k of n device keys, optional Recovery Code)
 └─ Grant (scope, term, authority, base Anchor or emergency)
      └─ Anchor seq 0 → seq 1 → … (signed by that term's Authority)
           └─ Commits (signed by writers in the Anchor's roster)
```

Roles (one device may hold several):

| Role | Who | May |
| --- | --- | --- |
| Root signer ("admin" in the UI) | a key in the Root, k of them together | update the Root (signers, threshold, Recovery Code, which Grants stay active), appoint or end a scope's Authority with a Grant, register and approve scopes |
| Authority | the device a scope's active Grant names | sign that scope's Anchors: cuts, writers and readers of the scope, deletion plans |
| Writer | a write right in the scope's current roster | sign Commits under that scope's Anchors; a writer always also reads |
| Reader | a read right in the scope's current roster | receive the scope's data key |

Read and write rights are revoked separately: losing the write right
keeps the person reading, losing the read right takes the write right with
it, and either comes back only through explicit re-approval (see below).
`next_authority.qnt` models rights per principal (`writersRead`, and
`revocation` per right).

Every device works from what it has seen: its pinned Root, its pinned
Anchor per scope and the Grants it has fetched. Nothing is global. A
signer picks a new term as one more than the highest term it has seen, so
two signers who have not seen each other's Grant pick the same term; that
is a Root fork (below), not something the term rule prevents.

A Grant is in one of three states for a device:

| State | Meaning | Use |
| --- | --- | --- |
| Active | historically valid, and signed under the device's current Root or carried by it | its Authority's Anchors are followed |
| Historical | historically valid only | explains Anchors already held; nothing new is followed |
| Inactive | not validly signed for any Root on the device's chain | ignored (and reported) |

The two checks behind them:

- Historical validity: it was signed by the threshold of the Root it
  names (`grant.root`), and that Root is on the device's verified Root
  chain. A Root update never makes an earlier valid signature invalid.
- Current activation: the Grant is the one the device's current Root
  accepts for the scope. A Grant signed under the current Root is active
  when it is the newest the device has seen for the scope. A Grant signed
  under an older Root is active only if the newest Root update carries
  it: every Root update lists, in `grants`, the Grant each scope runs
  under at that moment (as the signers found it). A Root update therefore
  keeps every scope's Authority as it is unless it says otherwise, and a
  scope that a recovery has not moved yet stays verifiable, also for a
  new or recovering device that never saw the old Root as current.

So a stolen key of an older Root cannot activate a Grant: it can produce
historically valid signatures only for that old Root, and no update
carries them. A Root update that leaves out a scope's Grant (or names a
different one) is how the Root ends that Authority; the scope then waits
for a Grant under the current Root. Honest signers carry a Grant only
while it is active for them, so an ended Grant is never carried again.
The state is recomputed whenever the device's Root pin moves: an
Authority whose Grant turns historical issues nothing more, and its
devices stop following it. `next_authority.qnt` models this (`active`,
`historical`, `updateRoot` carrying, `endAuthority`) and checks
`endedStaysEnded`. An ended Authority may still run its own deletion
plans until it learns of the update; that is safe for the same reason as
an unseen handover (Storage contract).

Terms need not be consecutive. A Grant may be issued and superseded
before its Authority ever issued an Anchor, so a term number proves
nothing about Anchors. Every normal Grant names the Anchor it continues
from (`base`), whatever its term, and the new Authority continues from
the newest Anchor descending from that base that it finds after
publishing the Grant.

A device accepts a new Anchor automatically only when one of these holds:

1. Same Grant, a higher seq, and the Anchor reaches the pin through its
   `previous` and skip links (keys.md, Catching up).
2. A Grant with a higher term, `seq = 0`, valid under the pinned Root,
   signed by at least one device key, and either
   - normal handover: the Grant's base descends from the pin, and the
     first Anchor's `previous` is the base or an Anchor of the base's
     Grant that descends from it. The base is a lower bound fixed when the
     Root signs; the old Authority may cut again before the new one
     starts. The new Authority continues from the newest Anchor of the old
     term it finds and inherits that Anchor's deletion plan. Or
   - emergency: no base, and the first Anchor carries exactly the
     membership whose digest the Grant names (`grant.membership`). The Root signers
     approve that membership; the Authority cannot add to it.

Every Grant between the pin and the new Anchor counts, not only the last
one: if any of them is Recovery-only and this device has not reviewed it,
the device does not follow automatically, even when a later Grant is
device-signed. Anything else in a newer term (a Grant signed by the
Recovery Code alone, or a base that skips the pin) is shown to a person. That review decides
whether to trust the new administration; it is not a membership
approval and never brings back a revoked member: the device takes the new
term only once its current Anchor lists nobody the device saw revoked
(the new Authority removes them first, or an emergency membership approved
by the Root re-admits them). The recovering device takes a Recovery-only
Grant because its owner just typed the code; a device that still works
asks its owner first ("the Recovery Code appointed a new manager:
approve?"). An owner who refuses answers with a normal handover of a
higher term from their own device and removes the code from the Root.

Root updates name their previous Root and carry signatures that meet the
old threshold and the new one; a device verifies both (the record's signatures are counted once against the
previous Root's signers and once against its own) and pins nothing else,
even after review. A key that a later update puts back into the
Root, signed by the threshold, signs again. A device follows one automatically only
when the old-Root signatures include a device key; a Recovery-only update
needs review (otherwise, with a 1-of-2 Root, a thief could add their own
device key with the code and then sign Grants that look device-signed).
Keys a device has not accepted into its pinned Root sign nothing it
verifies.

A Root never leaves the workspace without an admin: its device keys alone
(not counting Recovery Code keys) must meet its threshold, so a Root
whose only signer is the code, or whose threshold counts the code, is
invalid and a device refuses it, even after review and whoever signed it. Moving the admin role to someone else is
one Root update that adds their device key and removes the old one; the
UI refuses to remove the last admin device and warns when the admin
devices that still work come within one of the threshold. Losing every
admin device is the only way left to have no admin, and that is what the
Recovery Code is for. `next_authority.qnt` checks it as `adminsRemain`.

A device moves its pin in one way, however far behind it is (keys.md,
Catching up): it verifies the newest Anchor, reaches its pin through skip
links within a term and the Grant chain across terms, and reads only the
current roster. It never replays intermediate rosters. A device it saw
revoked counts as re-approved only when the current roster lists it active
with an `approval` value other than its baseline, because every
(re)approval draws a new value. The baseline is the pinned value when
every Grant crossed has a base descending from the pin (a verified path,
so those Authorities' additions count); otherwise it is the value in the
first Anchor of the first Grant without one, because that term's
Authority never saw the revocations and its additions on the way
re-approve nobody. An emergency first Anchor is the Root-approved
membership itself.

Revocation guarantee: a right a device saw revoked returns only through
an Authority's explicit addition on a verified path or a Root-approved
emergency membership. `next_authority.qnt` checks it as `revocation`. It also
checks `recoveryVisible` (every Recovery-only Root update on a device's
Root chain and every Recovery-only Grant on its pinned Anchor chain were
reviewed there) and
`removedPowerless` (a key a device saw leave its Root never appoints an
Authority that device adopts automatically).

Non-branching is an assumption, not a guarantee. A restored backup can make
an Authority sign two Anchors with the same Grant and seq; two signers can
appoint two Authorities for one term; two Root updates can name one
previous Root. A device that sees two Anchors at one position or two
Grants of its pinned term stops administration and pruning for that term
(a fork in an older term, already left behind, halts nothing);
the device still follows a newer term (normal or reviewed), which is the
remedy and clears the halt, and an Authority that detected it stops
issuing in that term. An Authority appointed for several terms never
issues in a term older than one it has already issued in. A device that sees two Root updates of one Root
stops following Root updates until a person picks one. The Authority
persists its issued state before publishing.

Authority and data: an Authority must read its scope (it verifies Commits
and builds Snapshots). Per-scope Authorities keep, for example, a
development Authority out of production. A Root signature never implies the
ability to decrypt, so Root signers cannot check this themselves: a normal
Grant should name a device that is an active reader at its base, which
continues by climbing the base's tree like any reader. A Grant to a device
that cannot is useless, not unsafe: that device reports "cannot take over:
not a reader of this scope" to the signers and issues nothing, and they
appoint another (the app offers the scope's readers it knows). An emergency
Grant has no such need: its Authority builds the first Anchor's tree from
the approved membership.

## Data plane

```
Live = (Snapshot ∪ W) \ R
```

`W` are the Commits accepted under the current Anchor, `R` the versions
they replace. A Commit is applied whole (every artifact it touches) only
under the Anchor it names, after its signer and the original author it
names were writers there and every observed version is known; otherwise
it waits (the same rule for every reader and every kind of Commit; see
Late edits). Each edit either observes versions of its artifact or
creates it: `create` names an Anchor and a 16-byte nonce and the artifact
ID is `SHA-256("enbu.artifact.v1" || anchor || nonce)[0:16]`, so verifiers
check that the ID was made under the Commit's own Anchor (for an import,
an Anchor before the import's whose next Anchor is at or after the
horizon, so the creation's status is known). A deleted
artifact's ID can therefore never be created again. A Commit may also
touch an artifact that already exists for the reader without observing it
(an import whose base a cut replaced); it then stays beside the newer
value as a concurrent candidate. Deleting writes a tombstone; an edit and a delete of one artifact are two candidates like
any conflict.

### Cut

The Authority builds the next Anchor from its own view: `snapshot` is its
live set, `coverage` the exact statement IDs of the Commits it applied.
No receipts carry over. A bounded history list is separate and does not
participate in acceptance or pruning. The roster and the scope data key
are different things: the roster changes whenever writers or readers
change, the data key (the tree `generation`) whenever readers change.
The data key encrypts packs (Changes, Snapshot, Coverage); a blob is
encrypted under its own per-version DEK, which travels inside those packs.
A new reader gets only the new data key, so it reads the new Snapshot
(and the DEKs of the current values in it) but no older pack: history
before it joined stays closed without re-encrypting any blob.

| Operation | New Anchor | Roster page written | New data key (packs) | Blob DEKs |
| --- | --- | --- | --- | --- |
| Push | no | no | no | new DEK for new material |
| Cut (history cleanup) | yes | no | no | kept |
| Writer change | yes | yes | no | kept |
| Reader added | yes | yes | yes; the Anchor's Snapshot is written under it | current values' DEKs reused, no blob re-encrypted |
| Reader removed | yes | yes | yes, at once; the Anchor's Snapshot is written under it | new DEK for every current value; its chunks re-encrypted over the following Anchors |

**Removing a reader re-encrypts the current values**, in two steps. The
Anchor that removes one or more readers publishes the new data key at once,
so every Commit made under it or later is closed to them. Its Snapshot
still carries the current values' old DEKs, which those readers already
held, so it reveals nothing new. The Authority then gives every current
value of the scope a fresh DEK and encrypts every chunk of it again,
whatever the value's kind or size, and publishes the result in the
following Anchors, a bounded number of bytes per Anchor, until no current
value uses a DEK issued before the removal. Removals made before that
finishes share the remaining work. So a removed reader who kept old DEKs or
pack keys cannot decrypt any value stored after its removal, even one
whose plaintext did not change, and never needs to have downloaded the
blob before. The old chunks stay only as long as the usual retention
keeps the roots that hold them (the previous Snapshot for audit, Commits
not yet covered), then go with the deletion plan.

Rules that keep this whole:

- A Commit made under the removal Anchor or later never reuses a DEK
  issued before it: a writer that saw the removal encrypts new material
  under new DEKs, as for any push.
- An auto-import or reviewed recovery under the removal Anchor or later
  re-encrypts the material it carries, instead of reusing the late
  Commit's DEK.
- The removal is in effect for new data as soon as its Anchor is
  published, however large the scope. Until re-encryption has finished,
  the values the removed reader could already read stay readable with the
  DEKs it kept (storage still holds their old chunks); the UI shows
  "removing Alice: re-encrypting 3 of 12 environments" as progress, never
  as done, and the step resumes after a crash (each Anchor is published
  only once its share is complete).

Re-encryption cannot take back what the removed person already read.
After every removal the app lists the values that person could read
(each `.env` key and each file of each scope they were in), so whoever
manages the scope can change them where they are issued, with "I've
changed it" per entry; the list stays until every entry is marked or
dismissed. Cost: one rewrite of the scope's live bytes per removal
(O(live values), not O(members)), spread over Anchors; storage holds the old copy until the
next deletion plan runs.

Coverage is kept back to a horizon (`anchor.horizon`): the oldest Anchor
on the current Anchor's `previous` chain whose coverage pack is kept. The
chain crosses terms at a normal handover, so the horizon is a verified
Anchor boundary, not a term boundary. For a Commit made under Anchor A a
device knows one of three things: covered (the Anchor whose `previous` is
A is at or after the horizon and lists it), not covered (that Anchor is at
or after the horizon and does not), or unknown (it is behind the horizon).
A Commit made under an Anchor that is not on the chain (a void Anchor an
old Authority issued after an unseen handover) is not covered, and its
base resolves only through Anchors on the chain.

A normal handover keeps the horizon: the new Authority continues the
chain and reads the old term's coverage packs back to the old horizon (it
is a reader of the scope, so it holds those data keys; if it lacks the key
of an old generation it moves the horizon to the first Anchor it can read,
which turns only those Commits to unknown). Only an emergency term (no
`previous`, so its first Anchor is its own horizon) or a horizon the
Authority moves on purpose makes late Commits unknown. Recovery of late
edits therefore survives an ordinary change of the managing device.

The Authority moves the horizon only past what it no longer needs: no
stored Commit may be covered or listed in `handles` only by Anchors behind
the new horizon, unless the Snapshot holds it (a cut plans such Commits
for deletion first). Late Commits nobody covered may fall behind it; their
status becomes unknown and they wait for review. A tombstone leaves the Snapshot once its own Coverage is behind the horizon
and it is the only candidate of its artifact, so forgetting never resolves
an edit-delete conflict.

Snapshot audit: a device that applied the same Commits recomputes
`previous snapshot ∪ coverage \ replaced \ dropped tombstones` and
compares it with the Anchor's `snapshot-digest`, a keyed digest of the
Snapshot's audit view (values reduced to their plaintext identity;
[protocol.cddl](protocol.cddl)). It reads the coverage pack (O(Commits
since the last cut), which it needs anyway to know what the cut applied
and which sources it certified) but not the Snapshot pack, so a cut costs
each device nothing proportional to the scope's size. A mismatch is a
warning and stops administration; the device then fetches the Snapshot
pack to show the difference. The digest is also what ties the pack to the
audit: the Authority decodes the pack it stored and checks its audit view
against the digest before it publishes the Anchor, and every device that
fetches a Snapshot pack (a new device, one that skipped Anchors, one that
needs material) checks the same before using it, so a pack that lost or
changed a candidate is a fault, never a silent difference between devices
that audited and devices that read the pack. The previous Snapshot comes from the
device's own pin (kept in its local state), so deleting the previous
Snapshot root does not stop the audit; a device that never held the
previous Snapshot (a new device, or one that skipped Anchors) cannot
audit that cut, fetches the Snapshot pack and accepts it as a new device
would. A device fetches the pack later only for material it does not
hold, for example the new DEKs after a reader removal. `next_cut.qnt`
checks this as `compaction`.

### History list across cuts

The Snapshot describes current candidates; Coverage certifies acceptance
only until the horizon. Neither is a durable history list. Each nonempty
cut writes one encrypted history page summarizing the Commits that enter
its Coverage, including deletions. The relevant audience is the set
allowed to read the **Anchor under which those Commits were accepted**,
not the set admitted by the resulting Anchor. The issuer writes the page
under that previous Anchor's scope data key, even on a cut that admits
readers and rotates the data key. When a normal handover seals edits,
use their accepted Anchor's audience. An emergency term with no such
predecessor starts a new window and does not import abandoned history
through its first Snapshot. This does not prescribe that Snapshot's data.

Publish the page and the encrypted history index with the new Snapshot
root before publishing the Anchor. Empty cuts and ordinary handovers
carry the references without re-encrypting old pages. The new Snapshot
root independently holds every referenced ciphertext. The index under
the current key contains only opaque object IDs, no per-page terms,
sequences, counts of edits or deletions, flags, authors or timestamps.
No ordinary history screen reveals entries or omissions from an
inaccessible page. Coarse storage traffic, object sizes and the number
of opaque references are not hidden. Older key holders can still open
the pages they could previously read while those pages are retained.

One group describes each covered Commit, sorted by statement digest in
that cut; edits inside a group are in signed order. A late source listed
only in `handles` is not a second edit. A covered import identifies its
origin; a reviewed recovery is a new edit. Use the original author only
when the Authority certified it, otherwise show the actual signer. A
key uses (term, cut sequence, Commit statement, edit ordinal); it is a
stable display order, not submission order, edit time or causal order.
The optional page time is UTC Unix seconds reported by the Authority when
it included the edits. It is neither trusted wall-clock evidence nor the
time the author edited. Omit it if unavailable. Show verified edits under
the current Anchor separately as not yet included in a cut.

Keep at most the newest 64 nonempty cut pages per scope in strictly
increasing (term, seq) order, with one page per cut. Each group has a
positive edit count equal to the number of listed edits when present.
Each page has at most 64 groups, 1024 described edits total, and 64 KiB
of deterministic plaintext CBOR. The issuer gives a group too large on
its own an edit count and null detail, never a partial edit list. If
the resulting page exceeds a limit, discard a prefix of complete groups
and put the number omitted in the encrypted page. The page may link to
the previous page of the same audience key, so a reader can distinguish
known expired history from an object that is still referenced but cannot
be fetched. Do not expose another audience's omitted count. Give an
unconditional notice that the view is limited to retained, readable
history. No summary limit limits a valid data Commit or delays a cut.
A reader with the old audience key that holds the predecessor and same
accepted Commits can audit page derivation, except the optional
reported time; this is not authority to accept or prune a data Commit.

Readers open the history pages on demand with the available current or
prior scope data keys only. They check the pack's content address and
encrypted source context. Bound decryption work and resume rather than
classify a page as inaccessible merely because a verification budget
ran out. A missing referenced pack is an availability problem; an
invalid page is a history warning, not an edit. Retain ciphertext only
while a retained Snapshot root references it. A reader newly admitted
at a rotation gets no authority to read the summary of that cut's
pre-admission edits. In particular an old deletion is not a history
entry visible to that reader. Sync-only tombstones and live conflict
state that the existing Snapshot rules require are not history and
must not be used to reconstruct or display an old deletion timeline.
This section does not hide the current Snapshot or its sync metadata.

**Explicit history grant.** Ordinary admission, Root signatures alone,
and rekey never grant prior history. To share an available page on
purpose, the current Authority that can also open that exact historical
page must explicitly approve the scope, target current reader and page.
Make an individually encrypted copy for the recipient on the target
device's card, carrying the signed `history-grant` and exact plaintext
summary (see CDDL). The reader verifies the Authority of the cited
Anchor, the signed target device and page reference, and the plaintext
digest before adding it to an explicitly shared history view. The
Authority attests that the copy matches the source, since a new reader
cannot decrypt the source to verify that itself. Deliver this copy
separately to the selected reader; do not place it in the ordinary
Snapshot index. Granting one page neither grants any other page nor
enters old scope or DEK material in the key tree. A copy already delivered
cannot subsequently be recalled.

A delete entry can survive removal of the live tombstone. The list
holds IDs and operations, not secret names, values, DEKs or copies of
old file contents. An entry can survive with its material pruned;
distinguish that, unavailable content, and missing permission from a
restorable version. Restoration requires readable authenticated material
and an explicit new edit under the current rules. It never replays a
summary or a history grant as a Commit. Permanent audit retention and
export remain separate product decisions.

### Unreadable, invalid and oversized input

Check identity, available binding and signer eligibility before decoding
encrypted payloads. Keep a missing object, unavailable required key or
other transient failure pending; retry by digest after resolving the
missing dependency. Not being a reader is an access outcome. Quarantine
only determinate invalidity under verified inputs, not a timeout or a
missing page. Bytes failing the requested digest are a storage integrity
failure: they must not mark the requested object permanently invalid.
An independently verifiable record can still be processed;
a missing or corrupt required Anchor/Snapshot does not replace a trusted
pin with a guessed state. A known unverified dependency is neither
accepted nor covered/handled, and does not justify retiring its source
or advancing the horizon past it. Follow the regular late-edit rules
once the dependency is resolved.

Separate a scan position from a durable frontier of completed work.
Do not commit the frontier past a known unresolved position. If paging
does not preserve positions, restart or overlap scans with digest
deduplication; a missing successor on a listing does not prove absence.
Use finite per-pass bytes, decoded items and work budgets, checked
arithmetic, and bounded diagnostic/retry queues. When the queue or budget
is full, report incomplete sync and resume from the last safe position;
do not turn overflow into an empty list or discard the only evidence of
unfinished work. Cache a rejected digest only for the verified context.
This is not a cumulative history limit and does not make an uncooperative
store available.

For a nonempty chunked value of plaintext size S and chunk size B
(4 MiB), require exactly 1 + floor((S - 1) / B) ordered 32-byte digests
using checked arithmetic; encode an empty value inline. Stream the
manifest under the work budget rather than allocating from the declared
length. Each fetched chunk must match its referenced object digest and
scope/type binding, authenticate under the version's DEK, and decode to
B bytes except the last, which is exactly S - (N - 1) * B bytes.
Compatible encrypted chunks can be shared between roots. Repeated digests
in one ordered sequence are valid when the object's binding and size
fit every position: count each occurrence and include it again in the
plaintext hash. A full read verifies the exact total length and declared
plaintext SHA-256 before reporting completion. A range read authenticates
only the fetched chunks; it does not claim verification of the full-file
digest.

### Late edits and auto-import

Two decisions are kept apart:

| Decision | Who | Reads |
| --- | --- | --- |
| Accept a Commit | every reader, by one rule | the Commit and the reader's own Anchors |
| A late edit is done (its record may be deleted) | the Authority, at a cut | the stored late Commits and the Commits it covers |

**Acceptance** is the same for an edit, an import and a reviewed recovery:
the Commit names the reader's current Anchor, its signer and the original
author it names (`origin.author`, or the signer when there is no origin)
are writers there, its observed versions are known, and its shape is
valid (each touched artifact is observed, already exists for the reader,
or is created under the Commit's own Anchor; an import may also carry a
creation from an Anchor between the horizon and its own; a reviewed
recovery may bring back an artifact behind the horizon). No reader fetches
an import's source, compares values with it, or walks an Origin chain.
A reader that joined after the source's Anchor therefore needs nothing it
cannot decrypt.

A Commit made under an older Anchor and not in the next Anchor's coverage
is late. It is never applied directly. The device that signed it (its own
edit, or its own earlier import) or the Authority republishes it under the
current Anchor as an **auto-import**:
the same values, observed versions cut down to those still known, and
`origin` naming the Commit it republishes and the original author it
copies from that Commit. The importer checks, from the Commit in its hand,
that the Commit's signer and the original author it names are still
writers, and have been without a break since the Commit's Anchor: a writer
removed and added back since then is re-approved for new edits only, so
an edit it signed under the older Anchor is never auto-imported (its
author can review it, which makes a new decision under the current
Anchor). The source is a stored Commit, or for its signer its own
unpublished one, which is then never published at all. A device never
imports someone else's Commit because that Commit names it as original
author: such a claim is the other signer's, and a device still on an older
Anchor could not tell that the signer was removed since. Only the
Authority, which pins the newest Anchor, imports Commits signed by others,
so a removed member's late Commit is never imported.

| Condition | Result |
| --- | --- |
| Signer and named original author writers without a break since the Commit's Anchor, status known, base resolved | Auto-import |
| Same, conflicting | Both candidates kept |
| Signer or named original author no longer a writer | Not imported; the Authority may discard it |
| Signer or named original author removed and added back since the Commit's Anchor | Not imported; review by the author |
| A base version no Anchor at or after the horizon took in or covered | Review by the author |
| Status unknown (behind the horizon) | Kept, never re-applied automatically; review by the author |

**Completion** is certified by the Authority, which is already trusted
for the Snapshot. At a cut it reads the stored late Commits and lists in
the coverage pack (`handles`) those carried by what the Anchor covers: a
source whose covered import has the same values (plaintext identity: size,
SHA-256 and metadata, or the same tombstone; `dek` and `chunks` differ per
encryption) and observed versions a subset of the source's; the source of
a covered reviewed recovery signed by the source's own author; an import
identical (same values, same observed versions) to one of those; and so
on down the Origin chain while the links are stored. Pruning deletes a
late Commit only when an Anchor it keeps covers or lists it. The list is
kept back to the horizon like Coverage, and the horizon never passes a
stored Commit an Anchor below it covers or lists, so the Authority never
forgets what it may delete. Nothing accumulates: an Anchor lists only what
it certified.

A source is never kept for a pending import: no reader needs it. If a
cut certifies a source through one import while a different import of it
(another base, made after a cut replaced the base) is still stored, the
source goes and that import stays a late Commit of its own signer, handled
or imported in turn. A forged import (other values, any origin) is
accepted like any Commit of its signer, who could have written those
values directly; it certifies nothing, so the real edit stays late and is
still imported. The author and the Authority can import the same edit
before seeing each other; both imports stay candidates (identical values
may be shown as one).

**Reviewed recovery** is an ordinary new Commit by the original author,
made from its own local record of an edit it signed as original author
(stored or not). The person looks at the current state, so the Commit's
observed versions are the versions of those artifacts shown now: it
replaces what the person reviewed, not what the old edit saw. It is never
merged with other imports, never counted as identical to one, and depends
on no source; `origin` (with `reviewed`) is audit information that lets
the Authority certify the source once the recovery is covered. The
person may keep the old values or change them: either way it is the
author's new decision, which settles the old edit. It may
bring back an artifact deleted behind the horizon, with its original ID;
every device shows who did it.

| Operation | What it is | Needs its source |
| --- | --- | --- |
| Auto-import | Republishes the late edit as it is | Only the importer, to read it; never a reader |
| Reviewed recovery | A new edit decision by the original author over the current state | No |

`origin.author` is a claim by the signer, used for the writer check and
for nothing else. Devices always show the signer; before a cut an import
reads "imported by <signer> for <author>". The Snapshot's
`candidate.author` is the original author only when the Authority
certified the import's source at that cut (or the Commit has no origin);
otherwise it is the signer. It is display information and proves nothing
about other artifacts of that Commit, and nothing relies on it. A writer
that lies in `origin.author` gains nothing it could not do by writing the
values itself, and cannot name a non-writer.

`next_cut.qnt` checks `noLoss` and `noStranded` (an edit of a current
writer is handled or still pending), `certification` (every Commit an
Anchor lists in `handles` is carried by a covered Commit), `noForgotten`
(no stored Commit is covered or listed only behind the horizon),
`noLaundering` and `origTruth` (an honest import republishes its source
as it is and only while the original author it copies is a writer, so on
a chain of such imports the named author is the real one),
`epochIsolation`,
`noResurrection` (an artifact whose last tombstone was dropped never shows
a value again without a reviewed import), `convergence` (the step-by-step
view equals the set view, so delivery order does not matter) and
`atomicity`.

### Read view, merge and the working copy

The protocol state per artifact is a set of candidates (versions); what a
person sees is derived from it on the device and never published:

| Candidates | Shown |
| --- | --- |
| one | its value |
| several with the same plaintext identity | one value |
| an edit and a tombstone | a conflict, never merged |
| several edits, `merge = "opaque"` | a conflict |
| several edits, `"text"` or `"dotenv"`, a common base known | a three-way merge (lines, or variables by key); if it succeeds the merged value is shown, marked "merged automatically" with the authors; otherwise a conflict |
| several edits without a common base | a conflict |

Each edit names a `base`, a merge hint: the version it started from (an
import keeps its original edit's base even when its observed list was cut
down by a cut). It replaces nothing and authorizes nothing. Two candidates
share a base when both name the same one, or when one names the version
the other replaced. The base's value must still be readable after a cut
has pruned its Commit, and a late edit arrives exactly then, so for
`text` and `dotenv` artifacts every Snapshot candidate keeps `previous`:
the version it replaced, with its material, while the candidate stands.
That doubles at most the stored size of the changed small files and
covers a late edit made from the value just before the current one; an
edit made from an older value is a conflict.

`previous` never crosses a reader addition. A new reader gets the current
values only, and `previous` (its material and DEK travel inside the
Snapshot pack) is a value from before it joined. So the Anchor that adds a
reader writes every candidate with `previous = null`, and a later cut
sets `previous` again only for a candidate that replaced a version the
newest reader-adding Anchor's Snapshot held as current, or one accepted
after it: a value every reader already got. A late edit whose base was
dropped this way is a conflict, which is the outcome an edit from an
older value already has. The Snapshot audit recomputes the same rule.
`next_history.qnt` checks it as `historyClosed`: a reader never decrypts
a value replaced before the Anchor that added it, late Commits included
(a rule that cleared `previous` only at the joining Anchor is caught).
Tamarin and DST still have to show the same of keys and packs. Within
the current Anchor the
device already holds every base it needs. Every device with the same
Anchor and Commits therefore derives the same view (the Snapshot audit
recomputes `previous` too). The merged view is a display: it is never
stored as a Commit, never counts as a resolution, and changes nothing for
other devices. Accepting it is an ordinary edit.

The working copy is per checkout. For each path local state records the
artifact, the candidate versions the checkout wrote (or the merged view's
inputs), and the file's digest at that time:

- Push makes a Commit that observes exactly those recorded versions, not
  whatever is live now, so an edit that arrived meanwhile stays a
  candidate beside the push instead of being replaced unseen.
- Pull writes a path only when the file still has the recorded digest (no
  local change). Otherwise the local file stays as it is and the person
  sees "changed here and elsewhere": for `text` and `dotenv` a three-way
  merge with the recorded version as base is offered; nothing is
  overwritten without a choice. A delete from elsewhere never removes a
  locally changed file.
- Resolving a conflict is an ordinary Commit that observes the candidates
  the person was shown and chose between, so it replaces only those. A
  candidate that arrives after the screen was opened stays a candidate
  (the same rule as reviewed recovery).

Merge inputs are untrusted (any writer can craft a candidate): parsing has
the existing size limits, and an automatic merge always shows whose
values it combined. People see "both changed this file", never versions or
candidates; for `dotenv` the comparison is per variable.

## Storage contract

```go
type Store interface {
    Put(ctx context.Context, o Object) error
    Get(ctx context.Context, at Placement, id Digest) (Object, error)
    Publish(ctx context.Context, r Root) error           // a root holds what it needs
    Discover(ctx context.Context, q Query) iter.Seq2[Root, error]
    Retire(ctx context.Context, id RootID) error
}
```

- A published root independently holds every object it needs: OCI through
  manifest and index references, S3 and local through per-root ownership.
- Writers never reuse another root's blobs. Only the Authority's Snapshot
  references older roots, so only the Authority knows about sharing.
- The protocol deletes only an exact set: covered Commits the current
  Snapshot does not hold, late Commits an Anchor lists in `handles`, the previous
  Snapshot root, Commits that held only dropped tombstones, and Commits
  the previous Snapshot held that the new one replaced (the cut plans
  them itself, because once the horizon passes their Coverage pruning
  can no longer show they were covered), the Coverage roots of Anchors
  the new horizon passes (the old terms' ones too, once it leaves them),
  the deletion-plan root of the Anchor this one continues from (each plan
  repeats the unfinished part of the plan it inherits, so the older root
  is no longer read), and carry roots: at a handover the base term's
  carry root (the new carry root holds what it kept back to the
  horizon), and the term's own carry root once the horizon leaves the
  old terms. A plan never names an Anchor, Grant or Root manifest, or
  anything in `{name}-control` that is not a Coverage, carry or
  deletion-plan root it computed itself, so an
  overwritten control record kept as an untagged version survives as
  evidence (Discovery). The plan
  is part of the Anchor (`deletions`). No reader ever needs an import's
  source, so deleting one never stops an import. A deletion plan never
  names a root holding its own Anchor's Snapshot or a Commit not yet
  handled in that Anchor's view.
- The Authority runs a plan as soon as its Anchor is published, with no
  probe for a newer term or Root. This needs no storage consistency
  beyond keeping published objects, because of one rule: **the first
  Anchor of every term writes its own Snapshot root** (on OCI a manifest
  referencing the chunks already in the repository: no bytes are
  uploaded again). An old Authority that has not seen a handover, or a
  Root update that ended it, can then delete only roots its own later
  plans name: an older Snapshot root, which the new term no longer uses,
  and Commits its own branch covered or handled. Commits that branch
  covered are late Commits for the new term; the ones it deleted were
  replaced by Commits it kept, which the new term imports. The new term
  inherits the plan of the Anchor it continues from; an emergency term
  inherits none. What the old Authority planned after the newest Anchor
  the new term found stays with the old Authority: it finishes those
  plans until it learns of the newer term, and whatever it leaves is at
  most one cut's worth. `next_gc.qnt` checks this as `retained`, with the
  old Authority deleting from a stale branch, a handover from an older
  Anchor than the newest, emergency terms and equivocation; giving a
  handover no Snapshot root of its own breaks it.
- A device keeps its own published Commits in local state until an
  Anchor on its own chain covers or handles them. An old Authority's
  stale branch may handle and delete a late Commit through an import that
  the new term never accepts (for example, when the importer is removed);
  the signer then still has the edit and imports it again.
- A grace period (for example 7 days) protects against operator mistakes
  only; correctness never depends on time.
- Placement: every object has one place, decided by its kind alone, so
  `Get` never searches. On S3 and the fixture a place is a key prefix. On
  OCI it is a repository, because a blob is fetched through a repository:

  | Repository | Holds | Listed |
  | --- | --- | --- |
  | `{name}-control` | Root, Grant and Anchor manifests, each with its permanent packs (a Grant with its Authority's device card; an Anchor with the roster, seat, tree and path packs and the device cards it introduced); Coverage roots and deletion-plan roots, one manifest each | never; probed by name (Discovery) |
  | `{name}` | Commit roots (Changes pack, material chunks), Snapshot roots (snapshot pack, and references to the material of every current value), join requests | yes, the Inbox |

  A pack-ref in an Anchor to its Snapshot, history-index or history-page
  packs therefore resolves to `{name}`, every other Anchor pack to
  `{name}-control`. The current and prior Snapshot roots each hold the
  history index and every page they reference.

  An Anchor's own root holds only what is kept as long as the Anchor:
  the roster, seat, tree and path packs and device cards it introduced; unchanged ones are shared by
  digest with earlier Anchors' roots, which are never deleted. Its Coverage and deletion plan are kept
  for a shorter time, so each sits in a root of its own, tagged
  `c-{scope}-{term}-{seq}` and `d-{scope}-{term}-{seq}` after the Anchor
  (S3: their own key prefixes). The Anchor signs their pack digests, as it
  signs the Snapshot's, but never references those roots: on OCI an
  Anchor manifest whose layers named the Coverage pack would keep it as
  long as the Anchor, that is forever, and Coverage, which lists Commit
  IDs, would grow with edit history again. A device fetches the root by
  the tag the Anchor's position gives and checks the pack against the
  digest the Anchor signed. A Coverage root missing for an Anchor behind
  the horizon is retention, not a fault. One missing at or after the
  horizon of the device's pin may be retention too: a newer term, or a
  newer Anchor of this term, the device has not seen yet may have moved
  the horizon (the new term reads old-term Coverage through its carry
  root, which a device still on the old term does not know). So the
  device first probes for newer Grants and Anchors and catches up. Until
  it has an Anchor whose horizon explains the gap, every Commit whose
  status needs the missing Coverage stays unknown: shown, not imported,
  not pruned, exactly like a Commit behind the horizon. Only when the
  probe finds nothing newer is it a storage fault, like a missing control
  record.

  Across a handover these roots follow the same rule as Snapshot roots:
  **the first Anchor of a term writes its own Coverage carry root**,
  `c-{scope}-{term}-carry`, which holds (on OCI by manifest reference, no
  bytes uploaded again; on S3 by copy) every Coverage pack the new term
  keeps from the old term, back to its horizon. An old Authority that has
  not seen the handover can then move its horizon and delete its own
  Coverage roots without taking anything the new term reads: the new term
  reads old-term Coverage only through its carry root, and its own plans
  delete that root, together with the old term's own Coverage roots of the
  Anchors it carried (an old Authority that stopped never plans those),
  when its horizon passes the last old-term Anchor. A handover that
  inherits the base's plan also plans the base's plan root, and the base
  term's own carry root if it has one (the new carry root holds what that
  one kept back to the horizon), so repeated handovers leave no carry
  root behind. A
  deletion plan works without a carry root, because each plan repeats the
  unfinished part of the plan it inherits: if the old Authority already
  deleted the plan root of the Anchor the new term continues from, it had
  moved on to a later plan that repeats those items, and that later work
  stays with the old Authority like any plan after the newest Anchor the
  new term found. A Snapshot root references material chunks that
  Commit roots uploaded into the same repository, so no blob crosses a
  repository and none is uploaded twice: adding a reader writes a new
  Snapshot pack only, since the chunks and their DEKs stay. Whether GHCR
  keeps a chunk after the Commit package version that uploaded it is
  deleted, while a Snapshot manifest still references it, is the first
  thing the GHCR spike measures; if it does not, the Authority copies the
  chunks a cut keeps into the Snapshot root (bytes O(values changed since
  the previous cut), Authority only). Snapshot roots are tagged
  `s-{scope}-{term}-{seq}` (at most the current and the previous per scope,
  so the Inbox listing gains at most 2W tags, W scopes in the workspace). Keeping control tags out of
  the listed repository keeps the Inbox listing proportional to the
  current Anchors' Commits, pending late edits and covered Commits whose
  deletion is still queued (a Commit tag goes only with its package
  version; [performance.md](performance.md)). Writers need write access to
  `{name}` and read access to `{name}-control`; Authority devices need
  write to both. `enbu init` creates both and prints the access setting
  for both. Deleting a package
  version is one REST call (GitHub asks for at least one second between
  mutations), so deletions run from a resumable queue and never block push
  or pull. Only Authority devices need a token with `delete:packages`.
- Backend equivalence: the same operation sequence gives the same logical
  state on every backend.
- Control-record visibility (a record a publish returned is seen by
  every later probe) is not needed for correctness anywhere. It decides
  only how soon a device sees a new Anchor, Grant or Root; contract tests
  measure it per backend (the GHCR spike first) so that freshness
  warnings use real numbers.

`next_cut.qnt` checks `pruning` (the current Snapshot never loses a root)
and `noLoss` (a deleted Commit of a current writer was handled and its
values reached a covered Commit).

### Discovery and cache

Control records are few and small, so they are found by name, not by
listing history:

| Record | Name | Found by |
| --- | --- | --- |
| Root | `r-{number}` (`root.number`, not the format `version`) | probing number + 1 from the pinned Root |
| Grant | `g-{scope}-{term}` | probing term + 1 from the pinned term; the newest Root's `grants` |
| Anchor | `a-{scope}-{term}-{seq}` | probing seq + 1; when far behind, four doublings per batch, then narrowing sixteen ways per batch (keys.md, Catching up) |
| Directory | an ordinary scope: one artifact per scope, whose value is a `directory-entry` | reading its Snapshot and Inbox like any scope |

Naming rules (correctness, not only speed):

- `root.number` is the previous Root's number + 1 (0 for genesis). It is
  separate from `version`, the record format, which stays 1 for every
  Root of this format.
- A term is one more than the highest term the signers saw for that
  scope, and they see only published Grants, so `g-{scope}-{t+1}` exists
  before any Grant of term t + 2. Concurrent signers may both pick t + 1
  (a Root fork of the scope's administration, detected as such), never
  skip it. Anchor seqs are consecutive within a term.
- Control records are never deleted (Retention). A missing name below one
  that exists is therefore a storage fault, not history: the device
  reports it, stops deleting, and keeps verifying by `previous` digests,
  which name records by object ID and need no name.
- Names find records; links prove them. A device fetching the newest
  Root, Grant or Anchor by name follows its links (`previous`, skip links,
  the Grant chain) back to its pin before trusting it. There are no head
  hints or mutable head tags: probing by name is the only way to find the
  newest record.
- A missing name never proves that no newer record exists; it means
  "nothing newer found yet". No rule depends on it.

On OCI a name is a tag; a second record pushed under the same name
replaces the tag, and a device holding the first by digest sees the
mismatch as an equivocation. A publisher therefore reads the name before
pushing a control record and never pushes over an existing one: the same
digest means it is already published, another digest is a fork it
reports (two Authorities of one term, a restored backup). The read and
the push can still race, so devices keep comparing digests; on GHCR an
overwritten manifest stays as an untagged package version that the
Packages API lists, which is the evidence for the report.

Fork detection is therefore guaranteed only for what some device
observes: a device reports a fork when it holds two records for one
position, whether it fetched both itself or the second came from the
scan below. A device that only ever saw one of them, for example one that
joined after the tag moved, cannot tell. On OCI the overwritten record is
found by this scan, with these owners:

| Who | When | Reads | Needs |
| --- | --- | --- | --- |
| The scope's Authority | before it signs each Anchor, and before it runs a deletion plan | every package version of `{name}-control` newer than its last scan, untagged ones included, decoded as Root, Grant or Anchor records | read access to the package through the Packages API (`read:packages`), which Authority devices already have for deletion; no extra permission |
| Any device, on request (`enbu doctor`, and the desktop's check of the workspace) | when a person asks, or when a digest mismatch was already seen | the same, from the beginning | `read:packages`; a device without it reports that the check could not run, never that there is no fork |

The scan keeps its position (the newest package version ID it read) and,
per position (Root number, Grant scope and term, Anchor scope, term and
seq), the statement IDs of the verified records it found, in local state,
so each run reads only new versions and still compares them with every
earlier one. A record found by the scan is verified like any other (its
signatures under the Root that the device's chain holds for it). Two
verified records at one position with different statement IDs are a
fork, whether the device holds either on its own chain or not, so a
device that joined after the position (a newer pin) still reports an old
fork; the same statement with another signature set is not one. A record
that does not verify is ignored. Writers and readers that never scan rely on the
Authority, which stops issuing Anchors in that term once it finds a fork,
so administration halts for everyone. Since no plan deletes a manifest from
`{name}-control` that it did not compute (Storage contract), the evidence
stays. On S3 and the fixture every record under a name is listed by the
ordinary probe, so any device that probes a name sees both. On S3 a name is a prefix and every record
under it is listed. A new device
starts from the genesis reference in `enbu.toml` (or the Recovery Kit),
walks the Root chain, reads the directory, and for each scope verifies the
current Grant and the newest Anchor; it needs no Anchor before the newest
because it has no earlier pin to protect. A device behind its pin
catches up the one way described under Trust plane: skip links back to
its pin, O(log k) records for k missed Anchors, and the current roster.

Retention. Administrative history is small and stays, so authorization
history remains verifiable; only data-plane objects whose size follows
edits are deleted:

| Object | Kept | Reason |
| --- | --- | --- |
| Root records | forever | trust chain from genesis |
| Grant records | forever | which Authority was valid when, and its base |
| Anchor records | forever (about 7 KB each, 7.3 KB at seq 1,000 with its skip links: the ML-DSA-87 signature alone is 4.6 KB; found by name, never listed) | the chain a device follows to its pin |
| Roster, seat, tree and path packs, device cards | forever, shared by digest (new only for the pages and nodes a change touches: about 80 KB per addition and 55 KB per removal at 1,000 people) | who could write and read under each Anchor |
| Coverage packs (`covered`, `handles`) and their roots | back to the horizon | status of late Commits; finite because no Anchor root references them |
| Snapshot packs and their roots | the current one and the previous one (audit) | current state |
| History index and pages | while held by a retained Snapshot root, within the bounded window | display only; no separate root or listing |
| Commit roots and Changes packs | until covered and not held by the Snapshot, or listed in `handles` | late-edit recovery |
| Material chunks | while a kept Snapshot root or stored Commit root holds them | values |
| Join requests | until the scope's Authority answers by an Anchor, then the next deletion plan | asking for a scope (new or suspended device) |
| Deletion plans (`deletions`) and their roots | until executed and repeated by the next Anchor's plan | GC across terms |

Storage therefore grows with administrative changes (O(A) small records,
A = administrative Anchors) and stays independent of edit history.

Starting point. Every device catches up the same way, from its own pin,
and every record it needs for that is kept. A new device is the case with
no pin: it starts from the newest Anchor that the trusted Root chain and
that scope's current Grant authenticate, with nothing to reach back to and
nobody it saw revoked. It then has no Snapshot to audit the first cut
against and knows nothing about Commits behind that Anchor's horizon
(unknown status: review only). Old data keys are never needed: the
current tree alone gives the current data key (keys.md).

Local caches are split by what a cached answer depends on, so none needs
a time-based expiry and none outlives a trust change:

| Cache | Key | Holds | Invalid when |
| --- | --- | --- | --- |
| Object content | object ID (digest) | fetched and decrypted packs, material chunks | never; local GC removes what no pin references |
| Signature and format verification | (statement ID, signature set, rules version) | "these signatures verify and this record matches the CDDL" | the rules version changes |
| Current authorization | (trusted Root, Grant, Anchor statement IDs) | who may write, read and administer; which scopes are active | the pin moves to another Root, Grant or Anchor |
| Merge result | (merge algorithm version, merge kind, base version ID, sorted candidate version IDs) per artifact | the derived value or "conflict" | never (version IDs name immutable values); unused entries are removed by local GC |

Verification says a record is well formed and signed; only the
authorization cache, keyed by the trusted chain, says it counts now. A
record verified once is not re-verified when a new Root arrives, but its
authority is recomputed.

## Recovery Code

Hardware keys never leave the TPM or Secure Enclave. Machine loss is
handled by appointing new keys, not by copying old ones. The Recovery Code
is the single, explicit exception to "no file-based keys": enbu never
stores it; the person keeps it on paper or in their own password manager.

- 32 random bytes, Crockford Base32 (52 symbols) plus a 2-symbol check
  (first 10 bits of `SHA-256("enbu.recovery.check" || code)`), grouped by
  5.
- Kit: suite `enbu.recovery.v1`, a random public 32-byte salt, the genesis
  reference and the storage URL ([protocol.cddl](protocol.cddl)
  `recovery-kit`). The salt is independent of the workspace ID, which
  depends on the genesis Root that contains the recovery key.
- Derivation (`enbu.recovery.v1`):
  - `sign = HKDF-SHA-256(ikm = code, salt, info = "enbu.recovery.v1 sign", 32)`
    → `signing.NewSoftwareSigner` (Ed25519 + ML-DSA-87, as software devices),
    which expands it once more:
    `okm = HKDF-SHA-384(ikm = sign, no salt, info = "enbu.software-signing-key.v1", 64)`,
    `okm[0:32]` the Ed25519 seed and `okm[32:64]` the ML-DSA-87 seed. This
    step is the software key format of `pkg/signing` and keeps its SHA-384.
  - `kem = HKDF-SHA-256(ikm = code, salt, info = "enbu.recovery.v1 age", 32)`
    → HPKE `MLKEM768-X25519` private key from that 32-byte seed (the
    `age1pq1` identity; age's Bech32 form is
    `AGE-SECRET-KEY-PQ-1` + `kem`).
  - Both depend only on published algorithms (RFC 5869, the HPKE PQ KEM,
    FIPS 204), not on library internals. The spec will carry test vectors.
    Checked: `hpke.MLKEM768X25519().NewPrivateKey(seed)` is deterministic
    for a 32-byte seed.
- The recovery key is one Root signer and, per scope by choice, one
  recipient of the tree root (keys.md, Recovery Codes). Its Root entry
  carries its device card and the scopes it reads (all by default), so a
  verifier checks every keys-head against the Root alone. Personal default: Root 1-of-2 (device + Recovery Code).
  Organizations: it counts as one of k and reads only the scopes chosen.
  A replacement code keeps the scope set of the code it replaces:
  migration, the Root B gate and completion cover only those scopes, and
  a scope no code reads never seals to one.
- Once a Root update removes a code key, no later keys-head seals to it.
  Each keys-head names the Root whose code keys it seals to (`root`: the
  newest Root its publisher knew, the Grant's Root or a later one), and
  the required code seals come from that Root, not from the Root a
  carried Grant names. Two checks are kept apart. History: a keys-head
  on the device's verified chain stays valid history even after a later
  Root removed a code it sealed to. Activation: the keys-head of the
  Anchor a device pins and uses must not seal to a code key that a Root up
  to its Root pin (or up to `root`, fetched first if newer) removed.
  Removed code keys are excluded monotonically, like revoked members, and
  a carried Grant never makes one required again.
- Derived keys live only inside `pkg/secretmem`; Go and library copies are
  erased only on linux/amd64 and linux/arm64.

Recovery is resumable. Moving to a new Root and moving every scope's
decryption to the new keys are separate steps, and the old code stays
valid until both are done:

1. Prepare: new device key and new Recovery Code; the person confirms the
   new kit is saved. The plan (scopes from the directory, the new keys) is
   written to local state before anything is published.
2. Root update A: the new device key and the new code key join the Root,
   the lost device leaves, and `recovery` lists the old code key and the
   target set: every scope its `grants` carry that the old code reads.
   The set is fixed here; later updates only remove moved scopes. The old
   code key stays a signer and recipient. `grants` carries only the scopes
   the signers saw (the directory as they read it). A scope in use that
   they missed (registered by a device whose directory entry they had not
   fetched yet) is not carried, so from here on it is held like a stale
   registration: its Grant is historical, nobody writes into it, and it
   waits for approval after recovery.
3. Per scope: emergency Grant (its membership digest is the membership
   the Root approves), first Anchor carrying that membership, and a full
   tree refresh: a new data key (generation + 1) reached by the new
   device and sealed to the new code key, and to neither the lost device nor the old code key, so the
   scope's later data is closed to them from this step on. Each finished
   scope is dropped from `recovery` with the next Root update, or tracked
   locally and dropped in one update at the end.
4. Root update B certifies that the target set moved: it is valid only
   when `recovery.scopes` is empty and every active scope the codes read
   (the target set plus scopes registered under Root A or later, which
   start with the new keys only) has a current tree root sealed to the
   new code key and not to the old one. The old code key leaves the Root
   and `recovery` becomes null. Scopes the codes do not read and held
   scopes are not part of the gate. Only then does the UI say "recovery
   complete".
5. Destroying the old kit is a separate gate: every held scope whose
   current tree root is still sealed to the old code is first approved under
   the current codes (new data key) or explicitly given up by the person
   ("only on the devices that hold it"). Until then the UI keeps asking
   to keep the old kit.

A new recovery starts only after the previous one completed (Root update
B), so recoveries never overlap; repeating them is just running the steps
again with the next code. `next_recovery.qnt` runs three in a row.

Scope creation is bound to the Root. A directory entry names the Root the
registering device saw, and the scope's first Grant names the same Root.
The registration is accepted once that first Grant was ever active: it
was signed under the then current Root, or a later Root carried it. From
then on the scope is active exactly when its current Grant (the newest in
its Grant succession) is active; a handover changes the current Grant and
never touches the entry. A device that had not seen Root update A (or B)
registers under an older Root, possibly sealing to the old code; no Root
carried that first Grant, so the registration is held: no Grant of the
scope is active, nobody writes into it, and no gate counts it. After recovery a
Root update approves it with a new Grant whose first Anchor seals the
tree root to the current code keys; the device that made it is told "waiting for approval". New
registrations and approvals wait while a recovery is in progress (a
registration made then is held until after Root update B); edits in
active scopes continue. The Directory scope only names and displays
scopes; it authorizes nothing. `next_recovery.qnt` checks this
(`heldApart`, `noSilentLoss`, held and missed scopes approved or abandoned
later, a stale creation made active breaks `oldClosed`).

Recovery scenarios and where they are checked:

| Scenario | Outcome | Checked in |
| --- | --- | --- |
| Three recoveries in a row | each closes the previous code; only the newest kit remains | `next_recovery` (`threeRecoveriesTest`, probe `neverThree`) |
| A scope in use that Root update A did not carry | held; the old kit stays until it is approved or given up | `next_recovery` (`missedScope*`, probe `neverMissed`) |
| Registration from a device behind the Root | held, approved after recovery | `next_recovery` (`staleCreationHeldTest`) |
| The recovering device changes midway | the next device resumes from the Root's `recovery` list and the kits; every step reads only that | `next_recovery` (state is the Root and storage, no device-local step) |
| An Authority with an old Root view comes back | its keys-head seals to a removed code and is refused; it catches up first | `next_recovery` (`staleRekey`) |
| A Root fork during recovery | devices halt Root updates until a person picks a side | `next_authority` (`detectRoot`, Root forks) |
| A Root update that ends a scope's Authority | the Grant turns historical; a new Grant under the current Root takes over; the ended Authority's own deletions stay safe | `next_authority` (`endAuthority`), `next_gc` (stale branch) |

A crash at any point resumes from local state and the Root's `recovery`
list. If local state is lost, a device reads the list from the Root and
continues with the new kit for the scopes already moved and the old kit
for the rest (only the old code decrypts a scope not moved yet), so the
person keeps both kits until recovery is complete.

| Situation | Guarantee or limit |
| --- | --- |
| Code lost | Reissued by other Root signers and readers |
| Code leaked | Its signing rights and readable scopes are exposed |
| Code revoked | Later keys and data are protected; earlier ciphertext stays readable to it |
| Storage account lost | The kit alone cannot recover |
| Code used | A device that still works asks for review on its next sync before following |

## Local state

```
local-repository/
  CURRENT            → generation directory name
  gen-000042/        state.cbor.age (trust pin, register, working copies)
  objects/           encrypted material by digest (shared, immutable)
  outbox/  recovery/ durable, encrypted records
```

A new generation and its objects are durable before `CURRENT` switches; a
crash leaves the old or the new state, never a mix. Durability per OS is an
adapter (`os.Rename` is not documented atomic outside Unix). Names, tags,
annotations and plaintext hashes are secrets too and stay encrypted. A MAC
or encryption detects tampering, not rollback to an older genuine state;
an available TPM NV counter is an optional hardening (not on macOS).

## Guarantees and assumptions

| Property | Guarantee |
| --- | --- |
| Convergence | The same valid Commits under one Anchor give the same candidates |
| No silent loss | Concurrent edits are kept; a late edit of a current writer is imported or kept until its values are covered; a reviewed recovery is an ordinary edit |
| Atomic Commit | All edits of one Commit within one scope, or none |
| Compaction safety | A cut does not change the current candidates |
| Pruning safety | Correct pruning never deletes what the current state or an unimported edit needs |
| Revocation | A revoked right returns only through explicit re-approval |
| Removal | No value stored after a reader's removal opens with keys that reader held, changed or not |
| Long-term operation | No fixed limit on cumulative records |
| Backend equivalence | Same logical state on every backend |

Assumptions: the Authority follows the issuing and deletion rules and does
not branch; k Root keys remain usable; storage keeps published objects,
and an object stays readable while any kept root references it (the GHCR
spike measures this; if a backend fails it, the Authority copies the
chunks a cut keeps into the Snapshot root).
Outside the guarantees: a newer Anchor a device has not seen (freshness),
deletion by someone else with storage write access, losing every recovery
key, rollback of the whole local state, multi-scope atomic edits.

Freshness modes: normal (warn when the latest Anchor cannot be confirmed)
and strict (local edits allowed, publishing stops). Strict lowers
availability because the Authority is not always online.

## Threat model summary

| Attacker | Can | Cannot |
| --- | --- | --- |
| Storage reader (incl. removed members with GitHub access) | See sizes, counts, timing, which devices read a scope (the plaintext tree and seats) | Read content, names or rights |
| Storage writer | Delete or hide objects (denial of service); publish join requests of its own, or old ones again | Forge records; make a device accept an older Anchor than its pin; make its request show another device's comparison code |
| Removed member | Keep what they already read (the app lists those values to change); sign late Commits under old Anchors | Have them imported; read data under later data keys, or values re-encrypted at their removal even with DEKs they kept |
| Stolen Authority device | Sign Anchors, prune its scope until replaced | Appoint Authorities; act after a new term reaches devices |
| Recovery Code thief | Read the scopes the code was granted; appoint an Authority that devices without a working owner (or a new device) accept | Take over a device that still works: it asks for review, and its owner can answer with a higher term |
| Restored backup | Make the Authority equivocate | Go unnoticed by devices that see both records |

## UX for beginners and organizations

People never see Anchor, Grant, term or Checkpoint. Every flow below is
one screen with one main action, and every stop has a way out that the
app offers, not a document.

Setup and recovery. Setup ends with the Recovery Kit (save as PDF only on
request, or print), then asks the person to type two groups of the code
from the kit, to make sure it was written down. Administration shows
"managed by: こたのPC", "recovery: 2 ways registered" (or a permanent "no
recovery" notice), and "waiting for approval" when the managing device is
offline; files keep syncing meanwhile.

Joining. An invite is a link or code holding only the storage URL and
the genesis reference (no secret; anyone with storage access could find
both). The new device signs in to the storage if needed, makes its keys,
and publishes one join request per scope it asks for (protocol.cddl
`join-request`): its card and its self-declared name encrypted to that
scope's Authority. Both sides show a comparison code, the first 128 bits of
the device ID, which the new device's person sends to the approver over
another channel (chat, mail) and the approver pastes; the app matches it.
The code comes from the card, so a request that copies someone's name but
holds another card shows another code. The approver's
app gathers one device's requests across every scope that device manages
into one card: the name, the code to compare, "new person" or "another
device of" an existing person, and the rights per scope, defaulting to
the invite's. A small team whose admin device manages every scope
therefore approves once; an organization whose scopes have different
managers approves per manager ("production: waiting for 佐藤のPC"). A
suspended device asks the same way, and its card says "paused since …".

Removing. Removing someone shows progress until every scope is
re-encrypted, then a list of the values they could see ("change these
where they are issued"), each with "I've changed it". Several removals or
pauses can be made together, sharing the re-encryption.

When the managing device is away. Joins, removals, pauses and cuts wait
for a scope's Authority; edits do not. Removal latency is a security
property for an organization (an employee who left keeps reading new
values until the removal is published), so the app shows how long a
scope's Authority has been silent, and every admin device that reads the
scope offers "manage it from this PC": a normal Grant of the next term
naming itself (keys.md, Operations; with k > 1 the other admins confirm
it). The old Authority stops when it next syncs. Nothing new is needed
for this: it is the handover the trust plane already has.

When something needs a person. Each halt in this document has one
screen:

| Situation | What the person sees | Way out |
| --- | --- | --- |
| A Recovery Code was used (Recovery-only Root update or Grant) | "The Recovery Code was used on 12-23 to add 新しいPC" | "That was me" follows it; "That wasn't me" makes a normal handover of a higher term from this device, removes the code from the Root and starts a new kit (admin devices only; others are told to contact an admin and keep working) |
| Two Anchors at one position, or two Grants of one term | "Management of production split in two" | admin devices that read the scope: "manage it from this PC" (a newer term clears the halt); others: files keep syncing, an admin is asked |
| Two Root updates of one Root | both shown with their signers and dates | an admin picks one; the other's signers are told |
| A handover whose base skips the pin | "production has a new manager: 佐藤のPC" | follow it or ask an admin; members it removed stay removed either way |
| Storage fault (a missing control record) | "Storage is missing records; nothing was changed" | retry; deletions stay stopped until it clears |

Late edits are imported silently unless they conflict, in which case the
person compares "changes still on this PC" with the current value.

Organizations. Storage access follows GitHub (or the S3 account):
removing someone from the GitHub organization, for example through the
identity provider's SCIM, cuts their storage access at once, and the enbu
removal cuts their key access; an offboarding checklist in the admin
screen names both. Per-scope managers keep, for example, production
approvals with the team that runs production. The administrative history
(Roots, Grants, Anchors and rosters, kept forever) is the audit log of
who could read and write what and who decided it: an export writes it
with the signatures, so an auditor verifies it offline. Out of scope for
this draft: linking roster entries to identity-provider accounts, a
second approver for a scope's membership changes, and audit of reads
(storage reads are not signed).

## Verification status

| Tool | Scope | Status |
| --- | --- | --- |
| CDDL | Record shapes | `cddl compile-cddl` (cddl 0.10.7) in `task spec/test`; cddl is now part of the spec-tools bundle |
| Quint `next_authority` | Per-device views, concurrent Grants of one term, Root updates (old and new threshold, removed keys, Recovery-only review, Root forks), Grant activation (active / historical / inactive, carried and ended Grants), read and write rights revoked separately, emergency membership, thief with stolen device or Recovery Code keys, revocation, equivocation and its end, an overwritten record found only by a package-version scan (tags by term and seq, so concurrent Grants' Anchors share one), a fork reported by a device on neither side, the Authority's scan before it signs (two Anchors at a position or two Grants of the term stop it), never zero admins (device keys alone meet every Root's threshold, refused on every device, a thief's Root included) | 47 tests; 20000 random traces of 20 steps; 11 reachability probes reached |
| Quint `next_cut` | Multi-artifact Commits, creates and tombstones, a rule-breaking writer (forged creations, origins and original authors), cut races, Coverage horizon (covered / not / unknown), one acceptance rule for every reader, auto-import only by the signer or the Authority, a writer removed and added back (no auto-import of its older edits), completion certified by the Authority, reviewed recovery (same or changed values), exact pruning, convergence | 36 tests; 20000 traces of 20 steps; 5 probes reached by simulation and 2 rare ones (`noDistinctImports`, `noSourceGoneFirst`) by a fixed example |
| Quint `next_gc` | Snapshot and Commit roots, deletion plans inherited across terms, an old Authority deleting from a stale branch after a handover it has not seen, a handover from an older Anchor than the newest, emergency terms, equivocation; plans run without any probe; Coverage and plan roots apart from the Anchor, the horizon moving, carry roots across a handover, a base whose plan root is gone, old-term roots reclaimed after the old Authority stops, repeated handovers | 22 tests; 50000 traces of 20 steps; 9 probes reached (including an actual equivocation, which `retained` no longer exempts; `coverageKept` does, see Model limits); a handover without a carry root is caught |
| Quint `next_history` | `previous` across reader additions, edits at and after the join, late Commits from before it | 4 tests; 20000 traces of 20 steps; 2 probes reached; clearing `previous` only at the joining Anchor is caught |
| Quint `next_recovery` | Recovery Code replacement across scopes, repeated three times, stopping between any two steps, the old code closed once done, scopes Root update A missed and scopes registered behind the Root held, approved or given up, the old kit kept until then, a stale Authority rekeying | 16 tests; 50000 traces of 30 steps; 4 probes reached; destroying the old kit early, finishing before every scope moved, activating a stale registration, keeping a missed scope active, or a keys-head sealing to a removed code is caught |
| Quint `next_keys` | Key tree (rLKH): person keys, removal, suspension by an admin (several devices in one Anchor), resume, a distrusted Authority device and the taint rule, a device asleep for three or more generations reaching the root from the current tree alone, no earlier root for a later device (new person or new device of a person) and none from while a device was suspended, a device that slept catching up by `approval` values (across a reviewed handover too) with the same answer as replaying every Anchor | 11 tests; 20000 traces of 20 steps; 5 probes reached; dropping the taint rule, keeping the root, an MLS-style join shortcut, wrapping a node to its own previous secret, keeping the person key on device removal, handing an added or resumed device the current person key, comparing approvals with the pin across a reviewed handover, or keeping the approval on resume is caught (each by the invariant it breaks) |
| Quint `next_display_history` | Abstract bounded summaries, body pruning independence, pre-join disclosure prevention, per-reader explicit shares, safe progress past fully resolved inputs | Included in local examples and safety simulation; not a model of cryptography, byte sizes, or backend availability |
| Apalache | Bounded checks of the next models | `next_catchup` `safety` holds for every execution of up to 3 steps (about 10 minutes; 4 steps did not finish in 25); `next_gc` reaches depth 5 in about 15 minutes. Too slow for pull requests so far; the random simulation runs there |
| Quint `next_catchup` | Catching up by skip links within a term and the first Anchor's `previous` across terms; a restored backup equivocating at any position; a later term continuing from an Anchor older than the pin; accepting exactly the pin's descendants (`sound`, `complete`), a fork reported only where two Anchors share the pin's position (`forkTrue`), at most ⌊log₂ k⌋ + 1 records for k missed Anchors in a term (`bounded`) | 4 tests; 20000 traces of 20 steps; 4 probes reached; comparing only the landing position, skip targets taken from storage instead of the Authority's chain, or jumping below the pin is caught |
| Tamarin `next_tree` | Key tree, unbounded sessions: after a person's removal the new root is known only through a remaining person, the new Recovery Code or (when the node is kept) the node's maker; with the taint rule the distrusted maker learns nothing; without it, it does (exists-trace); a person added later never learns an earlier root | 5 lemmas proved in seconds; sealing the new root to the replaced code is falsified |
| Tamarin `next_root` | Personal Root (device key + Recovery Code), one Root update deep, unbounded sessions: a Root update or Grant followed automatically was signed by the admin's device key or a device key leaked; with only the code leaked, nothing is followed automatically without a person's review, and after that review the reviewed keys are trusted (exists-trace, the reason the review asks); a replaced device key signs no Grant accepted under the Root that replaced it | 8 lemmas proved in seconds; following a code-signed update automatically is falsified |
| Tamarin `next_threshold` | Root of two device keys, threshold 2, one update deep: a followed Root update or accepted Grant was agreed by both admins, unless both keys leaked; with both leaked a thief's update is followed (exists-trace) | 4 lemmas proved; following with one signature is falsified |
| Tamarin `next_handover` | Grants and Anchors across terms: an accepted Anchor was issued by the Authority its Grant names, unless that key or the admin key leaked; an honest Authority's Anchor is accepted only under its own Grant, so an ended Authority still signing never counts for a later term | 4 lemmas proved; accepting an Anchor under another Grant's key is falsified |
| Tamarin | Root chains longer than one update and thresholds above 2 (counted in `next_authority`), DEK delivery, history limits for new members | To do |
| Load simulation | `loadsim`: membership changes at 10 to 10,000 people, devices back after up to 1,000 changes, idle syncs, a year of Inbox and pruning (performance.md) | Tests pass; numbers in performance.md |
| DST, contract tests, benchmarks | [performance.md](performance.md), backend equivalence | To do |

`task spec/next` runs the eight models' safety simulations, checks
that every reachability probe is violated and that every broken variant
of `next_keys` and `next_catchup` is caught, so a model change that stops
reaching a situation fails instead of passing vacuously. It runs on every
pull request that touches `spec/`.

Mutations checked by hand (each makes a test or the simulation fail):
accepting a Grant whose signers do not meet the pinned Root; accepting a
base that skips the pin; a review that lets a revoked member back;
following a Recovery-only Root update or Grant without review; an
emergency first Anchor that differs from the membership (tests only);
delivering a Commit before its observed versions; delivering an import of
a non-writer's edit; certifying a source by origin alone (without the
value and observed comparison); auto-importing without checking the named
original author, or the signer, is still a writer; auto-importing the
edit of a writer removed and added back since its Anchor; recording no
removal while a device moves its pin, or none across a jump (the
`revocation` invariant checks each pin against a ghost record of the
removals the device saw, computed apart from its own `revoked` set);
reviewing an edit the
device did not sign as original author (tests only); accepting an
unobserved artifact the reader does not know (tests only); moving the
horizon past a stored Commit only `handles` lists; pruning a Commit the Snapshot holds; creating an
artifact with an id from an older Anchor (tests only); a deletion plan that
includes Commits the Snapshot holds. Two mutations are equivalent in the
models: auto-importing an unknown-status Commit (the base-resolution check
already refuses it); the rules stay as defense in depth.

Model conventions. Each model separates what a device can observe from
ghost state kept only to state properties. Guards of actions use only
observable state: stored records and packs, a device's own view and pins
(acceptance from the Commit and the device's own Anchors, `handled` from
the Anchors a device holds, the Authority's certification from stored
Commits, a reviewed recovery from the Commits the device signed,
`coveredFor` from the horizon a device holds, `handover` from discovery). Ghost helpers
read the complete history that no device has: `coveredTruth`,
`root`, `genuine`, `handledTruth`, `staleDeleted` and the full record maps in
`next_gc` and `next_authority`. Invariants may use ghosts; a guard that
uses one is a modelling bug. Deleted Commit bodies stay in the model's
record map only for ghosts: a guard reads a Commit only while it is
stored, applied by the device, or signed by it.

The models share these assumptions: records are signed and
immutable, so a name maps to one record unless someone equivocates; the
Authority follows its rules except where a model adds a rule-breaking
actor; storage keeps what was published until a planned deletion runs.
`next_gc` lets discovery return any Anchor of the old term, not only the
newest. Each model owns
one boundary: `next_authority` who may act, `next_cut` what a cut and an
import keep, `next_gc` what may be deleted and when, `next_recovery` key
replacement, `next_history` what a new reader may decrypt, `next_keys`
who can open the key tree, `next_display_history` what the history list
keeps and shows, `next_catchup` how a pin moves. Apalache will check bounded depths of the same models,
Tamarin the cryptographic claims (signatures, wraps, Recovery Code), DST
the implementation against the models' histories, and contract tests
each backend's storage properties.

Atomicity is structural in the models: a step publishes a whole record or
nothing, so the models do not show partial Pack fetches, interrupted
publications or failed local persistence. Those belong to DST with
injected faults (a Pack that fails half way, a crash before and after
`CURRENT` switches, a publish that returns an error after it landed),
listed in [performance.md](performance.md).

Model limits: `next_gc` gives every Snapshot root its own holding of all
its blobs (OCI semantics; an S3 adapter copies or reference-counts per
root). `retained` holds with equivocations too (they are reached, not
exempted); halting on equivocation stays required because two plans can
diverge. `coverageKept` holds only without an equivocation: a restored
backup that moves its horizon deletes Coverage roots the other branch
still keeps (`coverageForkTest`). That loses Coverage, never a value; a
device on that branch finds a Coverage root missing at or after its
horizon, treats the Commits that need it as unknown, finds nothing newer
and reports a storage fault, and the Authority's scan halts the term.
`coverageKept` checks the current Anchor only; a device pinned to an
older one can lose Coverage it reads (retention by a term it has not
seen), which it handles as unknown status until it catches up, the
status `next_cut` already models for Commits behind the horizon.
`next_authority` lets the Authority scan atomically with signing; the
race where a fork is pushed between the scan and the signature is left
to the digest comparison every device keeps doing. The data model
covers one scope; cross-scope atomicity is out of scope.

Open points: pack page format and Coverage encoding past one page;
Apalache bounds for the next models; the Recovery Code test vectors;
Tamarin.
