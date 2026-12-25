# Isolated authenticated candidate-format replay fixture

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
2. Read the signed Anchor's exact seat index and page, one active device,
   and root/leaf packs, including the exact empty path index at depth one.
   In the one-leaf case, age unwrap to the person
   seed; derive the X-Wing key pair and compare the committed public
   key; open the HPKE root secret with the specified context. Derive
   the candidate scope key, without accepting any caller-supplied key.
3. Authenticate the exact roster index, page key wrap and page via
   XChaCha, validate the signed emergency membership commitment and
   bind the sole active device, person and leaf. Check writer rights.
4. Fetch, authenticate and decode the exact Snapshot and its signed
   HMAC, and each actual signed Commit and encrypted Changes payload.
   The candidate only accepts direct ordinary current-Anchor writes
   with inline values (no external chunk material or old imports).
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
Successor tests additionally cover a successful exact comparison, an
unavailable commit, a signed but incomplete Coverage set, validly
signed/encrypted but unmatched Snapshot, a new generation, and an
incorrect encrypted Coverage key.
Fixed nonces in synthetic tests are not an encryption strategy.

Not implemented here: multi-person/path-index tree verification, recovery
or Root/Grant transition activation, current network/fork discovery, durable
pin or general new Anchor validation, multi-cut coverage/history and pruning, blob/chunk
retrieval, general writer APIs, OCI/S3 placement and lifecycle, and
production AEAD/HPKE interoperability. These are release blockers, not
covered by the candidate's test result. No production entry point uses
this package.
