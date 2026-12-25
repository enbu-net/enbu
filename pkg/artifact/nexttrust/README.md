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
for Root carry and recovery-progress transitions, observed fork halts,
active Grant selection (including ended Grant rules and intervening owner
review), cross-term Anchor handover/rollback and emergency roster commitment,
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
