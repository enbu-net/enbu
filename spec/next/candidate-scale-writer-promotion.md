# Candidate scale single-device Write promotion (isolated proof candidate)

Scope: the exact in-process verified same-term scale authority proof,
one currently active single-device reader, and local candidate transport.
This is a roster-only change with no selected Commit/Join. No product
activation, new wire format, publication or durable issuance/pin. The
readback returns a distinct opaque authority proof, **not**
CandidatePinReceipt, preventing accidentally qualifying as old v3/v5
issuance. It is not a canonical cross-device discovery proof.

Explicit target: prior accepted position, PersonID, leaf slot, DeviceID,
and exact current ApprovalID. The authority signer must be the actual
verified card and the target must be active, read-only and in the
verified membership inventory. A fresh approval is generated; the
existing strict page editor verifies the sole target and changes only
its rights and approval. The normative per-person rights and fresh
reapproval are respected. Multi-device reapproval is not inferred:
a genuinely admitted person with two active devices must be rejected
by this first bounded writer. Existing authority, key generation,
scope key, tree, seat/path index and retained horizon remain exact.
The changed roster page has a fresh page key and every other signed
index entry retains its exact ciphertext ID and page key. Exact old
material ciphertext/History index is carried; Coverage is empty.
No pruning or old-root retirement. No invented provider retention
guarantee. Nonempty opaque prior state subject to the same deliberately
conservative local Previous/merge/sole-tombstone guards as ordinary
Cut. No pending rekey.

Independent actual readback uses the same exact verified owner
provenance and checked new root descriptor inventory as scale
admission, verifies signed predecessor/skip/horizon, unchanged
scope keys and roles and the exact one-page delta; all introduced
objects must be consumed. This includes the granted writer's actual
selected card and active rights proof. Recipient possession is a
separate own-key read in the fixture; authority does not have nor
need the member's secret. Fresh root absence, wrong signed position,
stale/mismatched selection, already-writer and multi-device reject.

## Later writer core (separate not implemented)

Project **only** the public immutable exact same-term chain context:
current pin position for known authority, path mode, exact Root/Grant
and signed Anchor chain/ref provenance, exact current Snapshot root
locator, and verified old-root owner locators. No roster membership
inventory, member private identity, authority secret, history names,
raw keys, rekey commitments, or authority issuance receipt exposed
to caller. Separate opaque type constructed from accepted proof; no
conversion into authority receipt or pin. If an accepted scope has
pending rekey, conservatively refuse projection (not attribute to
unverified member); do not smuggle authority-only evidence into a
new entitlement. Current proof in-process only; later normative
locator discovery and cold recipient trust remain unresolved.

Reuse the actual strict owner-route preflight by extracting a pure
internal chain/provenance parameter, rather than constructing a
fake authority receipt. Start fresh actual local OCI session, reopen
public genesis and current signed Anchor against expected exact
position and locator, separate own-member recipient/key/card proof,
derive current Read+Write from **actual** current signed roster and
own active seat/tree path. No reliance on old membership inventory
or cached role, no caller permission booleans. The member signer must
match selected card. Use shared member writer replay/whole-edit
budget/base/material verification, parameterized by exact Snapshot
locator and supplied current Commit roots; no duplicated or weaker
write path. New opaque edits prepare only; publication, new rollout,
current app migration are separate future boundaries. Then actual
ordinary scale authority Cut independently accepts those signed
member-produced roots and an independent third identity reads the
result; no invented global freshness or merge/late import.

Actual focused local OCI fixture: two independent reader admissions,
a prior generation-3 two-chunk live value, then targeted promotion.
The author reads 6 manifests/26 blobs, introduces exactly 3 control
objects, and writes nothing. Independent physical readback reads
9 manifests/43 blobs; no provider retention claim beyond these actual
selected mandatory reads. The promoted person's own private recipient
identity verifies the same seat and exact positional path, unchanged
generation and horizon, newly active Write+Read with new approval,
identical verified material digest/bytes/chunks, and unchanged old
audience history access. The exact previously owned encrypted History
index, pages and chunk ciphertext are present in the new Snapshot root.
The full signed promotion of another existing reader is refused when
the expected target is the first reader. Wrong selected approval,
slot, person, authority device, stale position, nil input, signed wrong
horizon, partial publication and already-Writer are rejected. The
actual second device of the other read-only person is admitted through
the existing same-person authority author/readback; neither of its
two devices can be used for this single-device promotion. Local pin
and outbox remain unchanged; no automatic authority transition or
adoption by products.
