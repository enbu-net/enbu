# Candidate dual-content transport locator (review only)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The accepted #932 candidate wire currently says `pack-ref = digest`
where digest is SHA-384 of exact stored bytes. OCI fetches a blob by
its SHA-256 descriptor within a repository, while the protocol's
placement rule says Get never searches. A SHA-384 identifier alone
cannot be converted to the SHA-256 address without the actual bytes.
The local previous-owner fixture currently supplies explicit owner
hints, whose aggregate size grows and which are not a normative wire
or durable storage contract.

Proposed isolated canonical tuple, **not applied to protocol.cddl**:

```cddl
candidate-content-locator = [
  object: bstr .size 48,      ; SHA-384 of exact stored record/pack bytes
  transport: bstr .size 32,   ; SHA-256 of those SAME bytes
  size: uint                 ; nonzero actual object byte count
]
```

The semantic SHA-384 identity remains unchanged. A digest from a
different object, wrong length or wrong SHA-256 cannot authorize the
blob. Resource limits can refuse an otherwise canonical large length,
not label it protocol-invalid. On OCI the SHA-256 gives an exact blob
address within the already determined Control or Data repository; S3
can keep its existing SHA-384 content address and verify both digests.
No backend-specific version token or global list fallback is introduced.
The test vectors independently compute both hashes with standard
libraries and verify exact deterministic CBOR including shortest
integer encoding.

The actual wire changes still need explicit review:
- Replace a pack pointer's physical lookup with the proposed tuple while
  preserving the existing semantic object comparisons, tree relationships,
  chunks and history references. A record-ref still has its distinct
  **statement** hash for equivocation; its exact stored object locator is
  a separate physical tuple (not a new statement identity).
- A DeviceID stays SHA-384 of its card. Device cards embedded in Root or
  Join already have bytes; Grant owns its authority card. Other selected
  cards need an explicit bound locator, e.g. the plaintext selected seat
  page/device entry or leaf wrap entry, with device semantic ID equality
  checked independently. This placement choice must cover initial identity
  checking before encrypted roster access, historical/removed writers,
  cross-term carry and no global fetch-by-device search. It is **not**
  silently encoded in the current roster/seat/tree fields by this proposal.
- A signed manifest's control-root ownership and deletion lifetime are
  separate from content transport. Direct lookup alone cannot prove
  which immutable root owns a pack, that an old manifest still exists,
  that provider storage will retain it, or that deletion is safe.
  Publication, audit, shared-root survival and copy fallback still need
  their separately checked contracts. This experiment makes no live GHCR
  or S3 requests.

## Exact local measurements

Independent 44-byte binary vector: tuple 87 bytes vs 50 bytes for
one SHA-384 CBOR byte-string, +37 bytes. The additional encoded uint
grows with object size. Actual dense 1,000-person/1,000-device fixture,
each distinct initial control object once excluding the signed Anchor:
2,384 objects (cards/tree/pages/indexes), SHA-384-only encoding
119,200 bytes, proposed tuple 209,792 bytes (+90,592 bytes, +38 per
reference in that fixture). This is an object-inventory encoding
comparison, **not** a full rewritten-wire allocation or a measurement
of 1,000 people with three devices each; actual references may occur
more than once. A flat 3,000-reference vector at +38 is +114,000 bytes,
not an estimate of all 3,000-device control state.

Direct local content read uses one exact blob GET and zero manifest
GETs; wrong semantic ID, transport digest, size, placement, resource
bound and missing hint refuse. No ownership/discovery claim.

Same exact actual 60-admission published tape, authority proof using
an explicit bounded untrusted sidecar of proposed locators only for
retained selected control-object transport (new Anchor/introduced
control and data roots still use strict manifest-bound reads), ordinary
fresh proof manifest GETs 492→306 and 465→306 in two generated runs.
Blob GET unchanged at exactly 2,009; 323 and 309 retained direct reads,
per admission manifest GET range 6–9→5–6; 620 distinct sidecar hints.
Final exact Anchor, live version and history match, and absent hint
fails rather than falling back. The earlier warm verified owner metadata
experiment needs 246 manifests but only within its already verified
in-process proof; this direct experiment does not prove equivalent old
manifest ownership/liveness. The current signed wire does not yet supply
these transport fields, so the bounded sidecar is experimental, not
production discovery or storage authorization.

All current application and active candidate wire fields are unchanged.
A normative revision requires CDDL, exact independent signing/encoding
vectors, model and implementation updates together before any release.
