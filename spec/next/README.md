# Next protocol: Checkpointed Artifact Repository (draft)

Status: architecture decided by the maintainer on 2026-12-12; this document
is the decision record and the specification draft. Nothing here is
implemented yet. The current protocol is [../artifact.md](../artifact.md).
Compatibility with it is out of scope.

| File | Content |
| --- | --- |
| [protocol.cddl](protocol.cddl) | Wire records and pack payloads |
| [next_authority.qnt](next_authority.qnt) | Trust plane: Root, Grant, term, Anchor, emergency recovery, revocation, equivocation |
| [next_cut.qnt](next_cut.qnt) | Data plane: per-device views, cuts racing edits, auto-import, exact pruning |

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
| Encryption | age, per-version data keys (envelope), keyset per scope |
| Late edits | Auto-import with one Origin link |
| Local state | Encrypted CBOR in generation directories behind a `CURRENT` pointer |
| Storage | Storage contract; GHCR first |
| Not adopted | DVV, MST, Prolly tree, Hypercore logs, SQLite (until measured), consensus protocols, text CRDTs, the Control DAG, cumulative receipts |

## Records

Five record kinds ([protocol.cddl](protocol.cddl)):

| Record | Signed by | Created when |
| --- | --- | --- |
| Root | k Root signers of the previous Root and k of the new one | Recovery devices change |
| Grant | k Root signers | An Authority is appointed |
| Anchor | The scope Authority | Membership, policy, keys or a cut change |
| Commit | A writer | An edit is published |
| Pack | Nobody (content-addressed, referenced by a signed record) | Data is stored |

- A statement ID is SHA-384 of the signed body; an object ID is SHA-384 of
  the stored record. Different signature sets over one body are one
  statement. Forks are judged by statement ID.
- Signatures cover `"enbu.sig.v1" || kind || body`.
- Root and Grant need at least `threshold` distinct Root signers. Anchor and
  Commit carry exactly one signature.
- The workspace ID is the first 16 bytes of the genesis Root's statement
  ID; the genesis Root itself has no workspace field. `enbu.toml` keeps the
  genesis reference, as today.
- Packs are age-encrypted except `keyset` (writer keys and key wraps, which
  verifiers need first) and `index`.

## Trust plane

```
Root (k of n device keys, optional Recovery Code)
 └─ Grant (scope, term, authority, base Anchor or emergency)
      └─ Anchor seq 0 → seq 1 → … (signed by that term's Authority)
           └─ Commits (signed by writers named in the Anchor's keyset)
```

A device pins one Anchor per scope and accepts a new Anchor automatically
only when one of these holds:

1. Same Grant, `seq = pin.seq + 1`, `previous = pin`.
2. A Grant with a higher term, `seq = 0`, signed by at least one device
   key, and either its base descends from the pin (normal handover) or it
   is an emergency Grant (no base), whose first Anchor approves its whole
   membership again.

Anything else in a newer term needs a person to review the membership it
shows; that review is the explicit re-approval. In particular a Grant
signed by the Recovery Code alone is never accepted automatically: nothing
but the code vouches for its base, so a device that still works asks its
owner first ("the Recovery Code appointed a new manager: approve?"). The
recovering device takes it because its owner just typed the code. An owner
who refuses answers with a normal handover of a higher term from their own
device, which the other devices follow automatically, and removes the code
from the Root.

The same holds one level up. A device pins the Root and follows a Root
update automatically only when the old Root's threshold is met with at
least one device key; an update whose old-Root signatures come from the
Recovery Code alone needs review. Otherwise, with a 1-of-2 Root, a thief
could add their own device key to the Root with the code and then sign
Grants that look device-signed. Keys a device has not accepted into its
pinned Root sign nothing it will verify. Normal handover: Root
signers bring their pins and the base must descend every one of them.

When a device follows a handover whose base is newer than its pin, it
applies every verified Anchor between its pin and the base in order, so
revocations and re-approvals on that path both count.

Revocation guarantee: a right a device saw revoked returns only through an
explicit re-approval (an `added` member, an emergency Grant, or a review).
Re-joining stays possible. `next_authority.qnt` checks this as
`revocation`; with rule 2 weakened to accept any base, simulation finds a
revoked member coming back. It also checks `recoveryVisible`: no device
pins a Grant signed by the Recovery Code alone without a review; dropping
the device-signature condition is caught.

Non-branching is an assumption, not a guarantee. A restored backup can make
an Authority sign two Anchors with the same Grant and seq, and a 1-of-2
Root can issue two Grants for one term. A device that sees either stops
administration and pruning for that scope until a new term (or, for a Root
fork, a new trust setup shared out of band). Deletions done before
detection cannot be undone. The halt is scoped to the term: the device
still follows a newer term (normal or reviewed), which is the remedy and
clears the halt, and an Authority that detected it stops issuing in that
term. The Authority persists its issued state before publishing.

Authority and data: an Authority must read its scope (it verifies Commits
and builds Snapshots). Per-scope Authorities keep, for example, a
development Authority out of production. A Root signature never implies the
ability to decrypt.

## Data plane

```
Live = (Snapshot ∪ W) \ R
```

`W` are the Commits accepted under the current Anchor, `R` the versions
they replace. A Commit is applied only under the Anchor it names, after its
author was a writer there and every observed version is known; otherwise it
waits. New artifact IDs are `H(anchor statement, nonce)`, so an ID from an
older Anchor cannot be created again.

### Cut

The Authority builds the next Anchor from its own view: `snapshot` is its
live set, `coverage` the exact statement IDs of the Commits it applied.
No receipts carry over. Cuts and keysets are independent:

| Operation | New Anchor | New keyset |
| --- | --- | --- |
| Push | no | no |
| Cut (history cleanup) | yes | no |
| Writer change | yes | only if readers change |
| Reader added | yes | yes (wrap current data keys only) |
| Reader removed | yes | yes (re-encrypt current values under strict revocation) |

Snapshot audit: a device that applied the same Commits recomputes
`previous snapshot ∪ coverage \ replaced` and compares; a mismatch is a
warning and stops administration. `next_cut.qnt` checks this as
`compaction`.

### Late edits and auto-import

A Commit made under an older Anchor and not in the next Anchor's coverage
is late. It is never applied directly. Its author, or the Authority at a
cut, republishes it under the current Anchor with `origin` set, replacing
only the observed versions still known. An import that is itself late
(another cut landed before the Authority applied it) is imported again with
the same original `origin`, until one import is covered; the original edit
stays reachable throughout. Conditions:

| Condition | Result |
| --- | --- |
| Original author still a writer, importer a writer, no conflict | Auto-import |
| Same, conflicting | Both candidates kept |
| Original author no longer a writer | Not imported; the Authority may discard it |
| A base version no Anchor ever took in or covered | Explicit review by the author (the Authority does not import it) |
| Unknown whether it was already imported (coverage pruned) | Keep the original, do not re-apply |

The author and the Authority can import the same edit before seeing each
other; both imports stay candidates (identical material and metadata may be
shown as one). `next_cut.qnt` checks `noLaundering` (an import never takes
in an edit of a non-writer), `noStranded` (an edit of a current writer is
covered, imported or still pending) and `noResurrection`.

## Storage contract

```go
type Store interface {
    Put(ctx context.Context, o Object) error
    Get(ctx context.Context, id Digest) (Object, error)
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
  Snapshot does not hold, and late Commits whose import is covered. The
  plan is part of the Anchor (`deletions`) so a new term inherits it. A
  root scheduled for deletion is never referenced again. On emergency
  recovery, when the old plan is unknown, current values are copied to
  roots the new term owns.
- A grace period (for example 7 days) protects against operator mistakes
  only; correctness never depends on time.
- GHCR: only Inbox Commit tags and an optional mutable latest-Anchor tag
  are listed; everything else is reached by digest. The mutable tag is a
  hint; trust comes from signatures and the local pin. Deleting a package
  version is one REST call (GitHub asks for at least one second between
  mutations), so deletions run from a resumable queue and never block push
  or pull. Only Authority devices need a token with `delete:packages`.
- Backend equivalence: the same operation sequence gives the same logical
  state on every backend.

`next_cut.qnt` checks `pruning` (the current Snapshot never loses a root)
and `noLoss` (a deleted Commit of a current writer was covered or its
import was).

## Recovery Code

Hardware keys never leave the TPM or Secure Enclave. Machine loss is
handled by appointing new keys, not by copying old ones. The Recovery Code
is the single, explicit exception to "no file-based keys": enbu never
stores it; the person keeps it on paper or in their own password manager.

- 32 random bytes, Crockford Base32 (52 symbols) plus a 2-symbol check
  (first 10 bits of `SHA-384("enbu.recovery.check" || code)`), grouped by
  5.
- Kit: suite `enbu.recovery.v1`, a random public 32-byte salt, the genesis
  reference and the storage URL ([protocol.cddl](protocol.cddl)
  `recovery-kit`). The salt is independent of the workspace ID, which
  depends on the genesis Root that contains the recovery key.
- Derivation (`enbu.recovery.v1`):
  - `sign = HKDF-SHA-384(ikm = code, salt, info = "enbu.recovery.v1 sign", 32)`
    → `signing.NewSoftwareSigner` (Ed25519 + ML-DSA-87, as software devices).
  - `kem = HKDF-SHA-384(ikm = code, salt, info = "enbu.recovery.v1 age", 32)`
    → HPKE `MLKEM768-X25519` private key from that 32-byte seed (the
    `age1pq1` identity; age's Bech32 form is
    `AGE-SECRET-KEY-PQ-1` + `kem`).
  - Both depend only on published algorithms (RFC 5869, the HPKE PQ KEM,
    FIPS 204), not on library internals. The spec will carry test vectors.
    Checked: `hpke.MLKEM768X25519().NewPrivateKey(seed)` is deterministic
    for a 32-byte seed.
- The recovery key is one Root signer and, per scope by choice, one keyset
  recipient. Personal default: Root 1-of-2 (device + Recovery Code).
  Organizations: it counts as one of k and reads only the scopes chosen.
- Derived keys live only inside `pkg/secretmem`; Go and library copies are
  erased only on linux/amd64 and linux/arm64.

Recovery is resumable, one scope at a time:

1. Prepare: new device key, new Recovery Code; the person confirms the new
   kit is saved.
2. Root update: the old recovery key leaves the Root (and the lost device
   too).
3. Per scope: emergency Grant, first Anchor re-approving members, new
   keyset without the old recovery key and the lost device.
4. Done when every scope is updated; until then the UI shows "recovery in
   progress".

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
| No silent loss | Concurrent edits are kept; a late edit of a current writer is imported or kept |
| Atomic Commit | All edits of one Commit within one scope, or none |
| Compaction safety | A cut does not change the current candidates |
| Pruning safety | Correct pruning never deletes what the current state or an unimported edit needs |
| Revocation | A revoked right returns only through explicit re-approval |
| Long-term operation | No fixed limit on cumulative records |
| Backend equivalence | Same logical state on every backend |

Assumptions: the Authority follows the issuing and deletion rules and does
not branch; k Root keys remain usable; storage keeps published objects.
Outside the guarantees: a newer Anchor a device has not seen (freshness),
deletion by someone else with storage write access, losing every recovery
key, rollback of the whole local state, multi-scope atomic edits.

Freshness modes: normal (warn when the latest Anchor cannot be confirmed)
and strict (local edits allowed, publishing stops). Strict lowers
availability because the Authority is not always online.

## Threat model summary

| Attacker | Can | Cannot |
| --- | --- | --- |
| Storage reader (incl. removed members with GitHub access) | See sizes, counts, timing, keyset recipients | Read content, names or policy |
| Storage writer | Delete or hide objects (denial of service), roll back hint tags | Forge records; make a device accept an older Anchor than its pin |
| Removed member | Keep what they already read; sign late Commits under old Anchors | Have them imported; read data under later keysets |
| Stolen Authority device | Sign Anchors, prune its scope until replaced | Appoint Authorities; act after a new term reaches devices |
| Recovery Code thief | Read the scopes the code was granted; appoint an Authority that devices without a working owner (or a new device) accept | Take over a device that still works: it asks for review, and its owner can answer with a higher term |
| Restored backup | Make the Authority equivocate | Go unnoticed by devices that see both records |

## Beginner UX

People never see Anchor, Grant, term or Checkpoint. Administration shows
"managed by: こたのPC", "recovery: 2 ways registered" (or a permanent "no
recovery" notice), and "waiting for approval" when the managing device is
offline; files keep syncing meanwhile. Setup ends with the Recovery Kit
(save as PDF only on request, or print), and asks for two groups back.
Late edits are imported silently unless they conflict, in which case the
person compares "changes still on this PC" with the current value. Joining
shows approval per scope ("production: waiting for こたのPC").

## Verification status

| Tool | Scope | Status |
| --- | --- | --- |
| CDDL | Record shapes | `cddl compile-cddl` (cddl 0.10.7) conformant; not checked in CI until the tool is added to the spec-tools bundle (before the format is relied on) |
| Quint `next_authority` | Terms, handover, emergency, Recovery Code takeover, revocation, equivocation and its end | 9 tests; 30000 random traces of 12 and 20 steps with no violation; weakening the base rule is caught |
| Quint `next_cut` | Cut races, auto-import (repeated, reviewed), exact pruning, laundering | 7 tests; 3000 traces of 25 steps with no violation; dropping the writer check or the Snapshot exclusion is caught |
| Tamarin | Root threshold (2-of-3 first, other k-of-n separately), Grant authenticity, handover, keyset and DEK delivery, history limits for new members, protection of data after revocation, Recovery Code lemmas | To do |
| DST, contract tests, benchmarks | Long-term operation (1M Commits), backend equivalence, request counts | To do |

Open points: Root changes (old and new threshold, and the review rule for
a Recovery-only update) in `next_authority.qnt`; the
multi-scope recovery in progress; pack page format; Coverage encoding past
one page; Apalache bounds for the two models; the Recovery Code test
vectors.
