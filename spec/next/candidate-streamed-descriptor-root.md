# Next independently staged descriptor-only candidate (design)

After primitive exact gate and publication. Keep existing main,
candidate stream crypto and prior full-bundle encoder behavior.
No new normal signing/outbox/publisher code yet.

1. Reuse same full independent material readback loop, returning
an opaque internal checked descriptor inventory (scope/workspace,
declared size, full plaintext digest, ordered (ObjectID, wireBytes)
for each validated chunk). It contains no DEK or raw ciphertext and
is created only after all exact readback digest/AEAD/order/length
and budget checks pass. Existing verifier returns error-only as
wrapper, preserving behavior with no second scan. Valid repeated
full chunk references preserved in ordered material list; unique
owned object list retains first-occurrence order and exact size,
conflicting repeated size refuses. Checked observations do not
prove subsequent spool/remote availability, writer authorization
or signed root acceptance; no durable reuse. Future fresh publication
must independently check actual object bytes again.

2. Actual current fixture encoding facts: CandidateFixtureRootID =
SHA256(domain, role, owner statement/object). CandidateFixtureManifestID
= SHA256 of sorted unique canonical CBOR descriptors (ObjectID,size);
the physical OCI manifest SHA256 is independently computed over
standard JSON preserving layer order and exact owner/role/index/
placement annotations with empty config. Existing BuildFixtureReader
rejects duplicate object descriptors; repeated material chunk refs
are separate valid semantics. Descriptor-only candidate pure helper
should bind exact owner/role and object inventory obtained from actual
checked source, not arbitrary UI descriptors. Checked positive size,
count and arithmetic; preserve ordered layers separate from sorted
logical index. Use existing canonical CBOR and JSON encoder/decoder
strictness and fixture-specific budgets. No provider retention proof.
Return only semantic locator plus physical manifest descriptors/bytes,
not whole encrypted object contents. Distinguish exact same semantic
locator but valid reordered physical manifest from expected exact
physical binding: ordering differences must fail when checking a
supplied expected physical binding.

3. Tests compare exact full-bundle BuildCandidateFixtureReader and
EncodeCandidateOCIFixtureRoot on the same actual ciphertext objects
and exact synthetic-owner record, including intended full material
chunk order, multi-object root, valid repeated material refs dedup
descriptor layer (not collapsed material positions). Prefer real
signed synthetic test-only Commit and encrypted Changes from existing
fixture methods if straightforward; descriptor proof does not by
itself authorize signer/root/commit. No production signing extension.
Reject missing/wrong owner/role, swapped order vs expected physical
binding, duplicate/conflicting/zero/oversize object descriptors,
wrong index/manifest binding, missing/corrupt/truncated staged pack
before readback, wrong scope/semantic context. Preserve logical
order-independent and physical order-sensitive results byte-identical
to legacy encoder. No actual remote writes, no outbox changes, no
production/default activation. Source inventory live only for this
observation; not detached availability attestations.

4. Further actual writer service/descriptor source only after this
slice proves selected inventory. New signed local streamed wrapper,
opaque rooted ciphertext source, independent complete readback
before publication/cleanup are separate reviews and exact gates.

## Implemented one-material proof

The candidate now obtains a private fresh-readback inventory containing
the ordered Pack object IDs and exact observed wire sizes. No source
bytes or DEK are stored in that proof. The existing verification-only
path does not allocate the descriptor inventory. The encoder combines
the checked inventory with the exact Commit and encrypted Changes
bytes, then builds a descriptor-only logical index and physical OCI
manifest using the same encoding routine as the buffered fixture.
Workspace and scope, expected owner, order, unique layer object
count, individual sizes, aggregate plan limits and physical binding
are checked; the synthetic signer and Changes contents are verified
independently in tests. This helper itself is structural only.

Focused tests on one material of two positions verified exact legacy
logical and physical bytes, including distinct chunks (four unique
root layers, 1,275-byte OCI manifest) and repeated full chunk (three
unique root layers, 1,127-byte OCI manifest). Reordering the same
layers preserved the logical index and changed the physical binding;
expectation mismatch was rejected. Missing/truncated spool input,
incorrect semantic context or ownership, malformed size/budget and
physical-reference mismatch failed without yielding a descriptor proof.

This slice does not address multiple materials, durable availability,
actual signing authorization, publication, product activation or
live registry behavior. Prior streamed-memory measurements refer to
the separately tested primitive, not this descriptor refactoring.

## Multiple material observations, separate extension

Candidate-only batch readback accepts an explicitly bounded ordered
list of materials, each independently verified through the existing
digest/AEAD/size path. The operation decreases remaining plaintext,
material-request, chunk-position, fetched-plaintext and cumulative
ciphertext-occurrence budgets before the next material. Any failure,
including after an earlier material completes, returns no observation
list. Descriptor construction independently subtracts the same bounds
again, rejects mixed workspace/scope or incomplete observations, and
preserves material order and first-occurrence unique physical layers.
Repeated valid Pack references across materials remain repeated
logical positions; all reads count against budget, and only matching
wire and plaintext sizes may share a unique layer. The physical root
budget separately accounts for unique blob bytes plus the canonical
index and exact owner-prefix bytes.

Two independently generated material keys and 3 actual readback
positions yielded five unique root layers and a 1,427-byte physical
manifest. A separate third signed artifact referring to exact already
existing material raised independent readback positions to five, with
the same five unique root layers and a 1,428-byte manifest (distinct
signed/encrypted Changes prefix). Both fixtures use actual temporary
ciphertext readback, independently verify the synthetic Commit
signature and the exact decrypted ordered Changes edits, and compare
the legacy full byte-bundle locator, layer descriptors, exact OCI
bytes and physical digest. Reordered material inventory retains the
logical index but is rejected against the expected original physical
manifest. The cumulative exact plaintext/chunk/wire boundaries pass
readback; adding prefix/index must still fit physical-root budget.
One-unit overages in each aggregate limit, incomplete or mixed
scope/workspace, contradictory repeated IDs/sizes and missing later
blob reject without partial result.

This is still structural descriptor evidence, not actual writer
authorization, a production material reuse rule, durable availability,
outbox, provider publication, or a deployed/activated path.
