# Next-wire codec and individual signatures (not integrated into product)

The first two commits are structural slices of draft PR #932. This separate
proposed wire-contract commit defines exact key and transcript representations
before compatibility matters. It changes no existing product wire format,
storage, signer, authorization or application path.

## Implemented scope

- DeviceCard, RecordRef, Commit body/envelope, Pack header and unsigned
  Root/Grant/Anchor body codecs. Deterministic CBOR and bounded decoding
  reject noncanonical frames and type/shape/length mismatches.
- Device-card identity hashes the exact canonical card; statement identity
  hashes the exact body; object identity hashes the stored envelope or pack.
  DeviceCard uses the existing `signing.PublicKey` canonical map and
  validates both the existing composite algorithm/key and the hybrid age
  recipient. This does not prove possession or grant permissions.
- Root enforces its exact two/three-field signer variants, genesis shape,
  a nonzero device threshold and distinct normalized signing-key identity
  across all Root entries, independently of card/recipient identity.
  Recovery Code entries do not count toward the device threshold. Grant
  distinguishes normal base from emergency membership, Anchor checks
  skip cardinality, first previous link and seal-recipient uniqueness.
- Individual signature creation/verification uses the current signing API
  on an explicit tagged deterministic CBOR `[kind, body]` tuple. See
  `spec/next/protocol.cddl` and README for the exact domain and composite
  framing. The claimed card ID and (for Commit) author are bound. Root,
  Grant, Anchor and Commit statement bodies are supported; join-request
  and history-grant are not yet implemented.
- Fixed independent CBOR vectors cover the card (valid public-only
  fixture), Commit/Grant/Root/Anchor bodies, Commit envelope and Pack
  header. Their bytes are reconstructed by a small independent test
  encoder. The Commit envelope fixture deliberately contains an opaque
  fake signature, for structural testing only. Signing tests derive
  fixed public signing keys from explicit test-only seeds and use stored
  public age recipients, without storing private recipient keys.
- Signature tests pin exact independent tagged, domain and composite
  transcript hashes, verify both real composite algorithms and component
  signatures, reject wrong kind/body/key/card, and reject duplicate
  normalized signing keys even when cards bind distinct recipients.

## Deliberately not implemented

Individual cryptographic signatures and local shape checks are not Root
threshold verification, authority authorization, Grant succession, Anchor
chain/skip/digest verification, roster membership, key wrapping or encrypted
pack payload verification. The separate
[nexttrust proof package](../nexttrust/README.md) performs isolated
threshold and exact link proofs, without activation or pin movement. No function advances an application pin or
activates any current product path. In particular, a structurally decodable
Commit envelope does not establish a valid signature until that signature
has been checked using its card, and even a signature is not authorization.

The next steps must define record/payload-specific byte and entry limits
(current generic CBOR decoder bounds arrays/maps at 4096, and old 1 MiB
generic frame size cannot cover a 4 MiB material chunk). This package
uses caller-local byte budgets, not a production size contract. Trust
verification must check referenced object and statement IDs, then implement
Root/Grant/Anchor semantic rules before installing an authenticated view.
Snapshot/Coverage/horizon, late-edits, recovery, retention, key rotation
and product integration remain independent tested work.

The stacked draft's existing CI and deterministic simulation workflows
intentionally report the non-main-base guard; actual jobs are skipped
until it is retargeted after its specification base is integrated. Local
focused verification is not a claim of hosted CI success.

## Roster payload and membership commitment

The isolated roster-page codec enforces deterministic CBOR arrays of at
most 64 strictly ascending Person IDs. The documented read/write rights
are recognized; write requires read, rights cannot repeat, a reader has
one leaf, devices are non-empty, known active/suspended states only, and
device IDs and occupied leaves are distinct. `protocol.cddl` references
`right` without defining it; **read/write is a proposed explicit enum**
grounded in the specification prose and models. It is not an extension
or silent CDDL correction. Array order for rights and devices is retained
byte-for-byte (the draft does not specify a secondary sort).

`RosterCommitment` validates the complete supplied *plaintext* pages for
ordering and duplicate IDs/leaf positions across page boundaries, then
streams SHA-384 of their flattened deterministic Person array. This is
independent of how pages are partitioned; an empty roster has zero pages.
An empty page is structurally allowed by the draft but cannot participate
in an indexed roster commitment because there is no first-person fence.
The caller supplies page and total byte budgets. The codec does not
establish that these are all pages named by an authenticated index, check
fences/pack references, decrypt, authorize members or verify key access.
Independent hand-encoded CBOR/SHA-384 vectors and flattened encoder
comparisons include 1,000 single-device people (1,000 devices) and 1,000
three-device people (3,000 devices), plus page and CBOR-header boundaries.

## Index payload and supplied roster fences

`EncodeRosterIndex` / `DecodeRosterIndex` check deterministic plaintext
`[first, page, key]` entries, strictly ascending first-person IDs, unique
page object references, and non-empty opaque sealed page-key bytes. The
4,096-entry cap matches the existing bounded CBOR decoder. No sealed key
is opened here; exact nonce/tag format and key authentication remain
separate. `IndexedRosterCommitment` additionally checks the exact page
count and each first-person fence against supplied canonical plaintext
pages, retaining global ordering/uniqueness and byte budgets. A correct
fence and digest cannot establish that these are the index's authentic
decrypted pages without cryptographic binding.

## Plaintext seat index and page

The seat index codec enforces strict ascending 16-byte device-ID prefix
fences and unique exact page object references. Page codec checks strict
full 48-byte device ID order, active leaf with no pause or suspended seat
with no leaf and a retained pause ID. It accepts 0–256 seats for the draft
CDDL structural cap; keys.md/loadsim recommend 64 for writers. This
is an explicit distinction, not a silent 65–256 rejection. The exact
index/page fence check requires a nonempty indexed page with matching
first prefix and every seat strictly below the next fence. Equal-prefix
full IDs within a page are supported; a collision across page boundaries
is ambiguous and rejected rather than silently route to the wrong page.

## Per-cut Coverage delta

`CoverageDelta` is the exact sorted disjoint statement ID sets covered and
handled at one cut (`next_cut.qnt` excludes covered from its certified set).
No cumulative receipt carry or history retention is encoded. Coverage
supports explicit per-call byte/item budgets rather than a protocol-level
4096 cardinality cap; each 48-byte digest occupies 50 canonical CBOR
bytes. The existing fxamacker strict decoder is configured with checked
per-call array/map limits, bounded by the input byte count and caller
item budget, then exact canonical re-encoding and aggregate count
validation. A budget overrun (including malicious oversized claimed
array length detected before allocation) is `ErrPayloadBudget`, not
permanent invalidity, a negative membership result or an advanceable
receipt frontier. Canonical 4096 and 4097 entries both pass with adequate
budgets. No production payload decryption is involved.

## Snapshot, material and whole-Commit Changes payloads

The typed Snapshot codec retains all current candidates, including
concurrent edit/delete tombstones, ordered strictly by artifact ID then
Commit statement ID as specified. Material is an explicit inline/blob
union; empty inline is distinct from absent/tombstone, blob empty is
invalid, nonempty size determines the exact number of ordered 4 MiB
chunks using checked arithmetic. Repeated object digests at full-size
positions are valid. A repeated digest in a short final position and an
earlier full position is impossible (same object must decode to both
lengths), so reject that mismatch; actual length, AEAD and full plaintext
SHA-384 still need material verification. The DEK remains nonempty
opaque bytes until the symmetric AEAD proposal is reviewed. Metadata
uses known merge enum, UTF-8 and non-null tags/annotations. Nested raw
union bodies receive their own strict canonical decode checks.

`SnapshotAuditView` projects every blob (including merge bases) to the
specified `[size, SHA-384]` identity; `SuppliedSnapshotDigest` computes the
specified HKDF-SHA-384/HMAC-SHA-384 digest with a supplied scope key. An
independent CBOR/HMAC vector matches; changing DEK and chunk object IDs
without changing plaintext identity leaves the audit digest unchanged.
Neither caller-supplied key nor plaintext proves current authorized key
provenance, authenticated Pack or acceptance.

The Changes payload codec preserves whole-Commit edit/observed order.
Each creation ID is checked against the explicit hash of the claimed
Anchor statement and nonce; the claimed Anchor/object still requires a
verified context. Duplicate touched artifact IDs or observed versions,
and observations/merge hints referencing another artifact are rejected
as a proposed strict rule grounded in the set-based model, not hidden
normalization. Empty observed lists without creation remain possible
for the verified existing-artifact/import rule. Actual known-version,
source continuity, writer rights, review/late/whole-Commit apply and
snapshot-audit context checks remain separate. The previous value in a
Snapshot candidate refers to a distinct version of the same artifact and
is text/dotenv material; retention/reader-addition policies remain
separate. All scalable arrays use local byte/item budgets and distinguish
`ErrPayloadBudget`; synthetic 4,097-candidate Snapshot passes adequate
budgets without imposing a protocol cardinality limit.

## Supplied deletion plan payload

Canonical deletion plan is an ordered array of exact object IDs (not
Commit statement IDs). Duplicate IDs are rejected as a proposed strict
set-shape rule, preserving list order rather than normalizing signed
input. Per-call byte/item budgets remain local incomplete work, not
normative retention cardinality or proof of deletability.
