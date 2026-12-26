# Isolated authenticated candidate-format replay fixture

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This experimental read-only integration is **not** a normative change
to protocol.cddl, an OCI/S3 manifest contract, a product migration, or
an implemented beta. It exercises the XChaCha candidate described in
roster-aead-comparison.md and the existing initial signed/HPKE/age
contracts with synthetic local keys/objects. No live registry or actual
secrets are used.

The fixture takes a caller-established exact genesis RecordRef and exact
typed root/manifest locators. A fixture-only descriptor index uses SHA-256
and verifies the independently named protocol object SHA-384 and byte
length on every read. It never searches another root. The same object
may belong independently to two roots; this does not implement root
retirement, storage deduplication or GHCR package deletion.

The actual checks are ordered:

1. Read and validate exact signed initial Root, initial emergency Grant,
   first Anchor, and referenced DeviceCard. Check eligible initial Grant,
   no recovery reviewers or transitions and matching local age identity.
   The initial Grant authority card is read from its exact Grant root;
   other introduced cards are read by SHA-384 from the exact initial
   Anchor control root.
2. Read the signed Anchor's exact seat index and page, one selected active device,
   and root/leaf packs, including the exact empty path index at depth one.
   Deeper trees follow exact signed parent references down the selected
   path. Explicit direct mode does not use an index; the isolated sparse
   index proposal (not CDDL) prefetches selected interior nodes, then
   matches every node ID/coordinate/generation to actual parent seals.
   Missing/wrong hints reject without fallback.
   For the bounded direct selected path, age unwrap to the person
   seed; derive the X-Wing key pair and compare the committed public
   key; open the HPKE root secret with the specified context. Derive
   the candidate scope key, without accepting any caller-supplied key.
3. Authenticate the exact roster index, page key wrap and page via
   XChaCha, validate the signed emergency membership commitment and
   bind each selected active device, person and leaf. Emergency bootstrap
   authenticates every roster page exactly once, checks the full commitment
   and caches the authenticated index. Subsequent roles locate one seat
   page and one leaf and select one roster page by its fence; exact fences
   and the full device/leaf/person linkage are checked. Reader identity,
   Grant/Anchor authority card and current Commit author card are distinct.
   The reader needs read rights, each signer needs write rights; successful
   role lookups are cached only within the same fixture call.
4. Fetch, authenticate and decode the exact Snapshot and its signed
   HMAC, and each actual signed Commit and encrypted Changes payload.
   The candidate only accepts direct ordinary current-Anchor writes
   with authenticated inline/blob material descriptors (no old imports).
   Routine replay never fetches binary chunk material.
5. Replay whole commits through the same private dependency worklist
   as supplied-only observations. A separate private record is built
   only from authenticated inputs; no Supplied evidence is converted.
   Pending multi-edit commits apply nothing. Concurrent versions and
   tombstones remain; the output digest describes the fixture result,
   not an accepted successor Snapshot or durable pin.
6. Optionally validate the actual same-term successor Anchor signature,
   exact previous/skip/horizon links and unchanged roster/tree/key
   generation, with no deletion plan. Authenticate its exact Coverage
   Pack, require the same applied whole-Commit set and no Handles,
   authenticate its Snapshot and signed HMAC, and compare the full
   canonical plaintext to the replay result. No unverified author,
   merge-base or tombstone transformation is allowed in this fixture.
   A mismatch or missing input is not a malicious-Anchor verdict, and
   a matching projection does not advance the pin.

Tests exercise actual cryptography, reverse causal ordering, pending
whole commits, concurrent versions, wrong identity, read-only member,
wrong snapshot/changes keys, incorrect wrapped page AAD, membership
mismatch, exact root-local lookup, and immutable fixture inputs/readback.
A three-person/three-seat-page/three-roster-page fixture uses distinct
read-only reader, writer and authority; two writer commits yield exactly
three emergency bootstrap roster-page reads and two role roster-page reads
(one per reader/writer, repeated writer cached). Read-only writer, wrong
authority signature and wrong leaf/person routing fail closed. These are
fixture operation counts, not real-registry latency or durable cache claims.
Successor tests additionally cover a successful exact comparison, an
unavailable commit, a signed but incomplete Coverage set, validly
signed/encrypted but unmatched Snapshot, a new generation, and an
incorrect encrypted Coverage key.
Fixed nonces in synthetic tests are not an encryption strategy.

Not implemented here: normative path-index format and tree refresh verification, recovery
or Root/Grant transition activation, current network/fork discovery, durable
pin or general new Anchor validation, multi-cut coverage/history and pruning, production blob/chunk
retrieval, general writer APIs, normative OCI/S3 placement and lifecycle, and
production AEAD/HPKE interoperability. These are release blockers, not
covered by the candidate's test result. No production entry point uses
this package.

The sparse depth-2/3/5 fixture applies exact HPKE contexts at each hop,
checks the derived public keys before using them, and gives 2/3/5 reader
HPKE opens and 4/6/10 selected reader+writer tree objects (excluding the
common root). It exercises the 1024-leaf address space at depth five with
three actual persons, not a 1,000-person scale test. Wrong node public key,
node index/level, missing referenced node, duplicate slot and local depth
budget fail closed. No tree-wide search or latency claim.

## Actual indexed candidate size fixture

The separate [sparse page-ordinal proposal](path-index-sparse-proposal.md)
is used only if the fixture caller explicitly chooses indexed mode. It
reads one exact signed path index and one selected path page per role;
selected interior nodes are fetched by the index before parent linkage
validation, and the leaf is fetched only by the final checked seal.
Direct vs indexed replay has identical digest at depths 2, 3 and 5.
Wrong existing same-coordinate node, omitted selected hint, missing
sparse ordinal, duplicate ordinal and wrong root row all reject, even
when explicit direct traversal of the same synthetic graph succeeds.

The complete 1,000-device (one distinct device per person) fixture
constructs all 1,000 actual age wraps, individual signing credentials,
shared five-level tree, 16 roster pages and 16 seat pages (64 entries
per page), and 16 indexed subtree pages. Reader and writer are on
different subtrees (reader leaf 999, writer leaf 2). Measured operation
counts are 16 emergency bootstrap roster pages, two ordinary role pages,
one index and two selected subtree pages, 10 selected role tree objects
(excluding the common root), five actual reader HPKE opens, and two
authorized writer commits applied. A smaller full 128-person fixture
uses deliberately one-person pages to stress the difference between
bootstrap enumeration and ordinary role selection. This tests synthetic
local objects and key operations; not an OCI/S3 latency measurement,
1,000 people with three devices each, or a production scale claim.

The independent [local OCI fixture reader](candidate-oci-read-fixture.md)
reads the same synthetic roots by explicit immutable manifests, verifies
OCI descriptor SHA-256/size and protocol SHA-384 separately, and measures
read-only operation counts. It is not a production OCI/S3 contract.

The [selected-material fixture](candidate-material-read-fixture.md)
verifies actual bounded binary chunks only for a requested live version
from its checked introducing/retained root, with full SHA-384 or a
range-only observation and no routine chunk I/O.

A separate [bounded cut sequence fixture](candidate-bounded-cut-sequence.md)
extends the actual unchanged-key same-term comparison to 60 signed
cuts through the local OCI reader, retaining only four exact Anchors
and four receipts. This does not implement durable history retention,
rekey or the old protocol's 60 membership-admission performance gate.

The independent [reader-add/writer-only fixture](candidate-reader-admission-fixture.md)
checks actual new key paths, one authenticated changed roster page and
wrapped page keys, old/new Snapshot/Coverage, and retained binary
DEKs/chunk references. It is not yet the full membership-state machine.
