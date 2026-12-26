# Candidate current-checkpoint reopen after GC (design proposal)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This is a non-normative implementation plan, not a new wire format, current
acceptance proof, or production activation. The existing bounded cold
historical-witness experiment remains useful for auditing a fully retained
fixture, but cannot be the post-GC restart algorithm.

## 1. Existing specification and implementation gap

The retention table in `README.md` (Discovery and cache / Retention) keeps
Root, Grant, Anchor records and administrative roster/seat/tree/path packs
and device cards. It does **not** retain answered Join requests, all old
Snapshot roots, all Coverage roots, every Commit, or every old data key.
Join requests survive until the Authority answers and the next deletion
plan; Snapshot roots are current/previous only; Coverage is bounded by
the horizon. Therefore an algorithm that replays every old admitted Join,
old Snapshot and Coverage to reconstruct a current authority receipt
cannot remain correct after the specified GC. Making those objects
permanent would contradict the stated storage objective.

The specified starting point for a new device is the newest Anchor under
a verified Root chain and current Grant; for a previously pinned device,
catch-up is the current Anchor and its authenticated skip path to that
pin, plus the **current** roster/selected seat and key path. See
`README.md` Trust plane, Snapshot audit, History list across cuts, and
Discovery and cache; `keys.md` Catching up; `next_catchup.qnt` and
`next_keys.qnt`. Old data keys and intermediate rosters are not required
by that path. A new or skipped device that did not hold the previous
Snapshot cannot perform that cut's audit; it reads and checks the actual
current Snapshot's keyed audit digest. Coverage before the horizon is
unknown, not evidence of absence or rejection.

The candidate implementation presently has a different proof shape:
`candidateScaleAuthorityReceipt` requires a complete in-memory array of
all Anchor references/verified statements/owner locations through its
sequence, a genesis-derived membership inventory plus additions, history
and retired-device state. It is an excellent fixture verification result,
not a persistable trusted pin or proof of the above compact starting
point. `ReconstructScaleStatusSession` replays a bounded exact supplied
historical witness and honestly fails if needed historical roots are
gone. Never manufacture a `CandidateScaleAuthorityReceipt` from a local
CBOR pin or a signed current Anchor.

## 2. Keep trusted local state, signed records and remote discovery distinct

The existing local `CandidatePinState` carries exact workspace/scope/device,
Root/Grant/Anchor references, term/sequence and local generation. Its
decoder validates shape. It is not a MAC, a proof of possession, a proof
that an observed revocation baseline is complete, or an anti-rollback
counter.

The specification's trust model uses the device's own pin and observed
revocation state. The storage adversary cannot rewrite *trusted local*
observations; that is a precondition, not achieved by checking a local
CBOR checksum. Re-fetching a valid old signed Anchor cannot by itself tell
whether the device previously moved past it.

For the first implementation slice, take an opaque already accepted,
in-process trusted pin witness (e.g. the live prior independent proof)
and independently reopen current signed checkpoint under it. This tests
the post-GC **read** algorithm without inventing disk trust. Keep its
proof type distinct from the full historical authority receipt and
publication input. A zero-value pin or merely deserialized pin is not an
accepted witness.

For actual restart, the persisted trusted-state contract still needs
explicit review:
- bind the exact current Root/Grant/Anchor and local generation, accepted
  recovery-review decisions, current/observed revocation baseline and
  rules version to the local device/state; store atomically with the pin;
- retain for each device/right the revocation evidence and approval
  baseline that the device really observed, including suspension and
  previous active approval; preserve unknown rather than fabricate an
  empty complete baseline;
- a device-key signature or authenticated local envelope can detect
  corrupt/untrusted edits if its verification key and context are
  trusted; it does **not** prevent replay of an older valid envelope.
  Do not claim local rollback resistance without a separate trusted
  monotonic/external anchor or an explicitly accepted local-storage
  threat assumption. A hardware-backed signing key alone is not a
  monotonic counter. Existing atomic pin/outbox semantics are not proof
  against malicious disk replacement.
- no raw member private keys or past scope keys persisted for this
  purpose; local hardware/identity provider remains owner of its own
  key. Recovery cannot use another member's private key.

If the trusted local state is absent/corrupt/ambiguous, fail closed for
administration and pin advancement. A separate explicit new-device/
recovery workflow may be offered after user review, never silently clear
the revoked baseline or claim a previous pin was audited.

## 3. Candidate checkpoint proof classes

### A. Exact pinned current checkpoint (first implementable subset)

Start from an already accepted current pin. For the initial isolated
slice restrict to the existing same-term/direct-path/single-root authority
profile; reject unresolved normal/recovery cross-term cases, don't infer
that they are invalid in the general protocol.

1. Obtain exact declared Root, Grant, and pinned Anchor control records
   via verified locators. Check workspace/scope/device and exact linked
   object/statement identities, Root thresholds and active Grant; verify
   the actual Anchor signature of the appointed Authority. A historical
   but inactive Grant cannot authorize new administration.
2. Check actual current identity/card, seat index and own seat page.
   Suspended or absent seats cannot unwrap a current leaf: halt read/
   write and offer the explicit Join/reapproval flow. No unrelated
   member keys. Read the verified selected tree/path and scope key,
   current roster index and selected roster page; check read/write
   rights/approval against the applicable accepted baseline. An observer
   who is not Authority never obtains authority proof.
3. For material/state display, fetch only current Snapshot and verify
   keyed audit digest under the actual current scope key. Authenticate
   current history index/pages needed for display; do not claim that
   the bounded window is a complete audit trail. If the device held no
   previous Snapshot/coverage, report cut audit unavailable; don't
   pretend it replayed missing Commits. Missing current required object
   fails, missing retired Join/Snapshot/old Coverage is irrelevant.
4. Return a separate verified checkpoint observation containing exact
   position, identity/role and current state; no automatic pin write,
   new admission, storage deletion or durable authority issuance.
   Never attach an old-history receipt through a cast or caller flag.

Authority-side current member lists are a separate operation. The
selected-role read need not enumerate every roster page. An authority
that actually edits membership needs the complete authenticated current
roster/inventory or a verified paged equivalent, with checked fences,
duplicates, device/leaf/rights/approval invariants; this is a distinct
O(current roster) or paged operation, not part of the claimed O(log k)
signed Anchor catch-up count.

### B. New device with no previously accepted pin

Obtain the genesis reference from the explicit trusted workspace invite/
Recovery Kit; verify every Root update and current active Grant per
spec. A recovery-only Root/Grant encountered in that trusted path requires
the relevant review; do not turn a display-only acknowledgement into a
membership approval. Determine the newest available authenticated Anchor
using the protocol's discovery/name and fork policy (not implemented by
this candidate). No pre-existing per-device revocation observation exists,
so do not fabricate one. The new device must actually be listed active,
hold its current key and pass current role checks; otherwise it remains
waiting for approval. It can verify the current Snapshot digest as above
but cannot audit old cuts, infer previously revoked rights, or classify
pre-horizon Commits. It must not silently adopt an existing local pin
identity or replace one belonging to a different device.

### C. Existing device catching up to a later Anchor

Start from the exact trusted earlier pin and its observed baselines,
then independently verify the active current Root/Grant and candidate
current Anchor.

Within a term, the greedy skip path takes the greatest skip that does
not land below the pinned sequence. Verify every fetched record's
signature, Grant/term/sequence and exact linked statement. The normative
`keys.md` bound is at most ceil(log2(k)) + 1 signed records for k missed
Anchors, excluding discovery, Root/Grant chain, actual data reads and
retry after malicious/missing transport evidence. For k=0 require exact
same-position signed body; no advancement. A different statement at
the same position is a fork. Alternate valid signature envelopes over
the same body are not a fork; preserve exact referenced object checks
without misclassifying envelope variation. No full historical roster or
old Snapshot replay. Test actual fetched signed records/counts for
k=1,2,3,63,64,65,1000 separately from current-state object/byte counts.

Across terms, verify every crossed Grant (O(t) for t crossed Grants)
and required signed continuation/skip links. A Recovery-only Grant
requires its own review even if a later Grant is device-signed.
Normal handover base descending from the pin preserves the observed
approval baseline; a skipped base needs explicit review and first
Anchor baseline, never auto-returned rights. Emergency first Anchor
membership must match the Root-approved digest. Recovery review decides
administrative trust, not re-admission.

Read only the current selected seat/path/roster for ordinary access.
For each previously observed revoked device/right, compare the actual
current active approval to the retained baseline according to verified
path/review/Root-emergency rules. Losing write preserves read; losing
read removes write. Same baseline is not reinstatement. Baseline absent
or ambiguous means unknown/review required, not approved. No claim
about revocation events the device never observed. If current own seat
is suspended/no leaf, halt before decrypting anything else. Test same
approval refusal, explicit changed approval on verified path, distinct
read/write revocation, skipped-base/recovery review, suspended seat and
missing baseline, no silent acceptance on incomplete evidence.

Verify current Snapshot/HMAC and retained display history; only a device
that actually has required previous state and Coverage can audit that
cut. Coverage outside its retained horizon and missing old Commit
classification remain unknown. Do not treat old Snapshot disappearance
as a fork, nor silently drop evidence from a retained exact root.

## 4. Storage and implementation boundaries

The candidate flat OCI profile currently receives exact internal
descriptor bindings; SHA384 semantic identity and SHA256 transport
descriptor are checked separately. Administrative roots retained by
the spec provide possible provenance for current retained packs, but
finding their exact owner without a historical supplied map requires
the unresolved durable authenticated directory/dual-content locator/
provider retention contract. A signed object digest is not proof that
a particular OCI root still owns it. Do not use a global registry
search or assume GHCR retention/deletion behavior beyond public
documentation. First fixture can use exact supplied known bindings;
fail missing required descriptor/object. Neither the prior bounded
historical recipe nor the pending local checksum is a new discovery
protocol for the product.

The existing full-history candidate issuance structure also builds
expected skips from the full array of old Anchors and its membership
inventory from original verified additions. Authority authoring needs a
new, reviewed current-checkpoint authority witness: exact active Grant,
verified current full/paged roster and applicable revocation/review
baseline; authenticated sparse skip/owner lookup; current Snapshot/
Coverage/history context; real signer identity; explicit retained
window and history constraints. It is not safe to convert the above
read-only checkpoint observation directly into a publication receipt.
Implement and test issuance migration separately from read lane. Preserve
the existing checks during transition.

## 5. Proposed sequencing and deterministic acceptance evidence

1. Exact pinned read-only checkpoint reopen from an accepted live pin
   witness, same term only. Real synthetic signed Root/Grant/current
   Anchor and actual correct identity, current scope selected role and
   Snapshot/HMAC. Delete old Join + old Snapshot/Coverage from the local
   OCI fixture while retaining required administrative/current objects.
   Compare exact current displayed state before/after; measure read
   requests separately from full historical replay. Missing or corrupt
   required current root, wrong identity/Grant/position and forged
   local pin fail. No publication API accepts the new read proof.
2. Separate authenticated sparse same-term skip proof and request-count
   tests, including same-position fork vs same statement/envelope
   differences, stale or incomplete link, and no intermediate data
   reads. Cross-term and fork-review decisions remain separately
   bounded.
3. Explicit local trusted-state design, revocation/recovery baseline
   retention and atomic restart boundary; obtain spec owner decision
   regarding local tamper/rollback threat. Test corrupted/rolled-back
   local state, actual process loss and recovery-required cases.
4. New-device and cross-term paths with exact current activation,
   recovery/handback review and rights-by-baseline rules; separate from
   authority mutation.
5. Authenticated current authority inventory/skip and owner provenance
   migration, author new admission/cut from that evidence, actual
   provider-independent local write/readback and crash recovery. Only
   then consider default CLI/GUI integration and real native GUI tests.

No live GHCR mutation, no existing application activation, no extra CI
runner, no unreviewed CDDL/signature changes, and no production performance
claim result from this design. The existing candidate full historical
fixture remains valuable proof/audit when its exact retained objects
are available; it is explicitly not the operation above.

## 6. First isolated A read fixture (implemented evidence, not restart)

The separate opaque `CandidatePinnedCheckpointWitness` projects an
already independently verified live authority receipt to exact pinned
position, accepted own-device membership baseline and verified
administrative owner references/proofs. It does not retain historical
intent, old Snapshot/Coverage/Join content, full authority membership
inventory or a receipt usable by issuance. The first profile is the
existing same-term genesis-Root/direct-path authority identity only.
The local runtime checks its actual accepted pin before/after the
operation. The core selected-role reader verifies Root/Grant/current
Anchor at the witness's exact sequence, current identity/seat/tree/
roster and Snapshot keyed digest, authenticated history **index**, and
an optional selected full material's actual plaintext digest/bytes.
It does not read or audit earlier cuts, classify pre-horizon commits,
assert complete historical display, perform membership changes, or
prove newest-head discovery. The witness retains verified administrative
owner proof references from the accepted process; there is no cold
persistence/owner-directory claim.

The actual local OCI fixture creates and publishes a signed genesis,
two-chunk blob and one authenticated reader admission, independently
verifies current readback and commits its local pin. After making
four historical roots (answered Join, covered Commit, previous
Snapshot and old Coverage manifests) unavailable, the selected
material still authenticates and decrypts the exact original two
chunks with matching SHA384 and byte count. Measured post-GC read:
5 manifest GETs and 15 blob GETs, including full material, no
publication or local pin update. Wrong identity/Grant, an exact
different signed same-position Anchor reference, stale expected pin,
zero witness, synthetic unknown/revoked own baseline, unknown
material, missing required current chunk/Snapshot/Anchor all fail
closed. The same-position negative checks mismatch against an
already accepted exact pin; it is not global fork discovery or
a verdict about alternate valid signatures of one statement.

## 7. Separate sparse exact signed-link reader (candidate)

The existing pure `CheckSameTermPath` already checks the greedy path and
its exact linked object/statement IDs, including same-statement alternate
valid envelopes and a distinct statement at the pin position. The new
read adapter does not change that verifier. It takes an already verified
Anchor/Grant witness, actual exact declared Grant locator, a separately
provided immutable known Anchor locator index and an explicit candidate
target reference/sequence. It re-reads the exact signed Grant under the
existing checked Root/previous Grant, plus the actual Authority card.
It then fetches only the target Anchor and the greedy linked Anchors,
checking each actual signed record, expected sequence, exact reference
and greedy link before the next read, and calls the existing path
classifier on the resulting proofs. Missing/malformed links are errors
(unknown relation), not a fork verdict. No key tree, roster, Snapshot,
Coverage or historical Join is fetched by this operation.

The local known-locator index is bounded and must map exact record refs
to exact Anchor-control locations; it is neither discovery nor a
normative authenticated durable owner directory. The target is a
candidate supplied by an internal resolver, not a verified newest head.
Prior accepted Root/Grant trust and active-Grant decisions remain outside
this link observation; it never authorizes rights, records a review,
moves a pin, publishes or prunes.

The independent fixture signs an administrative chain using real signing
keys. For each k (0,1,2,3,63,64,65,1000) from a nonzero pin, only the
greedy path's roots plus exact Grant/card exist in the read-only loopback
registry. Actual fetched signed Anchor records and manifest/blob GET
counts are checked against the path bound; the separate Grant and card
read count is not disguised as Anchor data work. Actual missing linked
manifest, missing exact locator, wrong signed link/sequence, distinct
statement at the pin and alternative valid same-statement envelope are
separate outcomes. This is fixture link verification, not a native GUI,
cross-term catch-up, durable restart or provider discovery benchmark.

Observed actual reads (the local registry contains only that exact
path; no data-plane state and no live provider):

| missed Anchors k | signed Anchor records | manifest GETs | blob GETs |
|---:|---:|---:|---:|
| 0 | 1 | 2 | 3 |
| 1 | 2 | 3 | 4 |
| 2 | 2 | 3 | 4 |
| 3 | 3 | 4 | 5 |
| 63 | 7 | 8 | 9 |
| 64 | 2 | 3 | 4 |
| 65 | 3 | 4 | 5 |
| 1000 | 7 | 8 | 9 |

In this fixture each link clears the highest set bit of k, so it fetches
exactly popcount(k)+1 signed Anchor records, including the final record
at the pin position. The separate actual Grant and card add one manifest
and two blobs. All other HTTP methods = 0. This measurement excludes
acquisition of the exact known locator index and prior accepted Root
proof. The independent chain signs 1,018 actual Anchors for the 1,000-miss
case; only the seven required Anchor manifests are available to that
reader.

## 8. Revocation baseline questions before a new pin can be accepted

Do not convert `ObserveSuppliedApproval` (the existing plaintext-only
classification) or a signed sparse link proof into authorization. The
two models cover different aspects and a real sparse implementation
must make their shared observable contract explicit.

- `next_authority.qnt` models read/write as separate rights and computes
  `nextRevoked`/ghost `oracleMove` across actual membership transitions.
  On a skipped-base review it keeps the old observed revocations and
  rights dropped at the new first Anchor; only emergency Root-approved
  membership can remove the held revocations at adoption. Subsequent
  explicit additions count after a verified new pin.
- `next_keys.qnt` models per-device active/suspended/removed status,
  approval tokens, and `catchUp` from current roster alone. Its
  `reviewedHandover` resets `baseApproval` to the first term value,
  ignoring token redraws at that handover; subsequent explicit
  re-approvals count against that baseline. The exact sequence of
  review/first-Anchor adoption vs later re-approval and the per-right
  interpretation must be reconciled, not silently inferred from one
  model.

The application wire has person-level rights, device-level approvals.
A writer-only revocation keeps read access. A rule must state exactly
which active device approval tokens are refreshed when a person's
write right is explicitly restored, and which changes (unrelated
device addition, rights change, suspend/resume) cannot masquerade as
re-approval of a different observed revoked right. The device-only
`next_keys` comparison alone is not the proof of the per-right
`next_authority` invariant. Until reviewed, keep typed observations
such as unchanged/changed/baseline unknown, not an automatic grant.

A candidate persistent observed-baseline shape would need exact
workspace/scope/device, accepted Root/Grant/Anchor reference and
generation; typed per-device/per-right entries with known previous
approval and observed revocation position; reviewed transition
decisions; and a rules-version domain. It should preserve the difference
between an observed revoked right, a right never observed, a device
not in the selected page, and unknown/invalid evidence. Removed devices
may no longer exist in the current roster, so regenerating an empty
baseline from current active members is unsafe. This is local trusted
state, not a new signed wire record or an assertion of a complete
global membership history.

There is also a key-availability distinction needing explicit review:
the prose says a skipped-base handover uses the first Anchor's approval
baseline while ordinary catch-up uses only the current tree/data key
and never needs old keys. Permanent administrative roster ciphertext
is not necessarily readable by a device that did not have that term's
first-generation key (e.g. admitted later). Retention of bytes alone
does not establish that baseline. A future design must specify how the
first-Anchor baseline is authentically available to a reviewed device,
or stop/review when it is unavailable. Do not grant access to an old
scope key simply to satisfy a baseline query, and do not treat a
self-declared newer approval as evidence of re-approval after that
baseline. The existing same-term, exact accepted-pin read fixture
does not exercise this exceptional cross-term decision.

## 9. Actual sparse normal handover under the same pinned signing Root

The distinct read adapter uses the same pure `CheckNormalHandover`
and `CheckSameTermPath` classifiers. It requires the actual exact
pinned Grant, the explicitly ordered successor Grant locators,
and an already verified pinned signing Root; it re-reads each signed
Grant under that Root and the required exact previous Grant. Term
numbers may skip; actual linked Grants may not. The last Grant's
authority card and actual signed seq0 Anchor are checked. The old
authority card is read and both exact signed greedy paths (base to
pin, previous to base) checked. A historical base before the pin
requires review, rather than pretending it descends from the pin.
An intermediate Recovery-only Grant retains its review requirement
even when it produced no Anchor. An exact already fetched base
record may be reused within that one actual read operation: a
different linked envelope still requires its exact object.

Observed loopback fixture: term 1 → 4 (device-signed, no Anchor) → 9,
pin seq3, base seq65, previous seq70. The registry contains only the
required exact old Anchor path union, the new seq0 Anchor and the
three exact Grants/cards. Actual verification read 3 signed Grant
records, 9 signed Anchor records, 12 manifest GETs and 14 blob GETs,
no other method. The same-previous-as-base case also checked exact
counts without a duplicate read. Recovery-only intermediate,
omitted/reordered/missing actual Grant, base behind pin, missing
previous path, previous older than signed base, and distinct signed
statement at the pin are separate tested outcomes. The same-term
k=1000 fixture still reads only 8 manifests/9 blobs.

This is a narrower direct-base handover link observation, not a
general multi-term catch-up, newest-head/carry/active-Grant proof,
emergency re-admission, revocation rights, decryption or durable
pin advancement. New signing Roots and intermediate *anchored*
terms that require their own transformations need further proofs.
No normative CDDL or live backend operations.
