# Candidate actual local member Begin/Resume composition (local candidate)

Separate member-only imperative service, no authority pin/outbox,
v1–5 state or current app default. Scope and exact prior public
witness + own member identity provided explicitly per operation;
no retained signer or private key. Existing local store holds its
same cooperating lock through pending existence check, actual
prepared member/one local signature, exact atomic stage/readback,
same exact immutable local publication and current fresh physical
completion proof plus exact raw CAS cleanup. If pending exists,
a competing Begin refuses *before* any additional signing. No
nested store lock: bounded root-relative storage and completion
primitives reused. A callback may not reenter its own Store.

Begin creates one actual protocol Commit signature + one existing
domain-separated local intent signature. Only after exact staged
file/readback does it call actual loopback publication. Resume
takes no signer parameter or new plaintext edits; reload untrusted
bounded signed raw, independently reconstruct actual member
role/recipient and exact prepared selected source/intent, compare
verified raw bytes before publishing, no rewrites if exact root
already present; fresh independent actual verification again
creates matching member completion proof and then cleanup. Public
root descriptors explicit, no global discovery or latest claim.
Actual publication status alone does not authorize removal.

Typed low-level states: Completed only after exact observed
publication and successful cleanup; PendingUnknown if actual
publish/readback/cleanup unresolved; ReviewRequired for stale
accepted position, malformed/missing prerequisite or other
pending recovery issue; Conflict before a different new Begin;
NoPending only when verified local pending absent (not an
assertion of a completed remote operation); StageUncertain if
local stage interrupted after preparation without known publish.
The service returns internal exact locator/VersionIDs only for
typed result, not unredacted UI-facing data. No new sign on
Resume. Existing app product registration and installed real GUI
not part of this slice. Whole-local-state rollback/power-loss
guarantee excluded, actual OS process death only fixture boundary.

Actual focused race test: two cooperating concurrent Begin calls
against one real local Store, inject real missing-blob unknown,
one two-signature intent staged, other conflict before sign.
Stale Resume retains exact signed bytes, fresh reopened Store
with independently checked public scope and own recipient
retries identical root with no signer, clears after observed
completion, subsequent NoPending creates no work. Separate
parent-authenticated signed synthetic second intent mechanically
staged by a real child process exiting after atomic replace
(test-only fixture hook, no child remote authorization claim);
fresh actual service Resume reads/rechecks it, actual loopback
accepts immutable root then returns error, exact pending remains,
fresh new service Resume independently reads complete root with
zero HEAD/POST/PUT/sign and exact cleanup. Authority pin/outbox
unchanged; no normative cold public-witness discovery or real GHCR.

Focused race evidence: concurrent Begin produced one two-signature
intent; fresh partial Resume GET23 manifests/62 blobs, HEAD4,
POST1, blob PUT1, manifest PUT1, no signer. Child-staged second
operation post-accept fresh Resume GET27 manifests/80 blobs, zero
HEAD/POST/PUT/sign. Separate cancelled-after-second-signature
before-stage fixture left no pending and made zero provider
writes; StageUncertain intentionally does not claim remote
completion. Three actual focused race cases passed in 18.601s.
