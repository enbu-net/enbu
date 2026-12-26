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

## Mixed direct create/replace/delete extension

The original create-only entry now delegates to the shared typed
streamed edit candidate. Create and replace carry actual declared
length/Reader opaque Blob input; delete explicitly has no value or
stream. Shared buffered/streamed field-shape validation is exact
(including duplicate artifact, creation versus existing ID and
observed version constraints). The projection into existing replay
and base-check helpers contains no fabricated data. Every replace
and delete requires the sole exact current live observed value from
verified selected replay, then independently fetches its old material
before any new ciphertext staging. The existing material budget
charges old base requests and Blob chunk/fetched plaintext, and the
remaining budget must also fit new materials. Inline bases retain
their existing zero-fetch semantics. Candidate MaxMaterialBytes and
MaxPlanBytes remain new material/root limits. Before signing, exact
new-value inventory and conservative record/index/OCI reservation
still apply. Post-sign signed whole Changes verification compares
actual edits and order, explicit tombstone, exact observed base and
new metadata/material, independently checks old base bytes again
under the same total material budget, requires distinct replacement
DEK when prior was a Blob, and verifies whole replay plus all new
material and descriptor bindings. No partial root escapes. Deletion
alone uses the actual checked Commit and encrypted Changes prefix
(two layers), never a fake/empty material proof.

Actual synthetic mixed edit fixture: previously verified two distinct
buffered Blob artifacts seeded in existing literal-loopback fixture;
then one streamed replace, one delete, one streamed create in exact
signed order. With exact combined verifier budget (four requests,
five chunk positions and total fetched plaintext), candidate prepare
observed GET6 manifests/20 blobs, new local spool PUT3/read9, one
own signer and zero publication writes. Independent comparison to
legacy full bundle produced exact five-layer physical binding. A
separate delete-only prepare with zero *new* material/chunk budget
needed no spool writes/reads and yielded exact two-layer root.
Malformed/duplicate/stale/missing/really concurrent same-base selected
roots, insufficient combined request/chunk/plaintext budget fail
before stage/sign; a short later new stream fails after prior staging
but without signature/plan, and actual old Pack removal immediately
after a valid signature fails the independent old-material recheck.

To verify consequences without adding a new publisher, tests explicitly
reassembled the already prepared bytes in the existing buffered local
test fixture, then the independent existing authority ordinary Cut
and a separate admitted recipient verified both new plaintext digests,
exact tombstone, whole ordered versions and live result. This test-only
loopback fixture seeding is not a streamed publication implementation,
nor a new remote write or product activation. Scope remains known
explicit selected current roots; no discovery/global newest claim.
Future durable staging/publication must independently bind and
revalidate actual immutable objects and old observed bases.
