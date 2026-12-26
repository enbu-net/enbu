# Isolated next candidate: actual own-member streamed create preparation

The candidate accepts an explicit known accepted scale position, own
recipient identity and signer, and a bounded list of opaque, nonempty
streamed creates (metadata, declared length, Reader). It reuses the
existing checked position, owner routes, actual Root/Grant/Anchor,
recipient seat/card/role, selected current signed direct Commit
replay and remaining version allowance. Wrong reader/signer/identity,
stale/mixed position, damaged accepted root, duplicate selected
locator and invalid aggregate input fail before ciphertext staging.
Create-only: no replace/delete/base/inline/merge or production path.

Each material is staged as existing 4MiB authenticated encrypted
Packs, checked length/EOF/digest and independently read back. The
operation subtracts aggregate limits across materials, produces the
whole ordered Changes payload, and checks the actual encrypted
Changes plus conservative worst-case record size, unique logical
index and OCI layer/manifest budgets before invoking the signer. The
reservation uses a bounded unused fixed-width ObjectID solely as a
length estimate (never accepted evidence). Only one actual own
signature is made. Then the existing authenticated Commit verifier
independently reopens signed/AEAD Changes, compares exact ordered
creation and material metadata and key/IDs, independently replays
the new whole Commit with selected prior inputs, and freshly reads
all decrypted material again. Recomputed exact logical and physical
descriptor binding must match. No raw key/plaintext or full
ciphertext inventory returned; only public version IDs, exact signed
record/encrypted Changes and descriptor manifest copied on request.
The caller owns ciphertext-only staging. Failure after staging does
not claim cleanup, availability, publication or a receipt.

Actual synthetic local test joins two independent identities,
promotes a participant from reader to writer, and uses only the
member's own signer/recipient identity. Two created binary artifacts,
three Pack positions, actual existing proof GET5 manifests/14 blobs,
three local ciphertext spool writes/nine reads (primitive readback,
pre-sign observation, independent post-sign verification), one own
signature and zero publication writes. Authority pin unchanged.
Legacy byte-bundle comparator produces exactly the same logical
locator and physical OCI manifest including five ordered layers.
Returned copies cannot mutate the private plan. Wrong prior/identity/
signer/role, damaged known root, duplicate selection, aggregate
limit, short second Reader, insufficient physical manifest budget,
and removed final material after an actual valid signature are
rejected with no returned plan; pre-sign failures invoke no signer.
An intentionally changed spool after signing is detected by the
fresh independent verifier, not claimed as durable safety.

No real data, live provider, authority issuance, pin mutation,
outbox, root publication, default activation or CLI/GUI wiring.
No new protocol/key/wire semantics. Existing buffered candidate
entry point is preserved; only shared position and selected-root
validation was factored. Reader may block like any io.Reader.
The fixture status here proves preparation only. Future publication
must recheck actual immutable ciphertext availability and require
a separately designed durable crash/retry contract.
