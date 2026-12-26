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
creation ID binds it; if that Anchor is older than the current signed
horizon, this test-only candidate conservatively returns review even
when coverage status is still known from the successor exactly at the
horizon. An in-window creation observation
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
boundary, while both creation anchors now precede that horizon and
return a review observation despite successful full material verification.
The distinction is deliberately fail-closed pending the specification
decision. In the current upstream 2a12551 README (lines 311–316), the
creation rule says an import may name an older Anchor "whose next Anchor
is at or after the horizon, so the creation's status is known". The
Late edits Acceptance wording (lines 587–590) instead describes a
creation "from an Anchor between the horizon and its own". At the exact
predecessor-of-horizon boundary these descriptions need reconciliation.
This candidate's conservative review observation is not a claim that
the boundary creation is normatively invalid. No actual import is
performed while the boundary rule is unresolved.

It says nothing about production GHCR
liveness or retention, newer head discovery, cross-term cases, actual
late import/Origin/Handles or retained base proof.
