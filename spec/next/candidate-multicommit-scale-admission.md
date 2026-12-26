# Multiple direct Commits and edits in a new-person scale admission

The isolated next-protocol candidate formerly limited a nonempty scale
admission cut to one direct Commit and its history summary to one
non-deletion edit. This slice generalizes the actual new-person
scale-admission authoring, pending independent verification, local
issuance service and published independent readback path. It does not
activate the current product. Unchanged existing ReplayBudget limits
selected Commit count (before cloning/reading the selection), replay
versions and dependency work. No new default budget or provider
acceptance cap. Each selected Commit's exact own root, current Anchor,
writer/card signature, Changes AEAD and complete whole-Commit replay
are verified; all selected records must have applied once, not
duplicate/pending or foreign-Anchor records. Snapshot and Coverage
are independently verified against actual replay, with exact typed
version identity, no new source, merge or unverified tombstone drop.
A newly introduced live value's material is taken from its exact
authenticated introducing Commit locator, mapped by StatementID,
never index zero, unrelated Snapshot or globally available chunk.
Old live Snapshot values keep that Snapshot locator. Aggregate
material/chunk/plan budgets remain; each live referenced blob is
fully checked and the new Snapshot root independently owns its exact
unchanged encrypted chunks. A superseded value's material is not
claimed to have been read back if no live candidate references it.

A new-person cut rotates the existing reader data key as before. Its
Snapshot and history index use the new key. The single history page
for a nonempty cut uses the actual preceding audience key. The page
contains the covered direct Commit groups sorted by statement digest,
each signed edit in its original order, including set/delete,
exact authored counts and the actual signer. The existing previous
same-audience link is retained when applicable. Its optional reported
time is not trusted evidence. The issuer here omits time, and the
independent audit recomputes exact canonical summary except the
reported time value (used only as the supplied encoded field).
Preserve the fixed #932 summary limits: newest suffix of at most
64 groups, at most 1024 described edits, at most 64KiB canonical CBOR;
a group too large alone retains exact count and nil detail, never
partial detail. Drop only a whole prefix of groups and record its
exact count. History limits do not determine valid data acceptance.
The actual replay and caller's local payload/material/pack budgets
remain separate. No display-based authorizations or pruning.

## Actual loopback OCI regression

At a real first admission, seed A0. The following new-person
admission uses three actual signed direct roots (given in dependency-
reverse order): M1 updates A and creates B (4MiB+17-byte blob, two
chunks); M2 deletes A and creates C (8193-byte blob, one chunk);
M3 supersedes M1's A update with inline value. Independent replay
accepts exactly three statements, five signed edits. The actual
published Snapshot has exact M3.A, M1.B, M2.C live and exact M2.A
tombstone concurrent with M3.A; M1.A is superseded. The new
Snapshot root contains all three original immutable blob chunk
objects from the two distinct introducing Commit roots, alongside
its Snapshot, index, prior page and one new page (seven objects).
One new encrypted history page has the three exact groups and five
edits; prior page remains independently owned. A separately opened
recipient context uses the new reader's identity and public initial
trust (no Authority private identity passed) and exact accepted pin.
It verifies all three live values' full byte counts/digests and the
two fetched chunk counts, sees the exact tombstone, and cannot open
the preceding-audience history page. The continuing old authority
can independently decrypt/audit the page and exact Coverage.

Pending dependency, duplicate selected root, wrong signed Anchor,
over-budget selected count (before provider reads), missing root,
and a separate exact physically valid root missing C's referenced
descriptor despite its blob existing in the registry are rejected
before issuance, no mutation. A synthetic alternate cut changes an
encrypted group edit count, re-encrypts the old-audience page and
new-key history index and re-signs the Anchor; actual Snapshot and
Coverage bytes remain identical. Independent pending verification
rejects specifically the history mismatch. No gate weakening.

A real local issuance upload interruption preserves exact pending
ciphertext and the previous durable pin. Close/reopen the store,
independently reconstruct the previous single-Commit admission
authority from actual genesis and actual prior published cut, and
retry via the local service without a signer. Omitted selected input
is rejected before publication, preserves exact pending/prior,
and does not write. The correct retry publishes and independently
reads back the exact selected cut, advances the pin once and clears
outbox. Subsequent actual history/recipient observations verify
unchanged state/provider publication counts.

Focused local race-run operation counts, not GHCR or a full
admission-cap comparison: valid author GET9 manifest/32 blob,
positive independent pending GET9/27, separately generated/audited
bad-history negative GET14/43. Correct interrupted resume alone
GET21/81, HEAD21, POST12, blobPUT12, manifestPUT3. These exclude
other fixture setup, failed attempts and old coverage/material
operations; do not sum them as a production admission latency.

Independent manual CBOR vector plus pure exact limits: 65 one-edit
groups become 64 groups/omitted prefix1 (6128B); exactly 64 groups
and 1024 described edits all retained (28784B); 600+500+1 edits
drop the first complete group; a 1025-edit group keeps count1025
and nil detail rather than a partial list. Count-only construction
avoids duplicating the oversized edit list and produces exact same
bytes as normalizing a full supplied group. A second real local
new-person cut with 65 signed direct Commit roots accepts all 65
live identities and Coverage statements, while its one summary
page keeps the newest 64 ordered groups and omitted prefix1. This
fixture explicitly sets replay maxCommits80/maxVersions128/
maxDependencies256, payload maxItems8192 and root budget96;
ordinary/default settings are unchanged. The pure oversized group
boundary is not a claim of a 1025-edit real network cut.

## Remaining scope

No live GHCR writes or deployment. Current app/default CLI/GUI
unregistered. Only the candidate new-person scale admission path
generalizes; same-person v4 selection, removal/rekey, ordinary
incremental Cut and cold bootstrap retain their existing limitations.
The interruption test reconstructs the prior single-Commit state,
not cold discovery/reconstruction of completed multi-Commit history.
The candidate's independent local 64-sequence/read-history authority
receipt limitation remains, distinct from the normative 64-group
display limit. Direct signed edits only (no Origin/import).
General previous-value merge handling, tombstone expiry, longer
term/recovery/GC, complete product discovery and integration,
Windows/Mac deployment remain separate. This is actual isolated
candidate implementation rather than proof of beta readiness.
