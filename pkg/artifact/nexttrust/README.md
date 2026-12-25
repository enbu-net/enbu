# Next trust proof slice

This package is a pure verifier for isolated cryptographic and link proofs,
not a persistent repository or a trust-acceptance policy. Nothing in the
existing product imports it.

## Checked

- Root: an externally supplied exact genesis RecordRef, own signing
  threshold and workspace derived from the statement ID; subsequent Root
  number/workspace and exact previous-object reference; independent old and
  new signing thresholds. The same exact card in both eligible sets can
  satisfy one position in each set, once per set. Ordinary device-key
  capacity is enforced by the wire codec independently of actual signatures.
- A proposed strict signature-list rule: every included signature must be
  valid, from an eligible card and distinct by normalized signing key in
  the applicable union of old and new signers; unknown, repeated or invalid
  extras reject the envelope. Threshold counts include eligible Recovery
  Code signatures, but the old Root's ordinary device signatures determine
  whether an update is classified Recovery-only.
- Root review classification is sticky across the proof's supplied path.
  No method records a person's review, approves a Root update, or moves a
  pin. An externally anchored genesis signed only by recovery keys is
  conservatively classified as requiring review here.
- Same normalized key, changed card ID or changed recovery/device role
  across the complete supplied Root ancestry is an explicit unsupported
  error until the identity/role continuity contract is decided. It is not
  silently counted against another card or authorized. Re-adding the same
  ordinary card/role is permitted by this isolated proof. The checked
  ancestry starts at the expected genesis and links every predecessor.
  Only a Root update scans all historical signing rosters once plus the
  incoming roster; Grants and Anchors do not rescan that history for this
  identity test. A future persistent identity index would require separate
  authentication/performance evidence. Ordinary distinct old/new keys,
  shared unchanged cards, re-additions and changed identities across a
  gap are covered by tests.
- Grant: historical signature threshold under the exactly referenced
  checked Root, exact previous Grant link, same workspace/scope and
  strictly increasing term, local Recovery-only classification. Historical
  Root-chain membership and every later Grant's unresolved review can be
  checked separately. This is not current Grant activation.
- Anchor: one signature verified with the exact card appointed by the
  checked Grant, matching workspace/scope and exact Grant reference,
  plus local first-Anchor previous-link shape. Same-term path checking
  follows the prescribed greedy skip sequence to the pinned sequence.
  Every followed reference checks both statement and object IDs.
- Fork classification is only between independently checked statements
  at the specified position. Different valid envelopes of one statement
  are not forks. A missing/mismatched exact object or malformed path is an
  error, not a fork verdict.

The exact reference rule requires the caller to supply the particular
linked object even if it already holds a different valid representation of
the same statement. It may separately verify that representation and
use it as the linked proof. A valid alternative at the final pinned
position compares by statement identity.

## Verification boundary

RootProof, GrantProof and AnchorProof have private state. Zero values
are rejected by proof consumers. They do not grant authority to use a
Root/Grant/Anchor in the product. Additional verified state is still needed
for recovery-progress transitions, observed fork halts, newest network
Grant and owner-review state, general cross-term Anchor handover/rollback and emergency roster commitment,
role/revocation and key-tree/roster authentication, and all authenticated
Snapshot/Coverage/material checks. Only after these are checked can an app
advance its durable pin transactionally. This slice has no such operation.

Tests use synthetic publicly encoded device cards and deterministic
test-only signing keys, not user identities. They enumerate the 15
nonempty union signature subsets against independent old/new thresholds,
and 561 ordered pin/current sequence pairs in a signed 33-Anchor chain.
Malformed lists, unsupported identity transitions, recovery-only paths,
same-statement alternative object representations, exact-reference errors
and distinct same-position forks are tested.

## Carry and observed activation

`CheckCarry` consumes every exact reference in a Root's carry list, with
one Grant per scope, and extends a complete checked carry ancestry. An
older Grant can be carried only continuously; omission ends that carry.
A newly signed Grant from the immediate predecessor Root may replace a
known carry only via its higher verified Grant succession. The Root
statement index is constructed at Root changes. This is a conservative
structural continuity check, not a proof of unseen network observations.

`CheckActivation` classifies candidate eligibility against that ancestry
and supplied observed Grant proofs for its scope. It distinguishes an
observed same-term fork, a superseding eligible term, historical-only
validity, and unresolved Recovery-only review along the whole Grant
succession. It neither records a fork halt nor clears review; an older
term's observed fork must not be interpreted as a halt of a newer term.
No caller can use it to claim all versions have been discovered or that
roster, revocation, or key-access evidence has been verified. These checks
are for Root/Grant transitions, not everyday Anchor or material reads.

## Narrow normal handover links

`CheckNormalHandover` checks the new term's signed first Anchor against
its exact Grant base in the pinned term. The previous link may reach an
Anchor later than the base; each followed link is exact and the same-term
greedy paths are checked independently. A stale base below the pin is
review-required, and an independently verified distinct statement at
that pin position reports a fork. All intervening Grant proofs count for
unresolved recovery review, including a Grant with no Anchor. A base in
another term and emergency membership are explicitly unsupported here.
This is not a decision to accept the new term: observed activation,
revocation, roster, keys, Snapshot, deletion plan and pin persistence are
separate gates.

## Emergency supplied-plaintext commitment

`CheckEmergencyMembership` binds the validated supplied plaintext roster
commitment to the emergency Grant of an exact checked first Anchor, with
an optional prior Anchor in the same scope/workspace and strictly older
Grant succession. It rejects different commitments, non-emergency or
non-first Anchors, and wrong prior scope/term/link. Recovery-only review
remains unresolved, including an earlier Grant on the supplied path.
This is not proof that the supplied pages were decrypted/authenticated
from the Anchor's complete roster index; those checks and actual
revocation/key access/activation/durable pin rules remain separate.

## Supplied roster layout (unauthenticated plaintext)

`CheckSuppliedRosterLayout` verifies the exact opaque index Pack object
ID and workspace/scope/content kind named by the signed Anchor; the
supplied plaintext index's references then match each supplied opaque
page Pack's exact object ID, workspace/scope and kind. The supplied
plaintext pages must match the index's count/order/fences and full
plaintext roster constraints. The result type is
`UnauthenticatedRosterLayout`, marked explicitly because a separate
plaintext argument cannot prove authenticated decryption of that Pack.
A synthetic test supplies different valid-shaped plaintext alongside the
same opaque Pack and demonstrates that it changes the supplied commitment
without a proof of authentication. This is layout/reference evidence
only, not authenticated roster completeness or usable membership. Future
verification must decrypt the index from the Anchor's actual data key,
open its page keys with the specified AAD, and decrypt each exact page
rather than trust supplied plaintext.

## Approval observations: no access decision yet

`ObserveSuppliedApproval` classifies one requested read/write right for a
specific device in a structurally valid, supplied plaintext roster page.
Missing in this page, suspended, lacking the requested right, unknown
baseline, unchanged token and changed token are distinguishable. A nil
baseline is never equivalent to a real all-zero token. A change in the
read token cannot supply an absent write right; suspension prevents an
active-right observation regardless of a token change. None of the
classification values is authorization, re-approval, or pin advancement.

The specification must clarify the transition contract before we use
these observations to accept previously revoked rights. In
`next_authority.qnt` (`nextRevoked`, `oracleMove`), on an unverified
handover path the held revoked rights are retained despite later
additions in the new term; only Root-approved emergency membership
clears them on that jump. `next_keys.qnt` (`reviewedHandover`,
`skipAccepts`, `replayAccepts`) models a device suspended/removed at a
pin and accepts it after a new explicit approval changed its token from
the first-Anchor baseline. The two models use different subjects
(per-principal right vs device state), and the prose says the first
Anchor supplies the changed-baseline comparison after a stale handover.
This does not justify silently extrapolating the device-token rule to
right authorization, or letting a later addition on an unverified path
clear a held right. Resolve baseline selection and the relationship
between explicit right re-approval and device approval tokens before
implementing the persistent revocation transition. An authenticated
complete roster and checked handover/activation state are also necessary.

## Plaintext seat lookup

`CheckSeatLookup` validates the exact SeatIndex Pack referenced by the
checked signed Anchor, parses its actual plaintext payload, routes to
one ordered prefix fence and validates the exact selected SeatPage Pack
(header, scope/workspace, object ID, first and exclusive next fence).
The proof distinguishes no index fence, device missing from the selected
page, suspended with pause ID, and active seat with leaf position, found
by full device ID. It does not fetch every page or prove that a malformed
publisher could not have misplaced a device elsewhere. Each selected
page must be nonempty and cannot cross into the next page prefix; duplicate
index fences are rejected. This is authenticated plaintext **seat-layout
reference** evidence with no HPKE opens, no roster-right authorization,
no actual key possession and no durable pin movement.

## Same-term retained Coverage window

`CheckSameTermCoverageWindow` checks a complete contiguous signed Anchor
suffix from the exact pinned Anchor through its exact horizon ref (null
means the pin itself). Each previous object link/sequence is checked; a
per-pass record budget does not become a retention rule or a negative
receipt result. It indexes only this supplied retained window, no
cumulative receipts. Cross-term horizon/void checks need a separately
verified handover; absence behind the horizon is **unknown**, not void.

`CheckSuppliedCoverageDelta` binds the opaque parent Pack digest/header
and independently validates supplied plaintext `covered`/`handles`;
there is no authenticated plaintext relation yet. `ObserveSuppliedCoverage`
distinguishes current pending, actual verified same-position fork,
unknown/missing successor (including behind horizon), awaiting supplied
payload, and membership/not-listed in the **exact next cut's supplied**
delta. A cut at the horizon may itself cover its exact externally
verified previous Anchor. Another cut's delta cannot be substituted.
`ObserveHandledInSuppliedCut` is only that cut's late-source list
observation, not proof of absence anywhere else. No whole-Commit
application, auto-import, source deletion, horizon advancement or trusted
pin is authorized by these types. Work-budget failure is local incomplete
work and not a determinate invalidity or proof of a late Commit.

## Supplied current-Anchor whole-Commit replay and audit observation

`CheckSuppliedSnapshot` checks exact opaque Snapshot Pack object/header,
canonical supplied candidates and their signed audit digest under a
supplied scope data key. `CheckSuppliedCommit` checks the claimed exact
signed Commit, its device card signature, exact Anchor and opaque Changes
Pack object/header, canonical supplied Changes, exact observed Anchor
and reviewed-origin signer equality. These are intentionally *supplied*
evidence types: the opaque Pack does not authenticate the caller's
plaintext argument, and no current writer rights, proven key provenance,
actual material contents, or active/durable pin are established.

`ReplaySuppliedEpoch` is a bounded pure worklist for the model's
`known = Snapshot ∪ versions(applied)` and `live = known \ retired(applied)`.
Each accepted-to-the-supplied-replay Commit has all of its exact observed
versions and known-artifact dependencies satisfied before any of its
edits apply. Every output is published to the worklist atomically before
waking dependent Commits. Known previously retired versions remain in
that current epoch; concurrent/unobserved candidates and tombstones stay
live. Digest deduplication is by Commit statement (equivalent signed
objects are not new edits); conflicting supplied plaintext for one
statement is not silently ignored. Other Anchor contexts and older
creation references remain unknown or require history evidence; an
independently verified same-position Anchor fork is explicit. Origin is
not a source fetch, and a merge-base hint is not an observed dependency.
A reviewed/late creation behind a horizon is not automatically promoted
or void without the missing verified transition context. Per-pass
commits/produced versions/dependency edges are bounded, not protocol
cardinalities. On any budget or collision error no partial result is
returned. There is no durable receipt, pin move, or authoritative cache.

The set-view records the checked signer for new candidates; a cut's
display-origin certification and merge-base projection are separate.
`ObserveSuppliedReplayAudit` checks exact same-term successor and the
exact equality of its **supplied** covered IDs to this replay's applied
IDs, then compares the supplied pre-transition candidate HMAC projection
to the signed cut digest. A different set is not auditable from this
local replay. A different digest is a supplied-view difference, not
proof of malicious/corrupt storage. Possible cut transitions (e.g. a
sole old tombstone dropped after horizon movement, previous merge base
removed on reader addition, certified author display) explicitly flag
missing transition evidence rather than falsely claiming mismatch or
acceptance. No pruning/history retention or source deletion is inferred.

Tests use actual synthetic signed envelopes and independently recompute
the simple repeated-scan model with all 120 delivery orders of five
Commits, including a multi-artifact dependency, concurrent tombstone,
retained known version and pending partial dependency. Equivalent P-256
signed representations, conflicting supplied plaintext, old/fork context,
unknown non-authorizing hints, exact audit set/mismatch and local budget
outcomes are also exercised. The tests never use production keys or
accept a real repository state.

## Supplied late-source/Handles comparison (Authority-side observation)

The reader's current-Anchor replay never fetches or compares a source to
apply a supplied import. A separate bounded comparison uses explicit
supplied sources for the Authority's cut: exact named source reference,
claimed original author, equal whole-Commit touched-artifact set,
metadata/plaintext material identity (size and SHA-256, or same tombstone;
not DEK/chunk identity), and observed-version subsets. A reviewed recovery
can change values, but provisional conservative comparison requires the
source signer itself was its original author and the reviewing signer is
that same author. An ambiguous import-for-another source is unresolved,
not universally invalid. Two ordinary imports may compare identical only
with the same exact source ref/original author and equal whole changes/
observed sets; reviewed edits are not interchangeable.

`ComputeSuppliedHandles` starts at the supplied replay's actual applied
statement set, examines only explicitly supplied stored records, and
walks bounded direct source and identical-import comparisons. Deduplicate
by statement but retain every exact signed object ref; no source lookup
or authorization is invented. Missing exact refs (including a missing
specific equivalent envelope) and ambiguous/cyclic origin claims are
reported distinctly. Iterative origin-cycle detection avoids recursion
or accidental certification. Identity equivalence edges are not roots
and do not manufacture certification. Per-call records, comparisons,
items and bytes budgets bound work; budget failure returns no partial
closure. `ObserveSuppliedHandlesSet` requires the same exact successor
cut and covered set: missing/unresolved inputs classify incomplete even
if a computed subset equals the supplied handles list. This is not
completeness of network observations, authenticated decryption, current
writer continuity, valid cutting or pruning authority. No actual source
is deleted, no retention advanced and no durable receipt/pin is written.

## Supplied same-term horizon and tombstone eligibility

`CheckSameTermHorizonTransition` requires the exact signed successor of the
checked current pin and its exact named horizon to lie on the checked
retained suffix (or be the new cut itself, null horizon); going behind the
old horizon or guessing a term boundary fails. `ObserveSuppliedTombstoneDrop`
only classifies a live tombstone with **no other live candidate of its
artifact** and exact supplied source Commit/tombstone plus its exact next
Coverage cut in the checked window. The cut must list that statement and
lie strictly below the proposed horizon. Missing/behind-horizon source
receipt is unknown; at/after horizon stays retained, and edit/delete
conflicts never resolve by forgetting. No actual candidate is removed.

`CheckSuppliedDeletionPlan` binds the opaque exact signed deletion-plan
Pack plus its separately supplied canonical object IDs (unbound plaintext,
not deletion authorization). `ObserveSuppliedNoForgotten` requires every
exact supplied old retained delta and the new successor's delta, one each,
plus the new supplied Snapshot evidence and the exact supplied plan when
one is referenced. It checks the supplied stored object references against
forgotten receipt statements; a held **current** Snapshot candidate
statement or its exact planned object ID exempts that supplied object.
Another signed representation of the same statement is not deletion
planned merely because its statement ID or another object ID was listed.
The draft prose says receipts retained elsewhere can prevent forgetting;
`next_cut.qnt` instead conservatively checks any forgotten-range receipt
unless planned or held. A supplied old+retained duplicate receipt is
thus *unresolved* here, not silently safe. Missing exact deltas/plan is
incomplete, inconsistent refs reject. Record/item/snapshot/plan budgets
are local per-pass limits. No supplied list proves complete actual
storage observations, so `HorizonNoBlockInSuppliedObjects` is exactly
that narrow observation, not a claim of safe forget/deletion. All proofs
remain isolated from storage, key authentication, real pruning and
persistent pin advancement.

## Experiments (`candidate_*`)

Everything named `candidate` runs the verifiers above on records that are
really signed and encrypted, to find out whether the specification works from
end to end and what it costs. It is not a design commitment and no product
code calls it.

| Part | What it tries |
| --- | --- |
| `candidate_fixture_*` | Opens a scope from its Root to its material: tree, seats, roster, Changes, Snapshot, coverage, with roots kept in memory or in a loopback OCI registry |
| `candidate_first_cut*`, `candidate_second_cut*`, `candidate_bounded_*`, `candidate_incremental_*` | Writes Commits and cuts and checks each against its predecessor |
| `candidate_admission_*`, `candidate_promotion_*`, `candidate_removal_*`, `candidate_postremoval_*`, `candidate_membership_*` | Adds a reader, makes them a writer, removes them, and encrypts the values again |
| `candidate_scale_*`, `candidate_tree_*`, `candidate_roster_page_*`, `candidate_seat_page_*` | Edits only the changed path and pages of a scope with up to 1,000 people |
| `candidate_issuance*`, `candidate_pin*` | Encodes the outbox and the pin that [nextpinlocal](../nextpinlocal) stores and [nextissuancelocal](../nextissuancelocal) resumes after an interruption |
| [nextrepo](../nextrepo) | Creates a genesis workspace and exposes the authoring steps |
| [nextfixtureoci](../nextfixtureoci) | Reads and publishes over OCI, on a loopback address only |
| [internal/nextcandidate](../internal/nextcandidate) | Seals packs with AES-256-GCM (`pack-aead` in protocol.cddl) |

The root manifests, root addresses and history pages used here are test
formats, not the ones of the specification.
