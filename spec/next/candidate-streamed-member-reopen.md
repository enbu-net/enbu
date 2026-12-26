# Isolated signerless staged re-open observation

A separately typed candidate read-only result is intentionally not
newly authored preparation or durable local intent. Inputs are a
known accepted member position/witness and own recipient identity,
explicit current selected root locators, copied exact signed Commit,
encrypted Changes, expected ordered versions and descriptor binding /
physical manifest bytes, and a **read-only** staged ciphertext source
(no write method or signer). Expected bytes/IDs are not trusted.
Bounded input checks validate exact prefix owner/hash/context/sizes
and independently parse the exact manifest descriptor set/semantic
binding. Actual operation reopens known Root/Grant/Anchor, current
seat/card/write role, selected signed replay, new envelope signature
and encrypted direct Changes. Edit shape and observed bases derive
only from the actual signed/decrypted ordered edits; no plaintext,
raw key or input metadata supplied. Exact existing sole live base
material rechecked, replacement cannot reuse the old Blob DEK,
old+new aggregate material budget maintained, whole replay applied,
fresh new material checked from the read-only stage, exact unique
descriptor inventory and ordered physical OCI manifest reconstructed.
Both semantic and physical binding/bytes and ordered versions must
match. A separate delete-only stage has no new material observation
and rebuilds the exact signed/encrypted prefix. Returns copied
records/manifest/versions, no raw key/plaintext/full ciphertext.

Actual synthetic fixture constructs a fresh accepted member witness
and independent source operation after original mixed prepare,
provides copied staged inputs and a separate read-only store over the
same ciphertext-only directory, and invokes no signer. Real mixed
replace/delete/create re-open: GET6 manifests/18 blobs of known
current/base proof, three local fresh Pack reads, zero signer/local
stage writes or publication writes, no pin mutation. Exact binding,
manifest, ordered versions and signed/encrypted prefix equal original
expected bytes; modifying caller input cannot mutate result.
Separate delete-only with exact old-base budget and zero new material
reads succeeded. Wrong member identity/read role/position, missing
or duplicate selection, changed exact record/Changes/owner/versions,
one-unit combined request/chunk/fetched plaintext overages, altered
order with independently recomputed physical manifest digest (same
semantic descriptor set), actual old Blob missing and new staged
Pack missing/truncated fail closed. After existing test-only buffered
ordinary Cut advanced the actual accepted Anchor, the previous staged
direct Commit failed under the newer witness without new stage reads.

No signer, reader plaintext or secret key inputs, persistence, local
outbox, publication provider, authority issuance or activation.
No original-intent attestation, cold-discovery/global-newest claim,
future availability or power-loss guarantee. A future durable
candidate must bind the original exact selected position/roots,
immutable staged objects and operation identity to an independently
checked local signed intent, retain failure/readback semantics and
never upgrade this observation to a publication authorization.
