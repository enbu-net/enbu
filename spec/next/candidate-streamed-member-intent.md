# Isolated signed local streamed member intent candidate

Separate local-only canonical schema/domain
`enbu.next.local-streamed-member-intent.v1`, version 1. It reuses
the existing local member SHA384 canonical body digest transcript
and existing fixed composite signature encoding, **not** a normative
protocol hash/key/schema change. Prior buffered pending and authority
issuance remain unchanged. The canonical body includes exact
original accepted position, actual member, mode, Root/Grant/Anchor/
Snapshot locators, complete checked owner sequence and canonical
sorted exact selected-root set, exact signed Commit/encrypted Changes,
physical descriptor manifest and binding, and SHA384 of the canonical
ordered VersionID array. The clear VersionIDs themselves, artifact
names, metadata, plaintext, DEKs, private identity, and material
ciphertext bytes are not embedded. The signature binds the actual
ciphertext objects by exact manifest and encrypted signed references.
The body/frame and fixed signature size are bounded before signing;
local intent owner context follows existing bounded local history.

Newly authored streamed preparation retains its private immutable
original exact selected context, captured from the same checked access
used to prepare. A detached read-only reopened observation cannot
manufacture this type or mint original intent. Re-signing original
context requires exact match to actual supplied current witness and
same selected set (canonical order-insensitive), plus fresh full
staged signerless recheck and actual own card signer match; one
additional local intent signature. Recovery accepts no caller selected
override and no signer: derive original selected set from canonical
body, require exact independent known accepted witness / own card /
position, verify signature before staged readback and independently
derive ordered versions from authenticated/decrypted whole Changes,
compare signed local version digest and validate old/new material,
whole replay and exact physical descriptor root. The result is a
separate verified local signed intent observation, not a publication
or durable issuance receipt. No fresh signature on recovery and no
file persistence or remote write.

Actual synthetic fixture with two original selected signed roots
(one unrelated to edits but still bound), mixed replace/delete/create,
three new Pack positions and more than 4MiB of material: local signed
wire 13,761 bytes, no plaintext/clear version IDs or material bytes.
Independent mirror of canonical body/frame verifies actual local
signature and exact ordered version digest. Changing selected set
(even dropping the valid but unrelated root), wrong scope/signer,
too-small body limit and missing staged object fail prior to local
signature. Reordered same set accepted. Fresh signerless recovery
GET7 manifests/20 blobs and three local independent Pack reads,
zero new signatures/stage/publication writes, unchanged pin;
exact original wire and recovered version order. Wrong position/role,
caller selection override, noncanonical frame, wrong local domain,
tampered signature/context/physical binding/versions, swapped actual
independently valid prepared bytes or different actual ciphertext
spool, missing old/new blob fail closed. An independently signed
wrong version digest under the actual synthetic member key passes
signature but fails fresh authenticated version comparison. Separate
independent transcript tests verify both existing composite suites
and reject altered digest/domain; not whole hardware workflow proof.

No local FS/outbox/atomic lifecycle, provider upload/readback,
cleanup/GC, current-product/CLI/GUI/default activation, global latest
or anti-rollback claim. Next durable staging must keep signed compact
intent plus immutable ciphertext objects, verify exact local and
remote bytes before any completion, and tolerate process death
without re-signing or leaking material. This candidate does not
assert later availability or original operation uniqueness across
rollback of all valid local state.
