# Isolated generic member direct-Commit author (design candidate)

No product registration, no storage write, no pin change. A real promoted
non-authority writer holds its own recipient key and signing key. The
source is the existing bounded generic membership receipt (maximum four
leaves), not an invented scale writer or newest-provider discovery.
The receipt has already independently verified an Authority's exact
current member state and signed Anchor; the writer input carries a public
initial description with no authority private identity, plus explicit
expected accepted pin and its own DeviceID/Identity. The caller must supply
the actual accepted pin; old receipt with matching old expected pin is not
a newest-head guarantee. Wrong expected pin, old selected Commit Anchor,
foreign workspace and missing/corrupt exact roots fail closed.

Reopen public initial Genesis/Grant and exact current signed Anchor
from actual local OCI. Existing selected seat/card/tree/roster proof plus
the writer's own recipient identity must prove active Read+Write and
the signer public key must match that very card. No supplied booleans
or authority signer/recipient key. For the first non-authority slice
the authority actor, pending rekey, recovery/Previous/nonopaque/merge/
late-origin and historical creations are unsupported. No implicit
upgrade of any read-only observation into writer evidence.

The selected actual current Commit roots are explicitly enumerated,
their signed author/card, exact current Anchor, scope, Changes and every
dependency independently validated using the existing whole-Commit
worklist. Every chosen Commit must apply; pending/duplicate/old/missing
roots cannot be silently ignored. For this narrow typed direct edit each
replace/delete requires the single exact current non-tombstone version
of its Artifact and one explicit observed VersionID. An old superseded,
unestablished, tombstone or conflicting base is refused (explicit future
conflict-resolution API is separate). Creates use fresh random creation
nonce and no caller artifact ID. A whole request may contain distinct
create/replace/delete edits, preserving signed order. No partial plan or
signature on bad request/observed base.

Full targeted old material is reopened and checked through exact own
Snapshot or exact introducing selected Commit locator, not any global
blob lookup; shared aggregate read budget across targeted replace/delete
values. Unrelated replayed values are authenticated descriptors only,
not claimed fully read. New opaque inline/blob data is bounded before
allocation, random per-blob DEK and standard chunk encryption, exact
canonical Changes encrypted, one writer signature on whole Commit, one
immutable root and typed returned VersionIDs. Keys/plaintext never
returned; new material validation precedes signing. No own pin or outbox
update; actual synthetic publication is external test-only for readback.

The provisional local resource preflight bounds selected roots and edit
counts (at most 4096 and caller replay/payload budgets), aggregate new
material bytes/chunks and estimated plan bytes before encryption. The
configured record-size upper bound and descriptor-manifest byte upper
bound must fit before calling Sign, deliberately conservative near a local
plan limit. This does not redefine a normative protocol maximum. The
actual signed record, encrypted Changes and root are still checked against
the original byte/item bounds. Current view is only the exact accepted
Snapshot plus explicitly supplied, independently applied current sources;
no inferred absence of unseen concurrent edits, no authoritative global
listing. Separate generic direct path only; no scale promotion,
cross-term/recovery, nonempty merge/Previous or late import.

The new whole Commit also reserves one additional Commit and its entire
edit/observed-dependency count within the same local replay budget as
the accepted Snapshot and the actual supplied selected roots. Remaining
version/dependency allowance comes from the existing pure worklist after
registering the supplied roots; it is not a second authorization source
or a duplicated approximate accounting rule.

Actual bounded loopback OCI fixture: two admissions, then an actual
single-device writer promotion. Before promotion an own-key member
write is refused. After promotion the member signs a two-create
Commit and then one three-edit Commit (replace A, delete B, create D)
with its own signer only. The second plan reads 6 manifests and 22
blobs, signs once, and does not publish. Test-only publication and an
independent read-only recipient verify all three surviving opaque
values, exact ordered observed versions, and B's tombstone. A separate
pair of actual concurrent replacements proves stale and conflicting
bases refuse. Correctly signed bad material digest and key, missing
owned chunk (despite global blob availability), corrupt transport,
role/card/workspace mismatch, duplicate/old/unknown source and
individual resource-budget failures all refuse before signing. Pin and
outbox remain unchanged. This is the small generic membership fixture,
not scale writer promotion, an installed application, or live GHCR.
