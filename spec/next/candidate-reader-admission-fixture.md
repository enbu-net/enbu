# Isolated reader-add / writer grant observation

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This is a narrow nonnormative XChaCha same-term first successor fixture.
The initial exact Root, Grant, Anchor, full emergency membership and
old reader key path are authenticated. The joining or changing device,
the continuing reader and signed Authority are checked by their own
actual cards/keys; no caller-supplied key, membership or approval
boolean. It is not complete production admission, revocation baseline,
fork, refresh/taint, cross-term or durable pin logic.

The first fixture permits exactly one existing roster page to change,
with the same number of pages and same ordered fences. It authenticates
both old and new roster indexes with their actual scope keys, checks
all old/new page key wraps (same key for each unchanged ciphertext,
different key for the changed page), and reads only the changed old
and new page and the selected roles. No ordinary full-roster page scan.
The initial emergency commitment validates the complete global
device/leaf inventory once; a genuinely new device and leaf must be
absent from that inventory. The inventory alone is not authorization.
The changed page's canonical authenticated people differ only by one
new person/device with read rights, or, in the independent first
writer-only case, the existing read-only person's explicit added
write right and changed approval token. All other persons, rights,
devices and their records remain exactly equal. No prior revocation or
cross-term approval baseline is inferred.

Reader add checks the actual signed next Anchor and same authority,
Root and scope, generation +1, changed tree/seat/roster and no deletion
plan. The continuing reader and newly admitted reader independently
open their actual key paths and authenticated selected roster pages;
both derive identical new data key and underlying root secret, distinct
from the old ones. A private root fingerprint equality test catches
reused root secret even when HKDF generation would make the derived
scope key differ. This is not a proof that secrets were sampled
independently/randomly or that a real reader kept no old material.
The absent new reader cannot find an active old seat/leaf; actual
old/new Snapshot ciphertexts authenticate with their own keys but not
the opposite keys.

Writer-only mode requires the same tree, seats, paths, generation and
underlying root secret and data key, and actual old read-only role
plus new authorized write role with a changed approval token. It
does not apply any ambiguous stale-handover/revocation policy.

Both actual readers independently verify the new signed Snapshot and
Coverage with the current key, and compare full canonical plaintext
to replay of actual old signed Commits/Changes. This preserves
existing blob DEKs and exact encrypted chunk references for the
reader-add/writer-only cases. An explicitly requested retained
material read by the new participant independently verifies actual
chunk bytes; absent that request no material chunk gets fetched.

## Measured fixture evidence

Three synthetic identities (Authority/continuing reader, target
participant, unaffected reader). Old roster has two pages; only one
changes, two actual page-key wrap pairs checked. Reader-add changes
generation 1 to 2, writer grant remains at generation 1. Both tests
read eight exact immutable manifests and 42 blob objects through the
local read-only OCI mock, with no other HTTP methods. These include
both readers' verification work, not production admission sync/write
cost. Existing real encrypted 4MiB+17B fixture value keeps its DEK and
both chunk object IDs; when the new reader explicitly requests it from
the exact checked successor Snapshot root, precisely two additional
blob GETs verify its whole plaintext SHA-384. Routine transition
validation fetches no chunks, and mutation of either DEK or chunk ID
in a separately signed/encrypted Snapshot fails canonical projection.

Additional negatives: reused root secret, reused changed page key,
wrong rewrapped unchanged page key, multiple changed page IDs,
writer-only refresh, missing writer approval. Initial complete
1,000-device fixture now reuses the already checked reader card during
the scoped role lookup, reducing its local OCI read to 6 manifests /
48 blob GETs from the earlier 6 / 49 measurement.

This first admission lane cannot handle split/merged roster pages,
arbitrary multi-device addition, removals or rekey of existing value
DEKs, general newcomer bootstrap without prior checked context,
recovery, durable pins, or actual publication. Real 60 sequential
membership admissions and provider performance remain separate.

The later [monotonic series](candidate-reader-admission-series.md)
reuses already authenticated old/new Snapshot ciphertext for the
wrong-key observation, avoiding duplicate object fetches. It also
extends the actual narrow transition to 60 separate verified additions.
