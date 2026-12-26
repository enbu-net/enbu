# Full old direct source material / creation horizon observation (test only)

An independent late-source observation can authenticate a genuine old
signed direct Commit and its decrypted Changes and retained coverage
without having verified all external material or resolved its base.
This experiment checks the former and observes only the current Snapshot
and creation-anchor horizon boundary. No production authoring extension,
replay, update, auto-import, approval, persistence, deletion or retirement.

For one explicitly known source Commit root and source Anchor, reopen
the already verified same-term historical control witness and actual
old scope. Verify the direct source signature and Changes AEAD with
the existing implementation. Check budgets across all touched nonnil
values before fetching (request count, aggregate declared plaintext
size, chunk count and fetched bytes, per-pack bound; checked subtraction,
no overflow). For each touched nonnil value independently verify the
entire material: inline bytes authenticated by Changes, or every chunk
from the source's exact own root, with exact descriptor/hash, scope and
Material pack, DEK AEAD, expected ordered size and full plaintext SHA-256.
Metadata has already been authenticated by Changes, and an observation
uses a canonical metadata hash (test-local comparison, not a new wire
contract). Only verified byte counts/digests/version IDs and typed
observations leave the operation, never plaintext/keys/names. Clear
ephemeral source and current value material. A failed value, missing
chunk, budget, overflow or current Snapshot check yields no partial
result for any edit.

Current presence is independently derived from the actual authenticated
current Snapshot, including whether a current candidate has a nonnil
live value. It does not establish an arbitrary observed/base version's
validity or a proposed late edit's merge. A direct creation's exact
Create.Anchor must equal its signed source Anchor, and a canonical
creation ID binds it; if that Anchor is the exact predecessor of horizon, this is a distinct
SuccessorAtHorizon observation, conditional on separate actual retained
Coverage and other requirements. An older source whose successor is
already behind horizon needs review. An in-window creation observation
does not authorize import either. Non-creation edits remain
BaseUnresolved until actual retained version proofs are implemented.

## Actual local experiment

An actual synthetic, signed two-edit creation is authored under the
verified empty genesis scope before any cut, using the existing
normative authoring and AEAD primitives, then withheld until after the
first actual admission. One inline value and one 4MiB+17-byte blob
produce two actual external chunks. All 4,194,343 plaintext bytes
(including inline) and both metadata identities verify; material and
authentic current Snapshot observation uses 6 manifest/29 blob GETs
on the local fixture. The two artifacts are absent from the current
Snapshot. A separately covered original creation is observed present
with a current live value. No assertion of base resolution.

Four independently signed descriptor-valid source/Changes variants
(intentionally wrong chunk order, full plaintext digest, declared size,
and AEAD ciphertext in a canonical Material pack with its changed exact
object ID) are authenticated as direct sources and observed unlisted
in the complete known coverage window, but full material proof rejects
each. These are local test fixtures, not a material authoring feature
or imported writes. Removing the second actual chunk yields no
partial observation after the first full chunk was served (4,240,067
provider blob bytes in the focused race run). Too-small aggregate
request/chunk/fetched/plaintext/pack budgets and a missing actual current
Snapshot also give no partial result. A pure arithmetic test covers
aggregate overflow and nil tombstones. No additional provider writes
or pin/outbox changes from any observation.

Removing the old genesis Snapshot root and pack in the local registry
does not prevent source material and actual current Snapshot verification.
After a second actual admission, the source remains unlisted in the
complete retained known Coverage window at the predecessor-of-horizon
boundary. Both creation anchors return the exact SuccessorAtHorizon
observation with successful full material verification.

The upstream 2a12551 README lines 311–316, protocol.cddl lines 247–253
and next_cut.qnt lines 824–831 (creationAtHorizonImportedTest and
creationBehindHorizonNotImportedTest) agree that the immediately
preceding creation remains conditional when its successor is at the
horizon. This was already resolved in #932 review discussion r4900207215
and commit 6d045aa. The earlier local conservative Review prototype
is superseded; the Late edits summary here is aligned to the existing
CDDL/model contract, without changing the wire or model.

An additional test-only direct fresh creation composition independently
rechecks the actual signed source, retained Coverage and all later handles,
known-chain writer continuity, every full material value, no observed/base
dependency, and exact current absence. At the predecessor-of-horizon
boundary these actual observations satisfy ConditionalKnownPin (not
newest discovery, permission or actual import). The same source at a
third actual admission remains fully readable but its successor is now
behind horizon: Unknown/Review. An already covered source gives a no-op,
including with no material budget, and missing required boundary Coverage
remains Unknown with no material claim. Supplied Handles-only status
also maps no-op; no actual handled import is produced. An actual
current authenticated nonwriter is prohibited, and an authenticated
current writer after an observed historical break or approval change
needs original-author review; missing role evidence stays Unknown.
Those latter classifications have pure boundary tests, not a claim
of an actual scale-writer removal/reapproval fixture.

It says nothing about production GHCR
liveness or retention, newer head discovery, cross-term cases, actual
late import/Origin/Handles or retained base proof.
