# Next protocol authoring/repository service migration plan (review)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The existing `pkg/artifact/repository` is the current protocol's
Control DAG/epoch implementation. `Repository.OpenControls` discovers
all Control objects and loads the genesis/ancestor graph;
`OpenEpoch` validates existing wrap plans. `app.ArtifactInit` calls
`repository.Initialize`; `app.artifactSession` embeds the existing
`repository.Workspace`, and `artifactPin` stores Control, Proof and
replica state. `pkg/storage.Store` addresses old per-kind revisions
with Publish/FetchHead/Discover/Delete. These are not the next protocol
Root/Grant/Anchor/owned-root contracts. Replacing one call or relabeling
existing receipts would silently activate incompatible semantics.

## Stage 0: resolve and review normative wire

- Confirm candidate signature transcript, signing-key cardinality,
  canonical decoder bounds/unknown-vs-invalid, card identity continuity
  and exact Root/Grant paths with spec/model owners. No "test passed"
  claim from currently skipped non-main hosted CI jobs.
- Resolve candidate symmetric AEAD framing/domain/nonce and exact HPKE
  provenance, review old/current generation separation. Candidate fixtures
  use a proposed format, not a final security contract.
- Decide the typed dual-content reference transport locator and card
  fetch provenance. The spec's SHA384 semantic IDs and SHA256 OCI
  descriptors are distinct; no ambient owner index. A first local-only
  writer may use the proposed tuple in isolated candidate format,
  never production signing until normative decision.
- Approve all unresolved role/recovery/baseline/horizon/deletion
  semantics separately; keep unknown and review-needed explicit.

## Stage 1: isolated authoring boundary (parallel package, no app activation)

Propose `pkg/artifact/nextrepo` (or equivalent well-named package).
Keep `nextwire` deterministic canonical records and `nexttrust` pure
verified-input operations. Do not export caller-asserted booleans for
authorization, decrypted data or a verified pin.

First deliverable: prepare a synthetic local-only genesis/init plan
with actual fresh cryptographic randomness, actual device/card and
threshold, directory workspace ID derived from genesis statement,
initial emergency Grant/Anchor and exact owned-root objects. Return
explicit immutable publication plan, no transport write. Verify
independently with the existing checked fixture reader, not the same
writer's assumptions. Use existing `pkg/signing`, `pkg/age`, standard
HPKE/AEAD APIs, `secretmem`; never copy deterministic fixture seeds or
nonce markers into a production-capable authoring path. Bound input
sizes and verify exact generated object references. The writer's
output is untrusted until normal verifier succeeds.

Then independently implement Commit + Changes + material chunk
authoring against a verified scope/author role and exact Anchor pin.
Follow with cut builder (replay outcome, Coverage exact applied set,
Snapshot audit/readback, authority-issued state), then membership
tree/role changes, staged reader-removal re-encryption and threshold
Grant handover. Each slice needs read-after-write equivalent
independent acceptance and negative tests. Avoid broad "all APIs"
PR ahead of known-good minimum.

## Stage 2: next storage shell

Define next-specific `Put, Get, Publish, Discover, Retire` from
spec/next rather than adapting old per-kind control listing by name.
Separate placement, exact content ID and descriptor, immutable
ownership, logical root, physical manifest and provider version
identity. Direct blob lookup verifies both hashes and size if
dual-reference adopted. Keep retained permanent control packs in
their original known roots; each Snapshot and term carry root owns
the complete live retained objects required by its lifetime.

Use loopback miniocir/strict HTTP and fresh readback for OCI; local
and S3 fixtures with explicit owner manifests. Fault injection:
missing/wrong blob/descriptor/root, stale tags, forked names,
bounded page/chunk requests, partially completed publication and
local graph deletion. Provider semantics cannot be inferred from
mock: GHCR public facts only under current user authorization and
documented copy fallback; no live account/package write or retirement.
S3 or local copies must independently own data according to contract.
No broad list fallback and no global repository object search.

## Stage 3: durable local state / crash recovery

Create a separate next-format state type and namespace:
- pinned Root and per-scope Anchor exact references, verified role
  baselines, fork/review status, trusted snapshot/known retained
  Coverage and bounded cached transport data;
- pending own Commits/outbox with original signed bytes, local working
  copy base/version, reviewed import intent and receipt;
- Authority issuance record persisted before publish, monotonic
  term/sequence protection, exact pending deletion plan and rekey
  progress.

Reuse proven short-lock/compare-generation/atomic-file pattern from
`app/artifact_pin.go` (never hold lock through remote I/O), not the old
CBOR pin schema. Version and bound state; make crashes between
prepared/published/readback/pin transitions idempotent. A wrong,
missing or stale remote object is not an accepted pin, and a newly
read candidate is not approved until durable state commits. Test
parallel sessions, restored backups/forks, lost network, partial
publication, corruption, retired horizon and local write conflict.
No secret-bearing debug logs or raw plaintext persistence outside
the approved local encrypted/working-copy boundary.

## Stage 4: shared app service seam and real end-to-end acceptance

Expose next protocol through a new shared app service/provider rather
than direct legacy `artifactSession.Workspace` coupling. Keep the same
user-visible operation semantics for CLI, GUI and VS Code with one
backend: init/join, local files/dotenv, edit/add/delete, pull/push,
history, members/role transfer, error/review state and recovery.
First use an explicit isolated local test entry point (e.g. test
binary or private test harness) and synthetic fixtures; no default
CLI or desktop behavior changes yet. Stable typed status/errors;
real GUI operations verify state actually reflected rather than
brittle screenshot equality. Preserve cross-platform Windows/macOS/Linux
and existing runner/job constraints.

Acceptance before January beta activation: exact next wire review,
real authoring/independent verifier with fresh process, durable pin,
all backend-specific contract outcomes, required CI/independent models
and tests, actual 60-admission and 1,000-device/3,000-device scenarios,
separate writes/readback/request/bytes counts and no cap weakening,
actual native GUI workflow and package smoke. No published beta
claim before these gates.

The user does not need old protocol compatibility for beta. A new
format marker/state namespace and explicit new initialization are
therefore acceptable, but never silently overwrite old user data or
interpret old pins/objects as new. Do not activate the old
`pkg/artifact/repository` adapter or default app until the end-to-end
new protocol gates are met. Decide the final switch only after actual
implementation evidence and review.

## First actual authoring slice

`nextrepo.PrepareCandidateGenesis` now constructs an isolated one-device
candidate genesis plan. The caller supplies its owned real composite
Signer and public age recipient; the function does not generate or
return a persistable caller identity. It generates cryptographically
random scope, person, approval, root secret, leaf seed, page key and
fresh AEAD nonces, standard age and HPKE wraps, and deterministic CBOR
records. Workspace identity derives from the signed genesis statement,
not a separately chosen workspace UUID. Existing app identity creation
currently takes a workspace ID; a later real app integration therefore
needs staged generation then persistence under this derived workspace,
rather than writing a different identity namespace before signing.

Output contains only signed public records, public metadata/locators
and encrypted packs, not raw scope keys, seeds, signer or age identity,
or plaintext roster labels. The preparation API has no Store, filesystem,
identity manager or app parameter and performs no publication, persistence
or pin mutation. A test creates fresh actual software composite signer
and hybrid age identity, checks two independent fresh plans with the
same caller device but different scope, workspace, genesis and Anchor,
and checks that its working directory remains empty and the private
roster label does not appear in any returned wire object.

The independent nexttrust verifier consumes the actual emitted bytes,
checks a one-owner threshold, exact directory scope and Root/Grant/
Anchor signatures, complete initial membership, selected seat/leaf/
card authorization, actual age/HPKE key path, authenticated empty
Snapshot, History and Coverage under their own roots. A separate replay
also checks an empty live set. Wrong identity, invalid recipient,
cancelled/budget-limited preparation, missing History or Coverage
reject. This is a candidate-format authoring proof, not an app-visible
workspace or production wire/security approval.

## Actual one-create Commit authoring slice

`nextrepo.PrepareCandidateCreation` opens the actual initial scope and
authenticated roster through nexttrust, requires the active device's
write right and exact matching signing public key, and verifies the
initial empty Snapshot before authoring. There is no caller-supplied
scope key, author assertion, existing ID, durable pin or network
transport in the preparation API. It supports one fresh creation
only in this initial candidate context; other live-set/merge/update/
remove/import/late-edit cases are not yet supported by its writer.

It chooses a fresh random creation nonce bound to the verified
Anchor, encodes exactly one canonical edit, seals Changes with the
actual opened scope key, and signs the Commit with the authenticated
writer's signer. Inline bytes are encrypted in Changes; explicit blob
mode generates a fresh per-version DEK, splits material into fixed
4 MiB chunks and independently seals each under fresh random nonces.
The output plan includes only signed public Commit, encrypted Changes
and owned encrypted chunks plus exact typed locators; no plaintext
key, metadata or raw data is returned. Shared authoring-only framing
is isolated under internal/nextcandidate, independently opened by
the existing nexttrust verifier.

Independent tests use real newly generated genesis identity, inline
and 4 MiB+17 byte binary data, replay the exact emitted signed
Commit and full-read the actual material, check immutable source,
distinct random identities and ciphertext for duplicate preparations,
wrong signer/recipient and a real matching-signature read-only device
denial. Budget checks reject excessive chunk count/bytes without a
plan. An explicit separate strict loopback publication test pushes
only synthetic plan objects, then a fresh no-cache reader verifies
the complete genesis and actual Commit/material bytes over HTTP.
Preparation itself never publishes or persists.
The local end-to-end synthetic binary trial measured 20 HEAD, 20 upload
POST, 20 blob PUT and six manifest PUT; fresh genesis and replay
verification then made ten manifest and 39 blob GETs, including both
material chunks. Full 4,194,321-byte plaintext SHA384 matched. These
are fixture counts, not production/GHCR latency or activity estimates.

## Actual first-Cut authoring slice

`nextrepo.PrepareCandidateFirstCut` accepts exactly one genuine direct
fresh creation under an actual verified initial empty scope, including
the checked initial Snapshot, History and Coverage. It independently
checks the signed Commit and author's active write role, authenticates
Changes, and runs the pure replay core. The cut author must be the
current verified Grant Authority and have its exact signer; a real
different active reader with a matching device-signing key cannot
issue the cut. No caller asserts a replay result or supplies raw keys.

The successor is signed by that Authority with exact same-term
previous/skip links, unchanged keys, and the initial Anchor as horizon.
Its new permanent control root owns only the newly introduced Anchor
record, leaving unchanged control packs in the prior permanent root.
The new Snapshot authentically encodes the complete one-edit replay
view and independently owns all retained material ciphertext. Every
chunk is read from the exact source Commit root, authenticated and
checked against the full plaintext SHA384. A repeated chunk digest is
hashed once per material occurrence but owned exactly once in the new
root. No retained material is re-encrypted or omitted. Coverage holds
the exact single applied Statement ID; there are no handles.

For the nonempty cut the writer also creates one encrypted chronological
history page under the accepted predecessor's audience key, with exact
predecessor Anchor, term/sequence, covered Commit and author identities,
one complete set-operation edit summary, zero omitted groups and no
invented wall-clock timestamp. The encrypted current history index
contains only the page reference. The independent checker parses and
audits these authenticated fields separately from actual data replay;
an intentionally signed false edit count rejects as a history mismatch
while the ordinary data Snapshot/Coverage projection still checks.
A missing history page or retained chunk in the new owned Snapshot
fails exact-root lookup, even if an older root still owns the bytes.

Actual fresh strict loopback publication and independent readback of
a genuinely generated genesis, Commit, and first Cut passed with both
25-byte inline material and 4,194,321-byte binary (two chunks). The
inline path used 23 HEAD/POST/blob PUT each and nine manifest PUT;
binary 25 each and nine manifest PUT. Fresh verification used nine
manifest GET and 22/24 blob GET respectively. A separate 8 MiB+17-byte
fixture checks repeated digest order with two owned unique chunks
and three authenticated material positions. Wrong signer, genuine
non-Authority, local budgets, wrong history and missing owned material
are rejected. Preparation itself never publishes, saves a pin, or
mutates the source.

This is only one direct creation and its first cut, not generic
compaction, history omission/retention, multi-Commit audit, late
imports, deletions, recovery, recurring cuts or newest network pin
selection. Current candidate-format crypto/transport still awaits
normative review; no product service or provider retention approval.

## Candidate verified pin and actual local durability slice

Separate `nextpinlocal` is an explicitly opened dedicated directory,
never the current app pin or default service. `nexttrust` creates an
opaque receipt only after exact OCI fixture readback: initial receipt
requires the complete signed one-owner genesis, actual role/key path,
owned empty Snapshot/History/Coverage; the first-cut receipt rechecks
that genesis and exact signed successor, replay, owned material and
chronological history. A prepared plan, zero receipt, caller boolean
or locally loaded value does not constitute verification. OCI fixture
transport supplies untrusted bytes; this is not a production provider
publication/durability or newest-network-pin attestation.

The pure pin decision stores only typed public workspace/scope/device,
Root/Grant/Anchor exact references, term and sequence, candidate format
version and local compare-generation. No plaintext, material DEK,
scope key, signer, private identity or credentials. It requires
expected generation, exact identity/predecessor, rejects backward
sequence and distinct same-position statement forks, conservatively
preserves the exact envelope when the statement is equal, and permits
idempotent resubmission of an identical current receipt without
incrementing generation. This candidate supports only verified
single-owner genesis and its first same-term Cut, not general durable
recovery, late imports, handovers, cached state or pin advancement.

The shell holds the existing OS-backed exclusive lock only across
read/decision/atomic local write/readback; no remote operations under
lock. A new root-relative fsutil atomic helper uses exclusive random
same-directory temp creation, mode 0600, file sync, checked old
lock-handle identity immediately before rename, existing transient
rename retry, and best-effort directory sync after rename. The root
capability remains independent of a renamed/replaced original path.
Pin and lock must be dedicated regular files, symlinks rejected.
Loaded canonical CBOR is bounded and malformed state is never silently
overwritten. Existing app persistence continues unchanged.

Tests include actual independently published loopback OCI genesis +
4,194,321-byte Commit + first Cut, fetched by a fresh verifier before
local receipt commit/readback; actual separate process death after
synced temporary file and before rename leaves old generation1, and
after successful rename/readback leaves new generation2, with the OS
lock reacquired by a separate process. Also tested concurrent expected
generation (one winner, one stale), idempotent retry, actual signed
same-position fork, rollback, foreign identity, missing/zero receipt,
corrupt state denial, injected pre-rename interruption, directory
replacement, symlink pin/lock and displaced lock detection.

The observed process-crash tests and permission/rename tests are from
the local Linux environment; no Windows/macOS native result or
power-loss durability guarantee is inferred. Directory sync is
best-effort as in existing fsutil. The dedicated state directory and
OS account must be trusted: a hostile local actor can modify/roll
back an old valid local file or replace a lock after validation.
No secure monotonic TPM/hardware anti-rollback, production pin
migration, current default app activation or provider write follows.

### Candidate first-Cut issuance outbox (local, not activation)

The isolated candidate pin directory now has a distinct
`next-candidate-issuance.cbor` outbox. Its bounded (64 MiB local maximum,
4,096 owned objects) deterministic local CBOR contains only the previous/
next public identities and the three exact signed/encrypted owned roots.
A SHA-384 corruption checksum is not a disk authentication MAC. Loaded
bytes are not authorization: retry requires the independently verified
genesis receipt, actual verified prior context, full signed successor,
Snapshot, Coverage, chronological history and selected material proof.
Every pending object must be consumed by that proof; unused object bytes
are rejected rather than potentially published. No keys or user plaintext
are staged. The local limit is not a protocol maximum.

Under the same rooted OS lock, stage compares the exact previous pin and
generation, persists and rereads exact bytes before any explicit caller
publication. An identical retry is idempotent; another signed statement
or alternate exact envelope/root set at the same position is refused.
The candidate pin cannot advance through its ordinary commit while the
outbox exists. The isolated local HTTP test publishes the Snapshot first,
interrupts, then reopens and independently verifies the pending plan,
reuses exact immutable bytes, publishes data/Coverage before the signed
Anchor, and independently rereads the exact candidate roots. Only a
matching verified readback receipt (including exact three fixture
locators, not just the Anchor statement) can advance the pin, followed
by successful readback before deleting the pending file. A retry after
pin advancement but before removal is idempotent at the current local
generation; stale generation does not silently advance. Corrupt or
conflicting pending bytes are never overwritten.

Actual subprocess death tests cover before stage rename, after stage,
and after pin verification before cleanup. The local HTTP fixture covers
partial publication and exact retry; it is not evidence of GHCR behavior,
power-loss durability, remote head visibility/distributed consensus,
cross-process private key persistence, or native Windows/macOS execution.
No current application path, production authoring, durable newest-head
contract, or remote retirement path is activated.

### Isolated local first-Cut begin/resume service

`nextissuancelocal.Service` joins the isolated candidate pin/outbox with
the loopback-only OCI adapter, still outside the current app. It accepts
only the six explicit prior fixture bindings, an existing dedicated
local state directory, and bounded operation settings. Begin requires an
already independently checked prepared plan; stage persists it before
any new writes. Resume needs the exact pending local bytes and actual
reader identity in memory, **not** the former signer or original plan.
It obtains a fresh genesis receipt from the actual local OCI source
and verifies predecessor, creation and each pending object against
that exact backend context; not a trusted caller-provided object map.
The complete prospective binding set is checked before writes.

The service publishes Snapshot (including material), Coverage, then
the signed permanent Anchor in one bounded publication operation.
A newly constructed read-only transport independently verifies all
exact roots/selected material/history before the local pin may advance
and the pending file may disappear. An already-pinned exact retry
verifies again without publishing. Missing or corrupt prior bytes prevent
all new writes; failures during or after any immutable manifest PUT or
fresh readback preserve the local pending plan and old pin. Actual
loopback HTTP tests inject rejection before each of the three manifest
PUTs, acceptance with a failed response after each, and fresh readback
failure, then reopen the service and retry without re-signing. A local
pending-directory-entry resurrection after successful cleanup is also
tested as an explicit simulation, not a real power-loss guarantee.

This service is a candidate first-Cut slice only; it does not guarantee
remote atomic multi-root visibility, current head discovery, generalized
authoring, native platform crash durability, GHCR parity, or production
compatibility. There is no existing GUI/CLI invocation.

### Actual second same-term update and Cut

An isolated second direct update now starts from the exact independently
verified genesis, first creation and first Cut. The verified first
Snapshot has exactly one current version; the author checks the
caller-supplied expected version against that actual version and its
writer identity before generating a new signed Commit under Anchor 1.
The update observes that exact previous version, preserves artifact ID,
and produces a new version with newly encrypted material. The second
Cut verifies the exact direct signed update, whole-Commit replay,
complete canonical Snapshot and its own Coverage delta; the two cuts
retain the exact genesis horizon and both predecessor skip links.
Neither first Coverage nor a prior Commit is copied into the next
delta. No retroactive retention, pruning, concurrent edit merging or
key/term transition is implemented by this slice.

The new Snapshot independently owns both history page ciphertexts,
preserving the first page byte-for-byte and appending a sole chronological
page for the second accepted Commit with the same-audience previous-page
link. Its encrypted index contains only the two opaque IDs in oldest-
first order. The verifier rereads both old and updated full material
from their own retained Snapshot roots, with one shared bounded material
budget; it checks chronological history and exact prior page ownership.
No old ciphertext is claimed erased, kept by the updated Snapshot, or
deleted from storage. A correctly signed but semantically mismatched
second history group is a distinct display-history audit failure.

Actual local HTTP publication tests issue the original creation, first
Cut (Snapshot then Coverage then Anchor), second update, second Cut in
separate operations. They independently verify the two binary versions
and the exact retained three-Anchor/two-receipt sequence. Missing carried
history, stale expected version, old Commit offered as the new update,
and insufficient material verification budget fail closed. This is not
generalized durable outbox/pin support for seq2, integration into the
existing application, or GHCR/provider runtime evidence.

### Durable second-Cut continuation

The same isolated local pin/outbox wire, opaque successor proof and pure
expected-generation CAS now cover the verified seq1→seq2 transition.
The candidate state accepts sequences 0, 1 and 2 only; it is not an
arbitrary newest-head receipt. A successor must name the exact current
predecessor, same workspace/scope/device/Root/Grant/term, and increment
the sequence by one. A verified seq2 receipt cannot skip genesis's
first successor. A previously accepted exact position remains
idempotent; rollback, fork/alternate envelope and stale generation
remain distinct. No per-sequence pin persistence algorithm was added.

The pending wire is the same bounded object-inventory format: exact
prior/next positions, three signed/encrypted root bundles and local
corruption checksum. Second issuance additionally checks the exact
first-Cut receipt (including root locators), old full material and
chronological history, then actual new update, delta Coverage and new
material. Unreferenced pending objects cannot enter the publisher.
Service BeginSecond/ResumeSecond select the actual verified second
step, then reuse the same staged pending, ordered local publication,
fresh receipt and atomic pin completion path. Only ten exact prior
bindings are supplied (six bootstrap/creation, three first-Cut,
one second update Commit); no global discovery or live registry.

A real loopback test initializes genesis, completes first issuance to
generation 2, publishes the direct update, stages second issuance,
interrupts after server acceptance of the second Coverage manifest,
and reopens a fresh service. Same-position sibling plan and stale
generation are refused without writes. Exact resume advances to
generation 3 with seq2, both independently owned binary versions
and history verified; completed retry performs zero writes.
An independently obtained seq2 receipt cannot advance a fresh
genesis-only pin, and seq1 cannot roll back seq2. Authoring, publication
of the update Commit itself, term change, generalized arbitrary
sequence, old-root retirement and existing CLI/GUI activation are
still outside this narrow candidate shell.

### Generic bounded retained same-term sequence and typed history

The isolated author/checker now handles an explicit 1–64 nonempty Cuts
with unchanged key/roster and retained exact genesis horizon: one initial
creation followed by direct compare-version updates to the same sole
artifact. The newest and prior Skip refs are derived from exact retained
Anchor identities, not caller assertions. This local fixture limit
(also 8 MiB total ciphertext history budget) avoids implicitly assuming
pruning/truncation, unsupported multi-artifact/merge semantics, or
unbounded resource allocation. It is **not** a product lifetime or
membership cap; the actual protocol's retained-history rules require
separate verification. No earlier roots are retired or deleted.

A full retained-chain verification independently checks each exact
signed Commit, whole-Commit Snapshot projection, delta Coverage and
one chronological display page in the same operation. A page is
decrypted and audited once at its introducing Cut. The current signed
index must append exactly one opaque page ID, and the current Snapshot
must independently own each referenced old ciphertext page. Earlier
intermediate copies are not refetched or claimed available. Typed
history observations include accepted term/cut sequence, previous
Anchor, Commit, author, artifact ID and a numeric operation. They are
display observations, not independent data acceptance, reliable
timestamps or prune authorization. An explicitly bounded sorted set of
selected old/new Cut positions can have full material verified from
its own root; unselected historical material is not claimed available.

The public author independently opens the current exact retained
sequence, verifies latest selected material and current history
ownership, checks expected version and signer, then uses shared
signed/encrypted update, projection, material and history helpers.
A new Snapshot copies all prior history ciphertexts unchanged and
appends the actual new page. The bounded test author exercised real
third and fourth Cuts without more sequence-specific implementations.
A separate test-only incremental author fixture builds 60 actual
signed/encrypted inline Cuts (not 60 members/admissions). Fresh
verification of those exact local HTTP roots used:

| Retained Cuts | Manifest GET | Blob GET | Response bytes |
| ---: | ---: | ---: | ---: |
| 1 | 9 | 22 | 55,343 |
| 8 | 37 | 78 | 189,051 |
| 32 | 133 | 270 | 779,937 |
| 60 | 245 | 494 | 1,722,627 |

Request count is linear for this full audit (4n+5 and 8n+14);
response bytes grow as per-cut signed encrypted history indices and
manifest descriptor sets grow. This is not routine incremental pin
or selected data read performance, not timing evidence, not the
60-admission request cap, and not a GHCR/provider retention claim.
The bounded proof currently revalidates explicit retained ancestry;
a future exact opaque prior receipt can enable incremental verification
without claiming a freshly loaded untrusted local pin is that proof.

### Live bounded receipt and incremental verification/read

A full actual OCI retained-chain audit can now construct an opaque live
bounded successor receipt for the single-owner, unchanged-key candidate.
It contains only exact previously verified Anchor references and opaque
history-page object IDs/sizes alongside the public pin value and exact
cut locators. No raw keys, decrypted Snapshot, history metadata, or
persistent proof cache is included. A decoded local pin state, zero
value, or older candidate receipt without this verified context cannot
manufacture it. In particular, after a restart the explicit retained
chain must be independently audited again; a future durable verified
state needs a specified local trust/authentication model, not assumption
that arbitrary disk contents are trusted. These are still candidate
sequence 0–64 local bounds, not product lifetime limits.

An incremental operation reopens actual initial signed Root/Grant and
unchanged key/card/roster context, verifies the exact already-pinned
signed Anchor and current Snapshot against the live receipt, then
authenticates the new direct Commit, exact skip refs, delta Coverage
and canonical next Snapshot. No old Commit/Anchor/Snapshot lookup or
search is needed. The new Snapshot's current history index must append
exactly one page to the previously verified opaque list; old carried
ciphertexts are independently fetched and checked for exact ownership
and identity, but are not decrypted again. The old receipt does not
imply old blobs are still available or that the newest network head has
been discovered. A direct opaque update can author against actual
current material; authoring a Cut copies and checks new update material
and the carried old page ciphertexts, without re-reading all historical
materials or treating unavailable historical bytes as erased. It does
not yet persist or automatically publish this generalized successor.

Ordinary exact pinned-current data read does not read history index
or pages at all; a missing historical blob does not prevent selected
current data verification. Incremental **full successor receipt**, by
contrast, checks every old history ciphertext owned by the new root
and rejects missing objects. This extra work is not discarded without
a verified retention contract. Actual minimal-binding local OCI
measurements on the same 60-Cut inline fixture:

| Context | Manifest GET | Blob GET | Response bytes |
| --- | ---: | ---: | ---: |
| Restart full live receipt, seq 7 | 33 | 77 | 182,006 |
| Restart full live receipt, seq 31 | 129 | 269 | 764,451 |
| Restart full live receipt, seq 59 | 241 | 493 | 1,697,537 |
| Ordinary pinned read, seq 7 | 5 | 21 | 59,278 |
| Ordinary pinned read, seq 31 | 5 | 21 | 66,515 |
| Ordinary pinned read, seq 59 | 5 | 21 | 74,820 |
| Incremental full successor, 7→8 | 9 | 36 | 82,247 |
| Incremental full successor, 31→32 | 9 | 60 | 108,373 |
| Incremental full successor, 59→60 | 9 | 88 | 138,490 |

Ordinary read requests remain constant; bytes include the growing
current Snapshot manifest. Incremental full successor manifests remain
constant, blob reads grow only with the explicitly rechecked carried
history pages (n+28 in this workload), not replay of history Commit
roots. Full restart is a distinct linear-request retained audit.
These are actual local fixture reads, not GHCR or real admission
latency, not the old 32-request complete lifecycle cap, and not yet
a general provider retention proof.

### Generic live-receipt durable successor service

The same candidate bounded local outbox, immutable exact root inventory,
ordered local publication and compare-generation pin transaction now
support the actual incremental bounded successor beyond seq2.
BeginIncremental/ResumeIncremental require a live bounded predecessor
receipt and the seven exact prior/working local OCI bindings (initial
Root/Grant/Anchor, exact current Anchor/Snapshot/Coverage, new update
Commit). The pending wire contains exact prior/next public identities
and the three new root bundles; no raw keys or live receipt is persisted.
Pre-publication recovery independently verifies the actual old context
plus staged root overlay and requires every pending object to be used
by the full successor proof. That overlay does not mint a durable pin
receipt. Only fresh actual OCI readback after explicit publication
creates the new live bounded receipt, and only after exact atomic
pin completion/cleanup is it returned to the caller.

A real loopback test initializes a three-Cut verified predecessor,
authors a fourth direct update/Cut using only the minimal current
bindings, stages the exact outbox, then simulates server acceptance of
the final Anchor followed by failed response. The prior pin and exact
pending bytes remain. A fresh service rejects missing/incorrect live
proof or stale generation without writing. It can reconstruct the
predecessor opaque receipt via a full actual retained audit, then
resume the same pending plan without re-signing, advance seq3/gen4 to
seq4/gen5 and return the actual new receipt. Repeated completed Begin
does not write. That returned receipt is independently usable to
verify current material and authorize the next warm incremental
update without older Commit/Snapshot roots.

The update Commit's publication itself remains explicit and outside
this Cut outbox. This is not a durable trusted receipt format:
a real process restart still needs the verified retained-chain
reconstruction unless a future specified authenticated local-state
model supplies the equivalent. Nor does this establish distributed
newest-head discovery, remote atomic visibility, provider retention,
arbitrary multi-artifact or membership/term transitions, production
GUI/CLI integration or a live GHCR operation.

### Actual explicit new-reader admission and rekey author

The candidate now makes and checks a real CDDL-shaped signed new-device
join request: exact verified invite Root/Grant/Authority public card,
actual participant signing possession, self-declared display name
encrypted to the authority recipient, random comparison nonce and
null pause. The authority must explicitly name the exact request
locator/ref, expected device and compared nonce, and final approved
name. Different scope/device/nonce, wrong signer, same signing key as
the authority or reused authority encryption recipient are refused.
The decrypted self-declared name is display only, not trusted identity
or automatic approval. Suspended-device resume, adding a device to an
existing person, multi-scope UI and live join discovery are not yet
implemented. The local fixture has a distinct data-repository join
root; no real provider tag/Inbox publication is activated.

The narrow actual authority author starts from the independently
verified single-owner genesis/Grant/roster and one actual direct
creation. It grants the new person read only, draws a new random
person/approval and leaf seed, rotates the root secret/scope key to
generation 2 and changed roster page key, with separate actual HPKE
seals to old and new leaf public keys. It keeps the continuing
person/card/leaf key and ciphertext, uses canonical sorted roster and
seat pages, and re-encrypts the full exact replay Snapshot and Coverage
under the new scope key while retaining the actual material DEK/chunks
byte-for-byte. The encrypted history index is under the new key; its
one accepted-edit page is under the old audience key. Both continuing
and new-reader paths and the new reader's selected full material are
independently verified; the old audience page cannot be decrypted with
the new reader's key. A valid reader signing key remains insufficient
for write permission. Existing read/create/change authoring for new
key generations, writer-only promotion, removals, multi-page writer,
threshold/handover and generalized membership persistence are separate.

The changed roster page's first fence may legitimately move when a
random new person sorts before the old first. The verifier requires
unchanged page fences remain exact, verifies both actual changed
page bounds, and if a non-first page fence moves also verifies the
actual preceding unchanged page against the new index. Actual tests
cover random IDs in both sort positions, negative boundary checks
and an authority-signed inconsistent new fence. Unchanged leaf and
empty depth-one path are copied into the new local fixture root for
exact independent lookup; optimized immutable owner routing/retention
and provider deletion semantics are not implied. It is intentionally
not a 60-admission/1,000-device writer benchmark.

An actual local HTTP test publishes genesis, one direct creation and
the signed join request, then Snapshot, Coverage and signed Anchor.
It checks 4,194,321B unchanged file material, scope/root separation,
new reader-only permissions and old-audience history. Prior measured
read/write fixture and this actual narrow writer are distinct. No
existing application, durable membership pin or live GHCR activation.

### Actual writer-only approval after reader admission

A second actual authority author takes the exact previously verified
admission and explicit currently observed participant device/approval.
It independently reopens the actual continuing Authority path and
verifies the prior signed reader addition, old/new roster boundaries,
new key separation, retained material and old-audience history.
It does **not** obtain the other person's private age or signing key to
prepare the change. The authorized current person must be precisely
the previously joined read-only device, with the expected approval
value. The new person/leaf/card and other member are unchanged. Wrong
device, stale approval and non-authority signer are refused.

The new empty Cut keeps generation 2, root secret, tree, seats and
paths exactly; only the changed encrypted roster page gets a fresh
page key and approval ID, and read gains write. The data key and
semantic Snapshot digest are unchanged; empty Coverage is independently
verified; current material ciphertext, prior history index and old
history page are copied byte-for-byte into the new Snapshot root.
There is no new history group for an empty cut. The existing candidate
transition uses the prior Anchor as the explicit horizon with both
exact skip refs; no physical deletion or generalized retention claim.
Unchanged control objects are exact copied rooted fixture bytes, not
a provider retention optimization.

Independent actual local OCI verification opens the prior and new
participant paths and confirms prior read-only, current writer, same
scope/root key and fresh exact approval. A test-only actual newly
authorized participant signs and encrypts a direct update using the
new scope; the continuing Authority independently checks that real
Commit signature/role/Changes and whole-Commit replay. The previous
reader-only signature denial remains checked separately. Local
bootstrap + creation + signed join + reader admission + writer
promotion measured cumulative HEAD59, POST38, blobPUT38,
manifestPUT13 and GET manifest13/blob84 for 4,194,321B material
preservation (subsequent actual participant update verification
measured separately). No user/app activation, participant key
disclosure or live GHCR operation.

### Authored immediate removal (candidate)

An authority independently opens the actual signed prior admission and
writer promotion, validates the exact current approval, role and roster
boundary, and removes that person without their private identity. This
immediate cut rotates the scope/root secret from generation 2 to 3,
issues a fresh encrypted roster page and owner-only seat/tree, keeps the
remaining leaf identity, and binds the exact signed predecessor/horizon.
The data and history index are encrypted under the new key. The old
material DEK and all chunk ciphertext are preserved; rekey is explicitly
pending. Old-audience history remains unchanged and is not re-encrypted.

Independent memory and local HTTP verification uses the **removed**
private identity solely to test that the old writer could still read
4,194,321 previously known material bytes, cannot open new leaf/scope,
and is excluded from the new authenticated roster/seat. The continuing
authority can read the exact same retained bytes. The old scope key is
denied for new Snapshot, Coverage and history index; old history page
remains exact and is not opened by the new key. Stale approval, wrong
device and non-authority signer are refused. The cumulative local
bootstrap/admission/promotion/removal HTTP path measured HEAD76,
POST45, blobPUT45, manifestPUT16, GET manifest16/blob110.
This is a bounded two-person authoring fixture, not full membership
scale or provider retention evidence. It does not claim erasure;
subsequent lazy re-encryption is a distinct Cut, not a prerequisite
for immediately revoking access to new scope data.

### Authored bounded following rekey (candidate)

The immediate removal above is not the rewrite. The Authority reopens
and independently verifies that exact prior signed removal and uses
its actual current writer identity to prepare one new direct inline
creation. A distinct same-generation following Cut accepts that Commit
and rewrites the earlier known live blob with a fresh random 32-byte
DEK and fresh encrypted chunks. Both old plaintext chunk lengths and
whole-content SHA384 are verified while streaming bounded 4MiB chunks;
the new version representation keeps the old semantic version, author,
metadata and plaintext identity. A local work budget refuses, rather
than silently skipping, any oversized selected rewrite.

The independent checker verifies actual old-reader access to known
old bytes, reopens freshly rooted current Authority access, verifies
new Changes under the removal scope key and refuses old key open.
It verifies exact signed coverage and canonical Snapshot replay except
for the selected version's intentionally replaced material
representation, and opens both new chunks under the new DEK. The
previous known DEK cannot open either exact new ciphertext. Prior
old-audience history is retained unchanged, and a new current-audience
history page is independently verified. The earlier horizon remains
unchanged; no deletion or retirement. The new inline edit stays
covered as an actual signed new version, not a synthetic assertion.

The local 20-root bootstrap/admission/promotion/removal/new
creation/rekey scenario measured HEAD97, POST54, blobPUT54,
manifestPUT20, GET manifest20/blob129 for two chunks totaling
4,194,321B of re-encrypted selected material. This is one old live
version and one new edit, not generalized scheduling, crash recovery
of rekey progress, multi-removal, all-files security, provider retention,
or GHCR behavior. Previously acquired data is not erased.

### Generic authority membership receipt and exact local issuance (candidate)

A single authority-only proof entry point now consumes a live prior
receipt and a typed explicit reader-admission, writer-promotion or
reader-removal intent. It independently checks the exact signed prior
and successor Anchor, predecessor/skip/horizon, exact full roster
page and seat/leaf inventory, continuing Authority identity and
key-generation changes, signed Join/approval, canonical replay
projection, retained material and history audience/ownership. A
one-level direct tree of up to four active one-device persons and one
roster/seat page is explicitly the first supported shape; deeper
trees, aliased identities, merge-base Previous material and unsupported
layouts fail closed.
This is independent of sequence-specific admission/promotion/removal
authoring fixtures. The in-memory receipt binds exact ancestry,
generation, verified leaf object inventory and opaque history page
IDs/sizes/audiences. It contains no member/Authority private keys,
names, plaintext Snapshot or raw data and cannot be reconstructed
from persisted pin bytes alone.

The authority receipt never receives another participant's private
identity. It verifies exact authorized public card/seat/leaf/wrap
labels and rooted bytes, not that each recipient can open a seal or
that no intentionally malicious Authority could target mislabeled
ciphertext. Actual participant-side possession/readability and
removed-reader key denial are independent earlier tests, not claims
inferred from this authority receipt. The one-level current roster
is completely reopened within the bounded operation; this is
not a 1,000-device admission performance result. On actual local
bootstrap/admission/promotion/removal, the authority-only receipt
readback measured manifest/blob GETs 10/58, 8/52 and 8/52 respectively;
random roster sort may change a selected page read count.

A distinct v2 membership pending kind allows the multiple new
Anchor-control objects required for a signed membership change.
Ordinary v1 outbox shape (one Anchor record, one Coverage object)
remains enforced. Decoding is only untrusted bounded structure;
every exact pending object must be consumed by the independent
proof's tracked-root reads before publication. Membership and
ordinary pending/receipt types cannot substitute for one another.
Existing durable local service order (Snapshot, Coverage, signed
Anchor, fresh independent readback, CAS pin and exact cleanup)
is reused. Actual interrupted membership admission at four
publication/readback boundaries was resumed from exact staged bytes,
with stale explicit approval and zero-value raw receipt rejected
without new writes and completed exact retry issuing no writes.
A separate seq2 promotion interruption/resume reconstructs its
actual prior receipt from the retained chain but uses only six
required exact roots for the warm operation (no old Commit, Join or
initial Snapshot/Coverage). The original explicitly approved intent
is supplied again from memory on restart; persisted pending bytes
do not grant such intent by themselves. Crash-safe persistence of
approved intent without raw personal name/secret, general membership
authoring, rekey scheduling, deeper-tree receipt efficiency and
production transport/UI activation remain separate.

### Generic actual membership author and independent recipient (candidate)

The same live verified authority receipt can now directly author
an explicit reader admission, writer promotion or reader removal at
any supported sequence in its bounded direct one-level layout. No
fixed genesis→join→promotion sequence is needed. It reopens the
actual signed current context, verifies the explicit current
approval or signed join request, chooses an unused leaf slot,
creates fresh random person/approval/leaf/key material on admission,
rotates generation and root secret on reader changes, and retains
unchanged exact public leaf/card bytes. Writer-only changes retain
generation/tree/seats. The signed Cut binds exact predecessor and
skips, canonical replay, retained current material and chronological
history/audience, with aggregate bounded material work. Merge-base
Previous material and deeper trees stay explicitly unsupported.

The generalized author emits only exact local candidate bytes;
the distinct membership outbox independently verifies every
pending rooted object before publication. An actual five-operation
local sequence admitted A (gen2), admitted B (gen3), promoted B
(gen3), admitted C (gen4, four leaves including Authority), and
removed A (gen5). Each went through the same exact local
issuance/readback/pin service. A separate selected-recipient proof
verified the actual member private identity and full 4,194,321B
material, current writer role, old retained access and signed
current seat refusal after removal. Its initial context is public:
the Authority private key/identity is not passed to recipient
proof, nor any participant private key to authority authoring.

Measured full local service request counts (HEAD/POST/manifest PUT/
manifest GET/blob GET) for those five admitted operations:
19/12/3/17/89, 21/11/3/15/88, 21/5/3/13/96,
23/11/3/15/105 and 21/9/3/13/114. These include exact pending
inventory verification, prior/current state/membership/ownership
checks, actual publication and fresh readback. There are additional
separate recipient read observations. This is not the older
32-request lifecycle test or a 1,000-device/real GHCR benchmark.

The actual receipt reports current blob rekey pending after
removal (old material remains as specified). It refuses subsequent
membership mutation from a pending-removal receipt until the
generalized selective rekey progress path is available; it does
not silently clear the pending state or forbid independent current
recipient reads. Previously acquired data remains accessible.

### Generic selective rekey progress and restart (candidate)

The removal receipt now derives exact pending live blob version IDs
and ciphertext chunk identities from its authenticated Snapshot.
Private live proof also holds one-way SHA384 commitments to the
high-entropy old DEKs of those live values and used ciphertext IDs.
It contains no raw DEKs, plaintext/content hashes or persisted key
commitments. Each independently verified rekey Cut replaces only
explicit selected pending version representations, with their
original semantic version/author/metadata/plaintext digest, fresh
DEKs and chunks distinct from the whole remembered old/current used
set. Each actual new blob is opened and full SHA384 verified, and
its prior corresponding DEK cannot open the exact new ciphertext.
Reusing a different old live value's DEK or ciphertext is refused.
The evidence covers the live known set at that removal, not an
unbounded history of all prior issued keys or erased old data.

The same generic local authority author may create a distinct new
inline value under the post-removal generation; an accepted rekey
Cut can cover that actual new direct creation without claiming old
versions edited. Scope generation/control/membership remain exact;
the previous horizon is retained. Pending IDs disappear only after
verified selected re-encryption, exact coverage/history/canonical
Snapshot and current material audit. Other live values remain
readable. A pending receipt blocks another membership mutation in
this first bounded candidate; following removals sharing remaining
work, concurrent edits of pending versions/merge bases, deeper
tree and real product scheduler integration remain open.

The actual local service test created two independent old blob
versions, removed one reader (gen4), and re-encrypted one version
per following signed Cut (both gen4). Progress was 2→1→0, with a
new inline post-removal Commit accepted in the first Cut. The first
publication was intentionally interrupted after an actual accepted
Anchor; restart reconstructed the prior live proof from retained
exact signed history and resumed the exact staged operation. A
fresh restart independently reconstructed remaining1, then done0
after the second Cut; reselecting an already rekeyed version failed.
Subsequent valid writer promotion succeeded only after progress
completed. Independent actual remaining member readback confirmed
both selected versions and the new inline value, and removed
reader's old retained access and current seat refusal.

The interrupted seq4 local service path (including repeated
verification, publication/reconstruction and recovery) measured
HEAD44 POST7 manifestPUT6 GET manifest54/blob325. The normal seq5
following rekey measured HEAD22 POST4 manifestPUT3 GET
manifest13/blob83. This is deliberately realistic local candidate
recovery evidence for two selected versions, not a provider
durability, 1,000-device, old 32-request lifecycle or production
performance claim. The local proof reconstructs intent/receipt
from retained chain; no newest-head or trusted persisted pin
claim.

### Bounded authenticated direct reader-tree path editor (candidate)

The tree-layer editor now reads only the exact affected branch and
the public keys of its siblings from the signed current root.
It creates fresh private node seeds and standard HPKE parent seals
along the changed path and a fresh root secret; unchanged subtrees
are emitted as exact retained child IDs, not rewritten ciphertext.
Removal prunes an empty branch structurally (no blob deletion).
When a new reader exceeds current capacity, the former sink root
is promoted by re-sealing its existing at-most-four child public
keys under a new internal node seed, not by reinterpreting the
old root secret as a reusable internal key. Additional nodes
are created only along the sparse new path. Bounds, exact target
leaf identity, canonical new leaf shape and occupied slot refusal
are retained.

Actual synthetic signed tree-layer readback preserved the original
indexed 1,000-device replay test and added direct tree mutations:
dense 1,000→1,001 (slot1000) consumed 13 prior tree-object reads,
introduced 6 objects and retained 10 exact direct child IDs; four
actual checked recipients each opened five levels. Dense removal
1,000→999 (old slot420) consumed 20 prior tree-object reads,
introduced 5 objects and retained 15 direct child IDs; three actual
remaining recipients each opened five levels, while the removed
identity's authenticated former leaf/internal/root path keys did
not open any newly introduced parent seal and the new synthetic
signed seat denied it. Growth 4→5 consumed4 prior objects,
introduced4, and all5 recipients actually opened depth2; 16→17
consumed4 prior objects, introduced5, and all17 opened depth3.
Sparse growth from four leaves to slot999 and pruning an empty
deep branch also passed; the local depth budget and occupied target
reject.

These counts are the actual direct tree editor alone, excluding
initial authority-path opening, synthetic seat construction,
roster/path-index changes, complete membership authorization,
local flat readback assembly, provider upload/readback,
retention/GC or admission. The test's new signed Anchor is a
tree-layer readback, not proof of whole membership acceptance.
The test explicitly supplies current seats and old exact immutable
objects for independent actual recipient path opens; it does not
infer provider retention or claim optimized root ownership.
No user key or live GHCR operation is involved.

### Bounded actual encrypted roster / signed seat page editor (candidate)

A page-layer mutation now finds the affected Person ID or full
Device ID through the signed index and reads that actual prior
page. The first writer policy targets 64 entries; a single insertion
into a full target page splits at 32/33 for roster, and nearest valid
prefix boundary for seats (full-ID prefix collisions may remain
inside a page, not across one). Valid larger legacy pages remain
valid reader input; this first writer refuses mutation of >64-entry
pages rather than declaring the whole format invalid. An empty
changed page can be removed if other pages remain; writer-only
changes preserve seats.

For roster mutations, new changed/split pages receive fresh random
page encryption keys. Independent verification authenticates every
old and new index page-key wrap; unchanged page ciphertext IDs,
fences and exact page keys are retained; new changed page keys
must differ from all old authenticated page keys and from other
new changed pages. Changed plaintext page(s) must exactly match the
expected one-person operation. Reader changes rotate data key and
rewrap unchanged page keys without downloading/re-encrypting
unchanged pages; writer-only changes retain generation. The editor
requires a previously independently verified complete membership
inventory for absence of newly added device/leaf; selected page
absence alone is insufficient. Seat pages preserve exact full-ID
order/upper prefix fences and retained IDs. A split with no
representable distinct prefix boundary is refused locally.

The same actual dense synthetic 1,000-person signed fixture used
for the indexed reader and tree editor now also verifies:
- add into full pages (including a synthetic full-ID shared-prefix
  seat boundary), author3 / independent verifier9 selected object
  reads, introduced6 objects (two roster pages+index, two seat
  pages+index), retains15 roster and15 seat pages, 33 authenticated
  old/new roster key envelopes;
- remove author3 / verify7 selected reads, introduced4, retains15
  roster and15 seat pages,32 authenticated key envelopes;
- writer-only changes author1 / verify3, introduced2, retained15
  roster pages,32 authenticated key envelopes, unchanged seats.
An actual synthetic signed changed roster page encrypted with a
different old live page's key is rejected, and a pure same-prefix
group that cannot split is refused. The layer test uses actual
encrypted page/key wraps and signed old/new page indexes; new key
distribution/tree binding and actual signed Join/full authorization
are separate. Initial authenticated inventory reads, tree work,
transport/ownership, actual publication/retention and total
membership admission are excluded. No live GHCR or product
activation.

### Integrated selected-path reader admission (large local fixture)

The isolated author and independent authority verifier now compose the actual
signed and authority-encrypted Join approval, bounded tree-path editor, edited
roster and seat pages, canonical signed Anchor, Snapshot, Coverage and History.
The authority does not receive the new reader's private identity. Separate
fresh readbacks with the admitted identity and a continuing nonauthority
identity check their own HPKE paths and exact same Snapshot projection.
Wrong explicit slot, wrong join nonce, wrong recipient identity and missing
retained-owner route are refused. The actual authority readback checks every
introduced control object; unchanged signed sibling IDs and unchanged roster
page ciphertext IDs/keys are compared, not all unrelated old subtrees read.

On the synthetic dense 1,000→1,001 person/device fixture, with old roots
preseeded in a local HTTP registry (not counted as new publications):
one focused positive run author bootstrap 33 logical object reads, author
28 (13 tree), 15 newly owned control objects; publication 21 HEAD, 21 POST,
21 blob PUT, 3 manifest PUT. Independent readback bootstrap 33 object reads /
5 manifest GET, authority 54 / 6, admitted reader 12 / 2 and continuing reader
12 / 3. Total readback 16 manifest GET and 111 blob GET; independently verified
one live version and one retained history entry. The random DeviceID can
select a partially full vs full seat page, so exact changed-page count need
not be identical across runs. This is a distinct workload from the current
main's 32-request everyday lifecycle cap, and not a benchmark or proof of
GHCR, S3, 1,000 people with multiple devices each, or production integration.

The new direct-path Anchor owns introduced control objects only. Retained
root owner hints here are explicitly supplied from the previous verified
fixture and the actual selected bytes are checked independently; there is no
persistent authenticated root-owner index, global search, provider retention
guarantee, or assertion of unvisited subtree availability. Membership
carry is confined to the in-memory verified monotonic reader-add context.
Full publication durability, subsequent admission sequence and arbitrary
production tree/page mutation remain separate work.

### Repeated actual scale admission, bounded in-operation authority carry

A separate focused fixture now *authors* 60 successive signed reader
admissions starting from five distinct synthetic people/devices. At each
step the old authority state was independently checked; the new real
authority-encrypted Join and approval are verified, a changed control root,
Snapshot and Coverage are authored and published over localhost OCI HTTP,
then the independent authority verifier and actual new recipient read back
their respective proof. The next iteration only starts with the freshly
verified authority context. Root capacity crosses 16 and 64 leaves, and
roster/seat page splitting is exercised. One initial signed Commit is cut,
retaining one live version and one history entry through all 60 admissions.
This tests the proposed data projection under changing generation keys; it
does not exercise growing edit history or removal in the same loop.

Observed focused local positive run (5→65 members, 5.665s wall including
fixture creation, no network extrapolation): author 7–16 logical object
reads per admission, authority verification 29–36, separate recipient
9–11. Initial proof 19 objects / 5 manifest GET. First step author15/3
manifests, authority32/6, recipient9/2; last step author9/6,
authority36/8, recipient11/2. Actual publication 1,071 HEAD, 776 POST,
776 blob PUT, 180 manifest PUT; actual reads 1,025 manifest GET and
3,278 blob GET, with exact operation accounting and no other requests.
First/last publication 22,448/42,129 uploaded bytes and 6,419/7,303
manifest bytes in this run. DeviceID placement can alter split timing.

The fixture deliberately supplies an unoptimized cumulative explicit owner
map: 18,774 entries in this run, NOT a scalable production locator.
Selected proof fetches remain modest, but number of old owner manifests
grows. This is not the current protocol's 32-request everyday lifecycle
test; the combined three independently checked paths and publication exceed
that budget. A bounded authenticated locator and provider ownership/lifetime
contract still need resolution; no durable full-restart or GHCR write
claims. Old roots and Join objects were preseeded, not counted as new
publication writes in these figures.

### Same-tape prior immutable manifest evidence (test-only comparison)

The previous actual 60-admission tape is independently replayed again in
two modes. Fresh authority verification reads each required manifest
from localhost. Warm selected verification reuses only descriptor maps
actually decoded from the exact immutable manifest of an independently
verified previous Anchor in this same uninterrupted authority replay.
Both the logical locator and exact SHA256 manifest binding must match,
the owner must be in the actual verified ancestry, and each selected
blob is still freshly fetched and checked for exact SHA256, SHA384 and
length. Root/Grant/Snapshot/Coverage bookkeeping is not smuggled into
this permanent Anchor metadata cache. The local evidence budget is
8,192 descriptor entries, not a protocol bound; no keys, plaintext,
durable receipt, or caller-supplied cache is trusted.

Two actual same-tape comparisons: manifest GET 478→246 and 455→246
(46–49% fewer); blob GET exactly 2,009 in each mode. Manifest GET per
admission range 6–9→4–5, with identical final Anchor, live version
and retained history. Warm cache retains 61 roots / 679 descriptor
entries at the end. Random fixture DeviceID placement changes prior
owner reuse slightly across independently generated tapes, never
within the fresh/warm comparison of one exact tape.

Missing and corrupted selected blobs still fail, as do a changed
manifest binding or unverified owner. A deliberately separate local
test deletes the previous manifest while retaining its exact blob:
the warm selected blob check succeeds, while cold ownership lookup
fails. Thus cached metadata is explicitly NOT evidence that the
old manifest still exists, nor suitable for a root-health audit,
retirement/deletion approval, durable restart acceptance, or an
assertion of provider retention. This experiment modifies only
test code; the existing candidate reader and app remain unchanged.

### Actual single-owner genesis + material + repeated admitted receivers

A separate local test uses the actual existing nextrepo genesis preparer
(fresh generated single-owner signing/encryption keys), actual authored
binary Commit (4 MiB + 17 bytes, two chunks), actual localhost publication
of the setup roots and Join requests, then six actual author/check
admission steps through tree capacity growth. Each next Snapshot owns
both original exact ciphertext chunk objects. The strict local registry's
per-digest upload counter proves each of these two chunks was uploaded
exactly once in the complete setup + six admissions. No material was
re-encrypted for reader addition. Six new recipient identities independently
read the full material through their own authenticated current Snapshot;
the earliest admitted reader also reads the same exact material at the
sixth transition. The full plaintext digest, version and byte count of
each selected read match the original authored material.

One observed local run, first/last newly uploaded bytes 17,994/23,764 (all
new small control/data objects, not original material chunks). Six
admission publications only: HEAD112, POST71, blob PUT71, manifest PUT18.
Six separate full-recipient readbacks cover 25,165,926 plaintext bytes /
25,167,108 exact material-object wire bytes for both original chunks,
66 logical object reads and 12 manifest GET; earliest admitted receiver
at the final generation additionally reads 10 objects and 4 manifests.
This is actual independent member possession/readability, not merely
authority assertions or Snapshot metadata. Initial publication and Join
uploads are intentionally separately counted; no GHCR/S3/provider
retention or deletion guarantee. Actual removal and subsequent lazy
rekey are a different protocol step, never inferred from reader addition.

### Actual changed-path scale removal and selected follow-up rekey

The actual single-owner genesis/blob/six-admission lifecycle now proceeds
through a real authority approval of the earliest admitted reader's
removal and a separate real selected material rekey. The removal author
opens only the verified target role/path, edits changed roster/seat pages,
rotates the exact affected key-tree path, and signs a new Anchor carrying
the unchanged live material. Independent verification compares changed
ancestor IDs/public keys/generation and exact retained sibling links;
only a verified singleton old branch may be pruned. The dense 1,000-device
and sparse-pruning tree-layer fixtures also run this independent check.
A stale removal approval is refused before any local publication.

Observed actual 7→6 current members, generation 7→8, sequence 7:
only seven new owned control objects (two changed tree objects); author
18 object reads / 7 manifest GET, authority verifier 31 / 7.
The removed member's actual earlier scope key and selected full previous
material still work (nothing already held is erased); its actual old
leaf/internal/root secrets cannot open any newly introduced parent seal,
and the signed current seat denies that identity. A continuing reader
opens the current exact full material. The current authority reports one
pending live blob DEK/chunk set, not completed re-encryption.

The next same-generation Anchor (sequence 8, generation 8) performs
bounded material rekey. The signed unchanged tree/roster/seat/path
references are resolved through exact previous permanent root ownership;
only the newly signed Anchor is newly owned in this control root. The
actual selected full material has distinct new DEK and chunk IDs, the
old DEK cannot open exact newly fetched/authenticated chunks, and all old
chunk IDs are absent in the new Snapshot root. Pending becomes zero only
after independent canonical readback, the removed private identity is
still denied, and a different continuing actual recipient verifies
identical full plaintext digest. Author 4 object reads / 1 manifest GET,
authority verifier 16 / 5; repeated already-completed rekey authoring
is refused. These are isolated synthetic local exact operation counts,
not current production code, a proof of erasing old material, an
external-provider lifecycle claim, or a durable restart receipt.

The monotonic add-only membership inventory is deliberately *not* reused
after removal. A subsequent membership mutation still requires a separately
verified current inventory baseline; this slice does not claim arbitrary
mixed removals/admissions, suspension/resume, multi-device person edits,
or release activation. Local fixture publication bound accounts for the
additional two planned three-root transitions, not a weakened protocol
or old current-main scale gate.

### Fresh membership after a verified current roster refresh

After the actual removal and selected rekey above, the previous
monotonic add-only membership inventory is not reused. The current
independently checked authority context holds the exact current signed
Anchor, actual current key and authenticated roster index. The explicit
refresh opens each exact referenced current roster page and uses the
existing deterministic complete inventory validation (ordering, duplicate
device/leaf, fences and byte/item bounds). It does not compare the
changed current roster to the obsolete emergency Grant digest. The
authority must still exist in the verified inventory, and one previously
removed device must be absent. This is a rare, bounded complete roster
baseline operation, separate from ordinary selected lookup; the initial
Grant bootstrap still checks the exact emergency membership commitment.

After actual previous removal, a subsequent request using the old
removed identity's original signed Join is explicitly unsupported by
this candidate even with a new proposed slot/person; no publication
occurs. This conservative candidate restriction is not a normative
decision that re-admission is globally invalid. The retired identity set
is only carried inside the actually verified in-operation scale context,
not stored as a durable trusted receipt. A fresh distinct signed Join,
actual admission and independent readback then succeeds after refresh:
one current roster page in this small test, generation 9, author 12 object
reads / 6 manifest GET, authority 32 / 7, new recipient independently
reads identical full 4 MiB+17 material under the new generation after
the preceding selected DEK rekey. The previously removed identity still
fails actual current scope opening. This establishes one actual mixed
add/remove/rekey/fresh-add lifecycle, not arbitrary suspension/resume,
multi-device person changes, re-admission policy, production persistence,
or a 1,000-member complete-refresh measurement.

### Opaque in-process authority receipt, independent current reopening

A private isolated scale authority receipt now retains only the exact
verified public same-term Root/Grant/Anchor identities and bounded
consecutive chain proofs, exact current root locators, immutable
verified device/leaf inventory plus incremental IDs and retired
identity set, history page IDs/byte sizes/generations, and private
in-memory one-way random-DEK commitments/rekey progress. Its type has
no raw scope or material keys, plaintext Snapshot values, names,
member identities, or transport credentials. It is not serializable
as trusted state and still requires the actual authority identity.
The exact receipt Bindings/Anchor IDs cannot be changed to authorize a
different scope or position. An altered anchor, logical root, snapshot
owner, missing prior proof, and an actual nonauthority private identity
are refused.

The actual prior signing and recipient key fixture runs its old proof
inside one secretmem operation, closes its old scope, then independently
reopens the exact current Anchor and actual selected authority path,
decrypts/checks the current signed Snapshot, checks exact history index
and any pending rekey metadata, and carries only the opaque verified
inventory bound to that exact current Anchor. No prior plaintext or
key is reused and no entire roster scan is required. The preceding
actual 60-admission cold replay constructs the opaque receipt first;
a separate fresh local OCI read operation checks the same exact final
Anchor and data without repeating that earlier chain replay: 16 logical
object / 6 manifest GET, 0 complete roster pages, same one live version
and one retained history entry. The actual six-admission binary
workspace then independently reopens 14 objects / 6 manifests before
authoring its verified removal/rekey/fresh-add lifecycle; its actual
recipient proofs still pass.

This is an in-process proof over an already verified bounded chain
(64 local candidate transitions), not a cold durable restart cost
claim, evidence of current newest-head discovery, provider root-health
audit, general cross-term receipt, or a trust claim about an arbitrary
serialized local file. A restart must reconstruct independently
verified prior evidence; durable state/outbox can only store explicit
public locators/pending ciphertext and require that reconstruction.
The prior owner-hint fixture limitation remains. Current app and pin
formats are not activated or changed by this candidate.

### Actual scale admission local durable outbox (isolated service)

The existing candidate nextrepo authoring, nextpinlocal atomic store
and nextissuancelocal Begin/Resume are now reused for an actual
single-owner genesis and the next scale-reader admission, then its
subsequent second admission. The scale-specific pending format is
explicitly local v3; v1/v2 existing proof formats/ordinary rules remain
unchanged. An opaque live scale authority receipt retains the exact
previously independently observed control-root locators including
canonical descriptor-set hash for each signed prior Anchor, not only
its owner statement. Current/pending retained routes must match those
specific prior locations and exact actual physical prior manifests.
A supplied same-owner alternate descriptor locator is not trusted.

Preparation independently reopens the actual prior scope, verifies
the original explicit approved Join and canonical changed tree/pages,
material, history and Coverage against a pending-only root overlay.
Every introduced pending object must be consumed; a missing pending
Snapshot/Coverage object cannot be fetched from elsewhere. A missing
retained control object can only use its explicit independently
verified prior physical owner (no recursive/global fallback).
Pending bytes contain only signed/encrypted objects and public exact
positions, not plaintext approved name or actual artifact text.
Verification of pending bytes does not create a publication/pin proof.

The existing atomic store stages the verified plan before transport
mutation. Local service publishes Snapshot/material then Coverage
then signed Anchor; the independent actual OCI verifier checks each
introduced physical root's exact descriptor inventory, its needed
objects actually read from their own root (not routed to a prior
owner), and exact canonical projection/authentication. Only the
resulting actual scale-specific successor receipt advances CAS and
cleans pending. The local state persists public pin/exact pending
ciphertext, never the opaque authority proof. Resource limits for
explicit routes and one direct Commit are checked before copying.

Three actual synthetic localhost tests pass: staged/recovered exact
19,089 signed ciphertext bytes after only first Snapshot is published;
a different exact plan, unused object, absent/wrong prior owner, and
different original approval refuse. Service interruption by a missing
uploaded blob leaves pending intact; close/reopen store, reconstruct
actual genesis authority, Resume and independently verify seq1/local
generation2; duplicate Begin performs no further remote writes.
A second actual admission similarly interrupts, reconstructs its
prior proof from initial signed genesis + actual first published
Anchor and original explicit first approval (not a serialized proof),
resumes exact pending and commits seq2/local generation3; duplicate
Begin performs no further remote writes. No signer is used during
recovery. These are actual local restart/partial-publication tests,
not a power-loss durability guarantee, provider behavior, automatic
cold approval reconstruction, cross-term service, scale removal/rekey
outbox implementation, or current CLI/GUI activation.

### Multi-device person leaf path replacement (isolated tree layer)

A person may have several distinct device identities at the same
stable leaf slot. A device addition/removal within that person is not
a person insertion/deletion, and must refresh the person seed and
ancestor path. The isolated editor now supports replacing an exact old
leaf ID at its same signed person/slot (not growing tree capacity),
authors one fresh seed wrapped separately to each supplied exact
device card, creates fresh ancestors and retains unrelated exact
sibling links. It refuses wrong child slots, duplicate devices and
wrong expected wrap sets. The independent verifier compares exact
old/new path and old/new device-wrap sets, same person and leaf slot,
fresh public keys and retained siblings. It does not infer actual
recipient possession from signature assertions.

Actual local signed tree/seat-layer fixture with five synthetic
people, depth two: add a second device to the same person at slot4,
then a third, then remove the original leaving two distinct devices
for that person. Each step author reads three selected old objects
and introduces three new objects (leaf, parent, root): 6/7/6 actual
current recipient identities independently open their paths (12/14/12
actual HPKE opens). Added second/third identities cannot use prior
seat/wrap or decrypt previous person seeds; removed original
identity cannot decrypt either new leaf wrap and its actual old
leaf/internal/root keys fail every newly introduced parent seal.
Unrelated current recipients still open the new root. The existing
dense/pruning tree checks continue to exercise person insert/delete.

The new card and exact synthetic seats in this isolated fixture are
not an actual Join authorization, updated signed complete roster,
authority policy, whole membership acceptance, or 1,000 people ×
three actual devices measurement. Existing scale service still
supports actual single-device-person admission and its defined
removal/rekey proof separately. Full same-person device authorization,
approval continuity and roster/seat/pin/service transitions need
their own reviewed composition, not a silent substitution of the
person-admission API.

### Actual same-person device admission (isolated direct-path candidate)

The fixture now independently composes the signed Join request with
explicit existing active device/approval, person ID and stable seat
slot. Existing name, scope rights, other device approval IDs and leaf
position remain exact; only a new active device with a fresh approval
is appended. Every old device's actual seat/card and prior leaf wrap
set are checked. The complete current inventory must establish that
the new device was not already admitted, and the new roster/seat
indexes independently verify the exact one-page edits. The changed
leaf/path and scope key are refreshed, retaining sibling objects.
The signed next Anchor, canonical Snapshot/Coverage and history
are independently verified; both existing and new selected recipient
identities separately reopen the updated scope and Snapshot. The
old/new scope keys cannot open the other's authenticated data.

Five synthetic people, depth two, one newly joined second device:
local HTTP preseeded old roots, actual publication and readback. The
author reads 23 selected objects (tree three), introduces ten control
objects, publishes 16 objects and three manifests. Independent
authority readback reads 47 objects/six manifests after initial 19
objects/five manifests, and new/existing selected recipient readbacks
read nine/two and eight/three respectively. Exact one live value and
history event survive. Negative cases include wrong selected person,
existing approval, slot, nonce, recipient identity and retained-root
routing. These are selected fixture results, not a production workload.

This first lane deliberately rejects the authority's own person,
suspension and stale identity re-admission; it does not expose a
public candidate service/outbox/pin API for same-person admissions
yet, change per-person rights, assert all remote recipient private
key possession, or claim a 1,000-person × three-device result. The
existing public scale admission input still means a new distinct
person and does not silently accept this operation. Future explicitly
authorized same-person transitions must carry the full selected
existing-device approval in their durable pending plan.

### Actual 1,000 people × three distinct devices (isolated scale fixture)

The previous 1,000-device fixture had only one device per person.
This separate fixture constructs 1,000 people, all 3,000 distinct
synthetic signing cards and hybrid age recipients, the complete
scope's authenticated roster/seat pages and 4-ary tree. The initial
control root contains 4,416 objects totaling 23,021,270 bytes (object
bytes, not the manifest JSON). Three devices of one selected person
independently decrypt and replay the same two actual signed Commits
to the same live view. One indexed reader uses five real HPKE opens,
16 initial emergency commitment pages, only two role pages, and
two path-index pages. Actual read-only local OCI replay of one
selected identity uses six manifest GET and 48 blob GET.

The earlier explicit 4096-layer local reader budget still rejects
this root. A separate 8192-layer budget is used ONLY for this
synthetic measurement; existing limits and rejection tests are
unchanged. This identifies a genuine initial flat-root descriptor
count pressure, not evidence that a provider accepts 8192 layers.
No GHCR request or provider-write/retention claim is made.

An actual signed Join then admits a fourth device of one existing
person (selecting the third current device and its exact approval).
The independently verified signed Anchor, exact revised roster/seat
pages, selected path, Snapshot, Coverage and history preserve the
same live view. All three old device identities of that person and
the separate new identity open the actual updated Snapshot. Preseeded
old roots in local loopback OCI: initial author reads 33 objects,
author reads 52 (tree 20), introduces 14 new control objects;
publication HEAD20/POST20/blob PUT20/manifest PUT3. Independent
authority readback uses 72 objects/six manifests after initial
33 objects/five manifests; new recipient 12/two and three old
recipients together 33/nine. Total 22 manifest GET, 150 blob GET
(including independent initial proof, authority, and all four
recipient reads). Exact one live value and history event. These
counts do not satisfy or replace the old production 32-request
admission gate. The experiment uses actual private keys only in
individual local recipient tests, not in authority authoring.

### Local-only v4 same-person pending selection

The explicit same-person candidate API and local issuance service are
separate from new-person v3. The existing-person selector obtains the
active device and current approval from the independently reopened
prior authority and selected signed roster/seat path; the final
author/verifier rechecks the exact selected person, slot, device and
approval. No access to the selected member's private key is required.

v4 has a separate local CBOR envelope of the existing five-field
body (distinct kind and version 4) and a 48-byte SHA-384 digest of
the ordered canonical selection transcript:
domain "enbu.next.same-person.selection.v1", exact prior pin,
person, slot, existing device, existing approval, Join locator,
new device, compared nonce, explicit Commit locators (empty array
canonicalized). The existing five-field v1–3 wire and old decoder
contracts are retained. The approved display name is not an
authorization field of a same-person admission: the prior person's
signed name remains unchanged, and the Join's decrypted display
name is independently checked but not logged or stored. Neither raw
selection metadata, plaintext display name nor keys are added to
the local pending envelope. The exact choice of any other existing
device—even under the same person—is a different selection digest.

The digest and existing pending checksum are not a disk
authentication MAC or an authenticated durable prior receipt. The
caller must re-supply the original explicit selection, and prior
signed proofs and every signed/encrypted exact pending object are
independently reverified on each resume. The selection digest also
binds the independently readback opaque pin receipt to the exact
pending version; mismatched selection, API kind or prior cannot
stage or clean this outbox. No raw key or plaintext state is
persisted. This is candidate-only; production metadata protection
and durable approval/recovery policy still need review.

Actual local signed seq1 new-person then seq2 same-person second
device: interrupt publication by dropping a blob; prior pin stays
seq1 and exact pending wire survives close/reopen. Reconstruct the
actual seq1 signed authority proof from genesis+published seq1 and
original approval; re-supplying the original v4 selection resumes
without signer memory, reaches seq2/local generation3, clears only
the verified exact outbox, and idempotent repeated Begin performs
no remote writes. Wrong prior existing device, approval and kind
are refused before staging or publication. The v3 second-person
fixture runs unchanged in the same suite.

### Remaining initial root and application integration proposal

The measured 4,416-object initial flat control root is a separate
bootstrap/retention issue, not a reason to relax the old 4,096-object
fixture budget. Test a stable *initial* semantic split: small signed
Anchor/control root, immutable device-card prefix shards, separate
tree/page groups. Compare a signed typed directory of exact stable
root/descriptor identities (provider-independent dual-content ref
proposal) with a standard OCI index whose selected manifest descriptor
is bound explicitly. Require exact SHA-384 semantic identity and
SHA-256 descriptor+size, no global list/search, verify selected
membership and missing/wrong shard failures, distinguish initial
full emergency proof from routine selected lookup. Retained old
root ownership and fresh-client survivor readback must be checked
before retirement; no GHCR retention guarantee, deletion, or
provider-write inference. Earlier per-cut nested index overhead was
negative; do not assume this bootstrap-specific grouping wins,
measure actual initial bytes/rounds and ordinary selected paths.

Production migration must begin with isolated transport interfaces
and candidate repository entry points (canonical records, trust,
policy/keys, replay, durable pin/outbox) independent of fixture-only
routing. Implement actual OCI/S3 contracts and resolve normative
locator/AEAD/recovery policy with spec owner before switching
defaults. Add explicit local CLI fresh-init/share/add/edit/withdraw/
rekey/history commands with no incompatible old-state interpretation,
test subprocess crash/restart and real shared storage reuse. Then
bind GUI and VS Code to the same checked service, test actual
installed macOS/Windows flows (open folder, initialize, join, edit,
error recovery, restart and user-visible reflected state) in existing
runner jobs. Retain compatibility only where required; the user
allows a documented fresh beta format, not weakened protocol or
integrity checks. No current production app activation or live
GHCR write is part of this candidate.

Actual process interruption test (Linux locally; portable child
test intended for existing Windows/macOS CI, those runtime results
not yet verified): a child reconstructs signed prior authority
from a persistent parent loopback registry, independently reverifies
exact v4 pending selection and starts the service. Parent drops
the next local blob upload; child demonstrably reaches the upload
boundary and exits without closing or releasing the store. Parent
reopens the state, verifies exact persisted pending bytes and old
seq1 pin, reconstructs the actual prior from signed roots, resumes
and verifies seq2/local generation3 before clearing the outbox.
The synthetic authority fixture identity travels only through
an ephemeral child stdin pipe, not disk/arguments/environment;
no real user identity or production key is accessed. This is
process death, not power-loss or provider-crash durability evidence.

### First explicit experimental app port: actual pinned status

The next trust reader now has a closed verified-operation source
boundary: validate exact prior physical owner roots before opening
a fresh selected reader. The current implementation is still the
actual local delta OCI adapter. Status independently reopens the
actual current signed Anchor, authenticates/decrypts Snapshot,
checks current history index and rekey evidence; it is not receipt
metadata masquerading as an actual read. A scale runtime service
checks the local pin and generation before and after readback,
rejects a stale proof, wrong authority identity, missing current
Snapshot or changed local pin. It returns only typed verified
version IDs/counts, key generation and history page count (not
history event count), no raw key, names or material. No newest
network head or durable receipt proof is implied.

The explicitly constructed immutable status session holds verified
public-context/receipt access and obtains the current device
identity from a runtime callback on each operation; it does not
copy the private identity into the stored session. The runtime
assembles locators/owner context internally, not a UI request.

Under explicit build tag enbu_next_candidate, the separate app
port maps exact status to numeric/boolean DTO and typed errors.
An experimental Cobra root constructor and separate desktop
JSON-RPC handler share that port; neither is registered in the
existing CLI main, desktop.Service default methods, or installed
frontend. This is an actual route through the checked runtime
service, not a fake UI backend. The core v4 recovery fixture independently verifies runtime status.
The separate tagged upper-layer test/nextcandidate fixture authors
actual genesis, Commit, new-person and same-person signed state,
preseeds exact local OCI objects (no network publication in this
upper-layer fixture), verifies actual prior/current pin receipts
and returns identical status through app, CLI JSON and RPC, typed
conflict for stale pin, and no remote writes. Default RPC methods
remain unchanged. No higher-layer import from a core test; the
normal build tests the runtime status, and the tagged top-level
test explicitly exercises these adapters.
The existing two JSON null literal sites share one constant with
the tagged handler, preserving behavior. No default application,
descriptor selection, provider access or GUI activation changes.

Next: complete the real provider transport/owner/locator contract,
independently verified current receipt reconstruction and typed
Join selection/apply/retry binding through this same service
before exposing an opt-in runnable command. Keep descriptor/state
in a dedicated candidate namespace. Real installed Windows/macOS
GUI and VS Code tests come only after the shared interface and
storage/crypto contracts are reviewed, in existing runner jobs.

### Bootstrap-only signed shard capacity experiment (not normative)

A test-only explicit signed directory binds the exact initial Anchor
control locator and ordered 2/4/16 prefix partitions. Each shard
has a distinct fixture-only root-address domain derived from the
actual Anchor ref and ordinal, exact control placement, signed
object count, canonical descriptor-index digest, actual OCI
manifest SHA-256 and independently checked SHA-384 object identities.
The directory itself is an exact content-addressed blob in an
independent OCI manifest. Its signer must match the authority in
the actual independently checked signed Root/Grant/Anchor. Only
public trust records can be read before directory signature checking.
An initial full manifest descriptor union must reproduce the exact
original canonical logical index, reject absent/duplicate/wrong
partition entries, and respect the unchanged 4,096 descriptor
per-manifest cap. Missing shard, wrong transport digest and
wrong authority signature are tested. No global list/search, no
provider write or root retirement semantics.

Actual local HTTP experiment on the same 1,000-person/3,000-device
fixture; temporarily larger flat reference is comparison only.
One run (random synthetic age ciphertexts vary partition population):

| Root layout | Largest layer count | Cold manifest/blob GET | Cold manifest/blob bytes | Fresh selected manifest/blob GET | Fresh selected manifest/blob bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Flat (reference 8192 budget only) | 4416 | 6/48 | 1305586/434099 | 4/28 | 1303162/141275 |
| 2 shards (4096 cap) | 2226 | 8/53 | 1307422/464045 | 5/28 | 1303933/141275 |
| 4 shards (4096 cap) | 1148 | 10/53 | 1308964/464605 | 7/28 | 1305475/141275 |
| 16 shards (4096 cap) | 301 | 22/53 | 1318216/467963 | 15/28 | 990002/141275 |

Fresh selected measurement begins only after a complete checked
initial emergency proof and directory inventory; all selected
network manifest caches are empty. The checked in-memory prior
directory/trust proof is retained, not reconstructed from disk or
assumed on a cold client. All layouts produce the identical live
view digest, actual HPKE five, selected roster pages two, no
repeated complete roster page scan. Fresh selected cost excludes
the verified prior emergency proof as reported separately.

Recommendation: two initial fixed prefix shards are a capacity fix
with minimal extra request/byte overhead in this test, not a
performance win or provider-parity guarantee. Sixteen partitions
save about 24% selected manifest bytes but add eleven manifest GETs
versus flat; normal backend latency can dominate. The earlier
per-cut nested-index proposal is different and remains held.
No production reader/writer adoption, changed 4096 cap, normative
root design, durable directory, GHCR write or provider-retention
claim is made by this test.

### Local runtime selected-device preparation and restart

The verified existing-device selection now carries person ID,
stable slot, device ID and exact approval ID as one typed value.
Constructing a same-person intent uses that value; changing the
separately repeated person/slot fields is rejected before authoring.
The selected device is read from actual prior authority scope and
selected roster/seat path, not a UI-provided leaf claim. Authority's
own person remains explicitly unsupported in this candidate.

The experimental runtime derives the next root's bounded retained
owner hints internally: fetch the exact current prior control
manifest and independently verify its descriptor index; combine
its own exact object IDs with the prior current binding's already
checked inherited owner hints, rejecting overlap and excluding
exact newly introduced control IDs. No global list/search or
separate UI route/map form. Required retained objects are still
read and checked against actual prior physical roots by independent
pending and publication verification. Cold durable authenticated
owner directory and safe pruning are not inferred: inherited hints
can include unused historical objects, bounded at 8192 for this
local profile, and must be reconstructed from actual prior proofs
after restart. The test compares derived hints with the separate
previous fixture's reference map and verifies one actual extra
manifest GET/no blob GET; missing prior manifest fails even if
old hint metadata remains.

Actual runtime selects verified existing person/slot/device/approval,
authors and independently verifies v4 pending, interrupts real
local blob publication, reopens persisted state and reconstructs
signed prior; rederives next owner hints from actual prior
descriptor index and pending introduced IDs without caller input.
The original v4 selection digest must match before recovery.
Wrong selection/explicit slot, zero route budget and missing prior
manifest are refused. Successful recovery advances seq2/local
generation3. Runtime prepared handle retains encrypted verified
pending bytes and original explicit selection only, not raw
private identity or signer. It still uses the isolated local
transport and no existing CLI/GUI default or GHCR activation.

After successful independent publication readback, the runtime
returns a new immutable status session using the exact verified
binding set and internally derived current route hints from that
operation, not UI-supplied next locators. It independently reads
the actual seq2 Snapshot/history with live value preserved; the
old session still detects its pin is stale rather than silently
advancing. A next authoring operation requires explicit remaining
root budget before preparing any new plan. This continuation is
local-only: it does not discover Join requests on a live provider,
change directory lifetime policy or register an approval action
in existing CLI/RPC/GUI.

### Local signed Join review and explicitly compared nonce

The read-only experimental runtime accepts an exact Join locator
only from its internal resolver, independently opens the actual
prior authority and validates the signed Join envelope, exact
record ID, workspace/scope, fresh device card, and authority-only
encrypted display label. Already-admitted/retired devices and
authority self-identity are denied. The observed admin display
fields are limited to device, comparison nonce and decrypted
display name; the opaque in-memory review retains exact prior pin,
Join locator, device and nonce only. The name is neither retained
in the review nor persisted in local pending. No real user data,
discovery, listing, or app registration is part of this fixture.

The reviewed runtime requires an explicit compared nonce and the
actual selected existing person/device/seat/approval; it reopens
the prior selected role and requires the exact full selection,
then independently verifies the Join again during authoring and
pending/publication verification. A caller cannot construct a
valid opaque review from raw fields or use a review from another
pin. This is a typed explicit comparison contract; software
cannot attest that a person actually compared two displayed
codes. A future UI must require that explicit action before
calling the reviewed prepare/resume lane; there is no automatic
approval behavior here.

Actual local fixture observes the signed self-declared name,
rejects wrong device identity/locator/nonce and already admitted
device, and never stages or writes from review alone. After real
partial upload, original signed prior and same Join are re-observed,
explicit comparison re-supplied, and exact v4 pending verified/
resumed. A separate fixture-tag fault hook delegates the existing
real completeIssuance proof and lock checks, injects failure
after the actual pin CAS but before exact pending cleanup, then
reviews the original prior while local pin already equals the
pending next. Fresh independent readback and cleanup succeed
without remote writes; no new auto-approval, pin bypass or
default-build hook. Existing actual subprocess-death test remains
separate and covers process exit without Close after partial upload.

### Explicit experimental app approval/retry port

The separate `enbu_next_candidate` app constructor is not registered by the
default CLI or desktop. It receives an internal resolver for an already known
Join statement ID (no discovery; no transport locator exposed to UI), an
operation-owned authority signer provider, and the verified runtime session.
Only the observed label, public comparison code/device and explicitly selected
existing person/device/slot leave the app. The approval ID, opaque observation,
exact owner route map, keys, and pin are not UI inputs.

An independent 256-bit random token is issued for each Join review or device
selection, valid for five minutes, bounded to 32 live observations. Tokens
are held only in process, distinct by operation, bound to the exact checked
prior/current pin and local generation, and, for Retry, exact staged next pin.
No new approval is offered while issuance is pending. A matched pair requires
the explicitly supplied comparison code and local generation; using a review
token for selection, mismatched code, wrong generation or role, or expiration
does not publish. A valid attempt consumes the current observations even if
publication fails; Retry requires re-observing the actual original prior and
explicitly selecting and comparing again. It does not automatically approve,
nor attest that a human has actually compared the out-of-band code. The
runtime independently rechecks the actual signed Join, selection and outbox
before issuing/committing. The app swaps sessions only after verified
publication/readback, local pin CAS and pending cleanup.

A separate build-tagged upper integration test uses an isolated writable
loopback OCI fixture and actual signed genesis, commit and first-person
admission. It observes another signed Join, checks invalid/expired tokens,
then drops exactly one actual blob write. The old verified state remains
seq1/gen2; duplicate approval is rejected. Fresh pending observations and
explicit comparison resume exact publication; all three manifests become
available and the session reports seq2/gen3 with the prior live artifact.
This is not installed GUI, live GHCR, a durable authenticated owner directory,
delegated authority, production key provisioning, or a production protocol
activation. Default app/CLI/desktop contracts remain unchanged.

### Bounded authority-only roster choices

The tagged authority app no longer needs a manually entered prior device ID
for the selection flow: `RosterPage(page, pending)` is an explicit read-only
choice observation backed by the actual prior authority proof. It reopens
the authority identity and signed Anchor, authenticates its roster index and
the selected roster page, checks exact page fences/order and selected active
membership, and rechecks the local pending/current pin and generation before
returning. It reports only the ordered people's display names, writer flag,
and active device IDs (needed for explicit selection); authority's own
person, suspended devices, approval IDs, page locators and keys are omitted.
The decoded page and output device count remain bounded; missing, malformed,
retired/inconsistent or out-of-budget evidence fails rather than presenting
a truncated or fabricated list. The page result is not a grant or a proof of
possession; selecting a device still independently reads its actual seat and
card, and then approval uses the existing reviewed explicit comparison.

This operation reads the authority's own role page plus the requested page;
it does not enumerate the other roster pages or claim completeness from any
single page. The initial emergency bootstrap verified all pages separately.
No discovery, search, default registration, real GUI or provider mutation
is implied. The loopback fixture uses public synthetic identities and tests
missing unrelated versus selected page after complete verified prior
bootstrap, permission display, invalid pages and wrong authority. The
writable tagged app integration chooses an actual device from this page
before Select and repeats the explicit pending selection after interruption;
the old session is no longer accepted after verified completion.

In the three-person emergency fixture, after authenticating all three initial
pages, page 2 succeeds with page 1 deliberately absent: 4 manifest GETs and
15 blob GETs including the actual prior authority/Snapshot/history checks.
Requesting absent page 1 fails closed. The one-page application flow and
three-page authority observation are separate from production-scale
membership admission or GUI latency measurements.

### Explicit desktop/RPC candidate approval boundary

The build-tag-only desktop approval port maps the typed app API to minimal
JSON DTOs. The separate experimental handler accepts only the six explicit
methods (status, roster page, review, select, approve, retry); it is not
added to the existing desktop Service, generated bindings, or default RPC
Methods. Exact 48-byte hex statement/device IDs are decoded before the typed
app call. Review returns its opaque token, observed public device/comparison
code, display name and generation; Select returns only token, device and
generation (the app retains the full verified person/seat/approval tuple).
The roster page returns display names, writer flags and hex device choices.
No keys, provider locators, approval IDs or internal proof are RPC fields.

The bounded 16KiB UTF-8 request must be an object with unique exact field
names and a string/numeric request ID. Positional parameter counts and
primitive values are explicit (no defaulting omitted or null pending mode,
comparison or generation; no notifications can approve). The usual
application error payload shape is reused, while malformed requests receive
generic errors without echoing comparison codes or tokens. The actual app
still owns token TTL, prior/generation/pending-next binding, explicit
comparison and verified publication/session replacement.

Independent upper fixture exercises the actual JSON boundary, including
malformed hex, duplicate/unknown fields, absent/null/wrong parameter type,
missing request ID, wrong operation/expired token, wrong comparison/
generation, partial blob publication, repeated approval rejection, fresh
pending observations and retry, then actual new verified status and two
selected-person devices. Direct app integration remains independently
tested. This is not running an installed GUI or activating the candidate
protocol; the CLI requires a separate single-invocation human confirmation
flow rather than persisting tokens across invocations.

### Checked staged recovery observation

The independent explicit app/desktop/RPC recovery status is a read-only
operation, not a side effect of an HTTP error string. Ready requires an
actual current authority Status and no locally staged issuance before/after
the check. A pending result requires a decoded exact v4 same-person outbox,
both exact predecessor and current local pin (either prior or staged next),
reopened actual prior authority/Snapshot/history, the staged independently
signed exact successor Anchor and expected horizon/skip/key transition,
and exact top-level staged Snapshot, history index, Coverage, roster/seat indexes and tree-root
content identities. The local pin and exact decoded outbox bytes are checked
again before responding. Missing/invalid/foreign/unauthorized evidence causes
an error rather than advertising a recoverable operation. The local checksum
is not a MAC.

The typed phases are ready, pending re-review, or pending cleanup re-review
(local pin equals staged next). Pending/required re-review do **not** assert
that the original selection, entire staged inventory, ciphertexts, remote
publish result or recipient possession has been independently verified now;
they only identify the local operation that needs the original explicit
review/selection/compared code. The unchanged Resume path performs all exact
verification and actual remote readback before completion. The old app state
is not silently switched to the pending next; the cleanup phase is explicitly
an observation of the local pin, not a new verified status. Unknown HTTP
outcome is not success.

The candidate fixture tests the ready and actual interrupted publication
phases, wrong authority/identity, corrupt local pending bytes, no remote
writes from observation, explicit retry and stale old session after verified
completion. The existing fixture hook that interrupts after actual local
pin CAS but before cleanup verifies the separate cleanup review phase
without permitting extra writes. The explicit RPC method remains absent
from default registration. No installed GUI, live GHCR or production
protocol activation is claimed.

An additional fixture re-encodes the local checksum after dropping the signed
history-index object; the header observation still rejects the staged bytes.
A real v3 new-person outbox and mismatched prior receipt are also denied by
the v4 same-person recovery status lane.

### Single-invocation terminal candidate approval

The separate explicitly constructed `enbu-next-candidate-approval` root
provides read-only `status` and `recovery`, `approve <join-id>` and explicit
`retry <join-id>`. It is never registered in production subcommands or
main. The Join ID is a public exact 48-byte hexadecimal statement identity;
there is no key, locator, token, comparison flag, `--yes`, or unattended
approval path. Approval requires terminal stdin and stderr via the existing
CLI terminal check. EOF, empty values, oversized/malformed input, bad device
number, cancellation, wrong mode/generation, expired reviews and mismatched
comparison never automatically enter issuance.

The command checks actual recovery state, observes the signed Join, displays
the label safely quoted and the observed comparison code, and shows the
authenticated roster page (next/previous navigation, explicit device
number). It keeps opaque tokens only in the app process and asks the person
to enter the code shown independently on the new device. It then calls the
existing typed app approval action with the exact reviewed generation and
whatever comparison was actually entered. The command cannot attest that
a human compared two physical screens. Prompt writes/errors and context
cancellation are checked before mutation. On an interrupted attempt only
the independently checked local recovery observation can advertise pending;
unknown outcome is not success. A successful stdout response reflects the
actual verified new app status.

The upper test uses terminal stand-ins and separate command invocations
with fresh app ports (no transferable token), an actual signed Join and
isolated writable OCI registry. It exercises invalid/noninteractive/EOF/
cancel/expiry modes without writes, actual dropped blob publication,
fresh explicit retry with original Join/review/selection/comparison, verified
new pin and stale repeated invocation rejection. This is not an installed
GUI, real terminal subprocess crash or production provider integration;
the independent lower process-death and after-pin recovery tests cover
those local interruption boundaries separately.

### Read-only cold candidate runtime reconstruction

The separately invoked local runtime factory accepts an internal transient
historical witness: exact initial Root/Grant/Anchor/Snapshot/Coverage
locations, ordered exact historical cuts, and each original explicit
admission intent. The witness is not a trusted receipt or a new approval;
the existing independent actual signed Join, selected device/approval,
person/slot, authority-approved label, control/data, exact inventory and
successor verification is reapplied. The raw identity is not a field in
this supplied witness; the runtime obtains it from the existing identity
provider for the operation. This factory does not serialize the supplied
intent/name/nonce or retain a plaintext historical recipe in the session.

The target is the exact persisted local pin, or the original staged prior
if the local pin and decoded pending issuance match its prior or next.
The number of witnessed cuts must equal the target sequence (bounded
candidate history limit, not a product cap). Reconstruct genesis from
actual signed roots and complete verified initial state; derive each
successor's retained-owner routes only from the actual SHA256-checked
manifest descriptor index of its exact new control root and previous
verified immutable owner manifest/inherited map. No caller retained route
map, global root enumeration or raw persisted proof is used. Then verify
the actual transition and complete used inventory before moving to the
next historical link. The final independently verified authority position
must equal the exact target; re-open actual pinned status or checked
pending recovery, then recheck local pin and exact outbox unchanged. This
factory writes neither remote roots nor local pin/outbox. It is bounded
full-history revalidation on cold start, not an optimized ordinary pinned
read or a production durable authenticated owner directory.

Every supplied OCI binding must be accounted for by the witness or a
separately declared known Join location. A declared known Join is actually
observed and authenticated against the reconstructed prior, never
automatically admitted; a pending reconstruction requires at least one
already known Join location, but its exact original selection digest can
only be matched by the later explicit review and full retry. Missing/undeclared/mixed roots, wrong actual
authority, malformed/old/out-of-order historical recipe and altered original
approval data are errors. The exact historical label matters: authority may
have approved a different label than the device self-declared, so the
factory never replaces the original intent with an invented value. Discovery
and authenticated persistence of the historical witness itself are unresolved;
reconstructing historical intent solely from signed state is a separate
design problem. Initial sharding proposals and default CLI/GUI, live GHCR,
new user identity provisioning and installed GUI remain untouched.

The fixture separately measures full two-cut cold replay and subsequent
pinned status; after real partial publication and the after-pin-before-
cleanup fault, the runtime is recreated through this read-only factory
before fresh explicit review/retry. No historical replay becomes an
implicit new approval.

Measured on the exact synthetic two-cut ready fixture (one new-person and
one same-person admission): cold reconstruction performs 32 manifest GETs
and 134 blob GETs, including independent final status verification; the
subsequent ordinary pinned status performs 5 manifest GETs and 14 blob
GETs. Both are read-only. These are local loopback counts for a tiny
historical replay, not latency or 60-admission/full-scale performance.

**Retention boundary:** this bounded historical recipe replay only works
with the required pre-GC objects still retained in the fixture. The
specified retention table in README keeps Join requests only until the
next deletion plan after the Authority answers, Snapshot roots only current
and previous, and Coverage only back to the horizon. Therefore this is
not the production cold path after GC. The specified current-checkpoint
starting point and same-term skip-to-pin/current-roster catch-up need a
different proof, with the retained local observed revocation/approval
baseline and exact current signed roots. No local pin MAC or rollback
protection beyond the stated trust boundary is implied.
