# Current-known observed-version projection (test-only)

The old source's signed observed list cannot be widened to include
a new winner found after a cut. Base resolution from retained evidence
is separate: an old version can still be a known base while no longer
known to the reader in the current epoch. This experiment independently
authenticates the actual same-term direct source, opens the exact
current signed Snapshot, then verifies the explicitly selected
current direct Commit roots and their writer signatures/Changes AEAD.
Run the whole-Commit dependency worklist on those actual records.
Derive the selected current known identities from authenticated
Snapshot versions and outputs of every successfully applied whole
record, including those already superseded, not just the live view.
No history or Previous inference. Partition each signed edit's
Observed list into established and unestablished exact VersionIDs,
preserving original edit and relative list ordering, introducing no
new IDs. A pending multi-edit record establishes none of its outputs.
Missing/invalid selected object, budget, source or context rejects
the complete observation, not a partial result. Unestablished
means not established by this supplied selection, not proven globally
absent. No writable experience, actual import, replay of the old
source, permission, source material copy, BaseKnown or newest discovery.

An exhaustive 64-mask ordered-partition test compares every membership
pattern of six original IDs and unrelated known IDs; no version is
added, lost, duplicated or moved out of original relative ordering.

## Actual local regression

The candidate's existing new-person scale admission author supports
at most one Commit and one history edit per nonempty cut. An initial
attempt to put two separate creations in one actual admission failed
the explicit existing guard (invalid artifact change), not a projection
test failure to suppress. To isolate this projection, seed A0 and B0
as genuine creations in two separate actual admissions. General
multi-Commit/multi-edit cut author/verify/material/history support
remains a distinct beta implementation gap.

Under the resulting actual seq2 scope, author and publish these
synthetic signed direct records: W1 replaces A0, W2 replaces W1,
a pending whole two-edit record P has one known A dependency and
one unknown B dependency, and an un-applied two-edit source observes
[A0, W1, P.A] and [B0, P.B] in signed order. Also author a competing
independent W3 from A0. In the selected current W1/W2/P view,
both W1/W2 apply regardless of selected order, and P is pending as a
whole. A0/W1 and B0 are established; P.A/P.B are not. W1 remains
known despite W2 replacing it. Each of the two selected order checks
uses 9 manifest/32 blob GETs on the local fixture. Omit W1 from
the selection: W2 and P both pending, only A0/B0 established
(8/30). Corrupt or remove W1's actual manifest following other
selected reads: no partial projection; insufficient Commit/dependency
budgets likewise reject. These are individual read operation counts,
not admission performance.

The next actual admission cut explicitly includes only competing W3,
consistent with the existing one-Commit author limit. Independently
verified actual live view has W3 and B0; the old signed two-edit source
is unlisted in the actual immediate successor's Coverage. At the new
current Snapshot, no selected current Commits, the source establishes
only B0 and none of A0/W1/P.A/P.B (7/26); it never substitutes W3
for its own observed IDs. The old W1 supplied as a current selected
root is rejected because its signed Anchor is different. No
actual import or application of this source, no completeness claims,
same-term explicit known witness only. Every projection call checks
unchanged local pin, outbox absence and provider publication counters.
