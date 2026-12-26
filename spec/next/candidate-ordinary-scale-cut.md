# Local isolated next-protocol ordinary scale Cut candidate

The experimental scale authority API can prepare and independently audit an
unchanged-membership, unchanged-key, nonempty same-epoch Cut from current
direct opaque edits. It uses a reopened accepted scale receipt; it is not a
new authority or newest-head discovery mechanism. The writer signer is
checked against the actual authority card; selected signed Commit roots are
individually read and verified against the current Anchor. Pending records,
invalid/missing objects, duplicates or an over-budget list stop the whole
Cut. It copies each live chunk from its exact authenticated introducing
root, carries encrypted history, computes the applied whole-Commit Coverage,
and introduces only the new signed Anchor into the control root.

The independent audit checks same-term exact successor, Horizon, unchanged
Root/generation/Roster/Seats/Tree/Paths and empty Recovery, same authority
role, scope-key and root-key fingerprint, deterministic Skip list, whole
selected replay and exact encrypted Snapshot/Coverage/history. It verifies
actual three-root inventory and all live material using the exact signed
object IDs and OCI descriptors; no retained root can be substituted with
an ambient blob. The returned opaque receipt is evidence only; this slice
does not modify a local pin or perform writes. The existing membership
candidate still has its own separate constraints.

## Retention boundary

README.md's Coverage section (lines 386–410 at the current upstream
specification) defines the horizon as the oldest retained coverage
boundary. It states that the Authority moves it only past what is no
longer needed, after planning necessary deletions; valid tombstone
retirement requires sole-live status and its own Coverage behind that
horizon. The ordinary candidate deliberately preserves the previous
horizon (or uses the genesis predecessor if none), introduces no Deletions,
does not expire sole tombstones, and keeps coverage roots available. It
rejects old sole tombstones, Previous, imports and unsupported merge modes
rather than claiming a general retention or deletion proof. Existing
concurrent edit-delete candidates remain independent.

## Explicit limits

No product default activation, CLI/GUI endpoint, local atomic
issuance/outbox, real GHCR write, direct public author API for arbitrary
nonempty edits, merge engine for dotenv/text, Previous, late import,
membership/removal/rekey, recovery, emergency/cold bootstrap, GC or
provider retention guarantee. Current known owner routes remain explicit
candidate-local inputs and the bounded historical fixture limit 64 is
not a product retention target. Measurements, once validated, refer only
to synthetic loopback OCI requests and not hosted registry latency.

## Actual local fixture evidence

From the actual first admission (sequence 1, generation 2), three
signed direct current Commit roots containing five edits produce
ordinary sequence 2: A winner plus a concurrent A tombstone, 4 MiB+17
byte B in two chunks and 8193-byte C. A second actual ordinary Cut with two
direct creations produces sequence 3 and five live values plus the
same exact tombstone. Both cuts retain the genesis horizon, same generation,
unchanged signed keys, and precisely one new control object (Anchor).
Independent readback verifies exact Coverage/history Statement IDs,
whole group edit counts, material hashes and sizes, and exact retained
chunk ciphertext from introducing roots into both new Snapshot roots.
History grows from the initial admission page to 2 then 3 pages; the
first new page has no prior page in its audience generation and the
second links exactly to the first. A separately authenticated continuing
non-author device with its own private identity and public initial
description (no Authority private key) opens all five full materials and
the new same-audience history page; the existing new-person admission
negative still denies previous-audience history.

Actual synthetic loopback counts (manifest/blob GET; separate
operations): first ordinary author 8/25, new Snapshot 7 objects; independent
ordinary readback 11/38 then 11/37. Counts are local fixtures, not a
complete issuance lifecycle, hosted GHCR behaviour or latency, or evidence
of 60/1000-admission scaling. Explicit fixture material budget supports
the three/five live values without changing product/default constraints.
Pending, duplicate, wrong-epoch, over-count, correctly signed
advanced-horizon variant and partial publication/missing new data roots
are rejected without a pin receipt. Original durable local pin and
outbox remain unchanged after both proof-only cuts. Focused pair
race passed 9.854s (original multi-admission and new ordinary case).
