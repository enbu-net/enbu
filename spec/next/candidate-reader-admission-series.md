# Actual bounded monotonic reader admission sequence (candidate only)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This fixture extends the earlier single verified reader addition to
multiple actual signed same-term membership changes. It starts with a
complete authenticated emergency roster of two existing persons and
keeps only the operation-local resolved current reader context. Each
successful new admission has an authenticated old/new exact changed
page, checked page-key wraps, a new generation/root key, independently
opened actual continuing and new participant key paths, signed exact
next Anchor, Coverage and Snapshot projection, and actual wrong-key
separation against already-authenticated ciphertexts. This proof is
not supplied by a caller. The initial global device/leaf inventory
comes from the actually decrypted complete roster and signed emergency
membership commitment; each newly added person/device/leaf is inserted
only after its exact admission verifies. No membership cache is
assumed across a new client, an unavailable historical path, arbitrary
removal/suspension, or cross-term/Root/recovery decisions.

The current reader opens only selected role pages per admission,
authenticates the wraps in the two roster index entries, and fetches
only the single changed old/new page for membership comparison. The
retained file's canonical material descriptor and exact DEK/chunk
references are unchanged; coverage is an actual per-cut delta. An
explicit final new reader can use its newly opened key to authenticate
the retained Snapshot and full-read that same encrypted material,
without making any other admission fetch file chunks. The fixture
does not persist a pin or authorize a real membership change.

Actual shared 4-ary tree at fixed depth three (64 leaf capacity);
initial leaves at slots 0 and 63, sequential new leaf slots 1..60.
Each addition creates a real new person seed/age wrap, refreshes the
affected ancestor path and root, and reuses exact immutable
unchanged-subtree objects, with their own older generation for HPKE
context. Both continuing and joining readers independently open three
HPKE hops. New signed Anchors keep the previous Anchor as horizon;
exact direct predecessor and still-retained higher skips are checked.
Earlier absent ancestry is not asserted validated. The implementation
does not yet cover depth growth, roster page splitting, arbitrary
revocation, device replacement, re-encryption after removal, history
sharing, recovery or full trust-plane fork handling.

## Measured local fixture evidence

The complete sequence uses 64-entry seat pages, 64-entry roster
target, one actual changed roster page (the second remains unchanged),
one stable retained synthetic binary blob with real encrypted 17
bytes, and fresh local read session per admission. Measured in actual
preseeded loopback OCI GET registry (not live GHCR):

| admissions | generation | exact manifest GETs | exact blob GETs |
| --- | ---: | ---: | ---: |
| 6 | 7 | 29 | 198 |
| 60 | 61 | 245 | 1,816 |

Initial verification takes 17 object GETs. Across measured runs
individual admissions take 29–32 object GETs, including the first
admission's additional current Commit record/Changes. For the last
60-run the range was 29–31. The count can vary by one due to whether
the actual absent device ID routes to an existing seat page; the
test bounds it rather than hard-coding randomly generated ID order.
Reuse of already authenticated old/new Snapshot ciphertexts for
wrong-key checks avoids duplicate backend fetches, without reusing
unverified material. Each admission introduces exactly 15 new unique
synthetic object IDs across its three new roots (excluding the
first's separate ordinary Commit). This is content accounting of
preseeded objects, **not** actual HTTP writes, publication cost,
provider/storage durability or production admission performance.
All actual requests are reads; no tag/root deletion occurs. The
earlier 1,000-device read fixture is distinct: this growing sequence
starts at two persons and ends at 62, not 1,000 or 3,000.

A separate final-reader request after six admissions verifies the
full retained synthetic binary with one extra exact blob GET and
without any routine chunk reads. A previously added participant
cannot be reintroduced by this append-only lane, and malformed
retained higher skip or local admission budget exhaustion rejects.

This advances the concrete bounded history/admission design, but
does **not** pass or replace the old main branch's 32-request
full lifecycle 60-admission performance gate. The fixture excludes
network write/publication, discovery, actual pruning, storage
backend semantics, membership operations outside its narrow
addition case, and production implementation.

The separate [actual local publication fixture](candidate-local-oci-publication.md)
measures HTTP HEAD/POST/PUT plus fresh verification. Its counts show
that fixed new unique IDs alone do not bound fresh publication HEAD
work or total manifest bytes. The current stack remains a synthetic
local protocol/layout experiment.
