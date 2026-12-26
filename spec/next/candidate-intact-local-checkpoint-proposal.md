# Candidate exact checkpoint reopen from intact local state

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

Design note, not normative protocol, a product activation, or a proof of
a newly admitted/current reader. It follows the separate current
checkpoint and sparse signed-link experiments.

## Threat model correction

The next spec explicitly excludes "rollback of the whole local state"
from guarantees (README, guarantees paragraph immediately before
"Threat model summary"). A storage writer cannot regress an intact local
pin. This is not a guarantee that a valid older copy of every local
state file, key and outbox can be detected. Portable TPM counters, a
server-side monotonic oracle and a new trust service are not silently
required. Corrupt, partial and inconsistent local candidate state,
including a pin with a different checkpoint/baseline generation, must
still fail closed. The scope does not assume uncompromised remote data;
actual signed records, descriptors and selected authenticated material
must be verified.

## Local transaction shape

One candidate atomic state envelope, not two independently updated
pin and approval files:

- Explicit local schema and rules version, local generation, precise
  workspace, scope, device, Root, Grant, Anchor, term and sequence.
- Typed own-device observed approval, rights and held revocations,
  distinguishing known none, observed revoked and never observed or
  unavailable. Only observation actually established at the accepted
  checkpoint can initialize known state. The existing isolated A
  authority-only read receipt lacks a general cross-term per-right
  baseline; do not manufacture one from a current roster.
- Exact current Anchor-control and Snapshot locators and bounded
  observed owner/sequence/record coordinates needed to reopen the
  selected current control inventory. Do not imply this is a normative
  cold-provider owner-directory, complete storage-discovery witness,
  or retain former Join/Snapshot/Coverage/Commit plaintext, member
  private identities, material keys or a full historical-issuance
  receipt. A first iteration is the existing single-Root/term1
  authority own-pin profile only.

The envelope must be derived by the existing checked receipt boundary,
never directly from caller assertions, decoded CBOR, a successful HTTP
response or possession of a current key. Use a checked schema, bounded
canonical decoding, exact pin/generation, consistent role and locator
address and identity. A decoded envelope is a **local observation**,
not authority, a pin-advance proof, a publication receipt, a proof of
freshness, or an authenticated current global roster.

Version 1 candidate pins currently encode only exact public identity;
they have no such baseline. Reopening a v1 state must yield a
missing-baseline/review or independently revalidate from exact retained
evidence, never populate known rights from the storage result alone.
The existing candidate pin validation also hard-limits term1 and the
64-cut scenario. It is a separate bounded fixture schema, not the
next protocol guarantee of no fixed limit on cumulative records. Do
not increase that local limit to pretend cross-term rules are complete.

Possible additional local state integrity: use the existing device
signer/domain API to attest one exact deterministic envelope, with
independent read-side verification via the actual pinned signing card.
This could catch unauthorized local mutation without inventing
cryptographic primitives. It cannot prevent replay of a whole valid old
envelope/state. Exact signing transcript, local key provider access,
hardware latency, privacy envelope and recovery behavior need review
before selecting a format. Do not claim a MAC from a checksum; do not
sign caller-generated baseline data. No signer contract is adopted here.

## Atomic persistence and interruption

The existing candidate Store already acquires a root-relative lock and
validates the expected generation before atomic replace. Extend the
same state transaction rather than mirroring an additional checkpoint
file. Never write a pin without its matching observation nor generate
a newer baseline for an older pin. Integrate with the actual issuance
outbox: a staged issuance keeps the prior envelope; only independently
verified publication may commit the matching successor envelope with
the expected prior generation, followed by removal of that exact
outbox. Interruption prior to replace leaves the old complete envelope.
Interruption after replace but before cleanup leaves the next complete
envelope plus the exact staged outbox. A separately reviewed
cleanup-only path may remove it only after confirming matching original
intent and independently verified state. Partial data, identity mismatch,
wrong prior/next generation, altered outbox or missing required evidence
are not success.

Tests need actual process-death boundaries, fresh process readback,
file truncation/canonical/budget/cross-file mismatch rejection, wrong
device and Root/Grant/Anchor substitution, independent actual signature
and material checks, and no publication from the resulting observation.
A valid whole-local-state rollback is explicitly excluded, not a false
negative to turn into a synthetic monotonic proof.

## Reopen operation

Under intact locally accepted persistently observed state, re-read exact
pinned Root/Grant/current Anchor under their checked signing chain. For
the narrow same-term profile, check exact current recipient identity
and selected seat/tree/roster plus the signed Snapshot commitment and
encrypted current history index, with optional full selected material
identity. Revalidate actual retained older control ownership by
referenced exact signed owner records, no global repository scan, no
historical intent/old data pack prerequisite, no assumption that all
owner locators arrived independently validated merely because they were
decoded. A local observed exact owner coordinate is not a claim that
a remote provider can find it without the candidate resolver. Avoid
loading the entire historical proof/roster chain on every reopen;
measure actual selected path/object count and distinguish cold lookup
cost. Clarify the minimum retained owner-boundary evidence before
defining a fit-for-product format.

The current signed-sparse link adapter establishes a supplied same-term
relationship only. A new pin, newer accepted rights, recovery review,
active carried Grant, first-Anchor baseline availability after skipped
handover and durable provider owner-directory discovery are separate
unresolved contracts. Exact current read only from intact own pin is
the first safe scope. No normative CDDL, production default, live GHCR
write or real native GUI claim.

## First signed local-state witness experiment (implemented)

Independent from the existing app and protocol wire. Local deterministic
CBOR envelope: `[body: bstr, signature: bstr]`. Body is the canonical
array `[version=1, pinState, ownObserved=1, anchorLocator,
snapshotLocator, owners]`; `pinState` is the existing exact candidate
v1 pin including local generation; a locator is
`[placement, role, recordRef, syntheticRoot, syntheticManifestID]`,
using the existing typed exact record ref. Each owner entry is
`[sequence, anchorControlLocator]`, sorted and unique from seq0
through exact pinned seq (bounded 65 entries / 64 fixture cuts).
OwnObserved=1 is only the prior authority's actual known active-device
inventory evidence, not serialized rights/approval or revocation
history. The local envelope is max 64 KiB; strict bounded deterministic
CBOR rejects noncanonical, malformed, unknown and mismatched fields.
There is no new remote wire format.

The existing device `signing.Signer.Sign("enbu.next.local-checkpoint.v1",
body)` signs the exact canonical body; the existing composite Signer
domain API delimits it with NUL (same primitive as current signing
API, a distinct local domain from protocol signatures). The actual
pinned authority card independently verifies the signature. Preparation
requires exact matching actual pin/authority receipts and checked local
generation (seq+1 within this isolated one-operation-per-cut fixture).
No raw/foreign keys, material, member list, asserted rights or issuance
receipt is exported. A signed envelope may be malformed and fail
structural checks; a verified local envelope is not current authority
or a new pin proof.

Actual fresh read uses only the separately supplied local envelope
and expected intact local pin, already known exact resolver/bindings,
own retained identity and actual pinned Root/Grant/Anchor; no live
prior authority receipt or historical recipe. It validates the signed
envelope against the actual pinned card, then re-verifies a selected
retained control owner's actual signed Anchor once on demand under the
exact Grant, using its previously observed exact ref/sequence/locator.
There is no global historical fetch, owner list scan from storage,
or discovery. The selected current seat/tree/roster, Snapshot keyed
commitment, encrypted history index and optional chosen material are
actually verified again. The fixture's locator is not the actual
physical OCI manifest digest; the separate verified candidate
resolver remains required on restart and still needs a normative
product discovery contract.

Actual loopback case: one authenticated admission and the original
two-chunk binary. Four obsolete roots (answered Join, covered Commit,
old Snapshot and Coverage) absent. The fresh read from the signed
envelope (5,875 bytes in this observed run) required 5 manifest GETs
and 16 blob GETs: one extra actual old owner record versus the earlier
in-process witness 5/15, no remote writes. Removal of the currently
needed old administrative owner record fails rather than using the
local signature as a replacement. Wrong signer/card/receipt, corrupt
signature, v1-without-baseline, wrong pins/generations/device, wrong
recipient, and malformed envelopes fail closed. The local signature
does not prove the contents of all prior history or rekey semantics.

This first experiment only reconstructs from signed bytes; the single
atomic signed checkpoint store, process-death behavior and pending
outbox integration are separate next slices. No installed application,
new-device/cross-term acceptance or hardware Signer latency measurement.
Whole valid local-state rollback remains explicitly outside guarantees.

## Single atomic signed local-state store (second experiment)

Explicit `SignedCheckpointStore` mode uses the existing rooted
candidate pin filename, OS lock and atomic replace (same one state
file, no independently mirrored baseline file). The existing v1
`Store` does not interpret this mode; no silent migration or default
registration. It receives only actual independently checked pin
receipts and a matching in-process signed observation prepared from
that exact receipt. Private signer access remains outside the
filesystem shell. Decoding a valid signed local file produces only
a read observation: it cannot manufacture the preparation capability.

Under the lock, the new store verifies the exact complete prior signed
envelope, recomputes the existing pure expected-generation/pin-CAS
decision from the actual receipt, checks the exact prepared next
envelope and signature, atomically replaces the single file, then
reads back and checks byte equality and signature/pin. An already
verified exact same-position retry returns the existing envelope
without a new signature or file write. A present issuance outbox
currently refuses ordinary commit; dedicated Stage/Complete integration
is the next boundary, not implemented by this slice. Old v1, partial
or corrupted files, wrong prior generation, wrong device card, mismatched
receipt and a decoded observation supplied as preparation fail closed
without overwriting the original file.

Actual process-death tests use synthetic signed genesis and actual
scale admission receipt. Child exits while the operating-system lock
is held before atomic replace (after temp data sync), or directly after
the atomic replace returns but before readback. A fresh process verifies
the original exact complete signed envelope in the first case and the
new exact complete envelope in the second, expected seq/generation 0/1
and 1/2 respectively; byte equality is checked independently. The
existing rooted atomic rename routine uses file sync and best-effort
directory sync; these are process-death tests, not a guarantee across
power loss, all filesystems or whole valid local-state rollback.

Separate actual loopback publication fixture: the existing service
produces actual verified synthetic receipts, then an explicitly dedicated
experimental signed store commits them, closes, and is opened fresh.
After retirement of four old-data and answered Join roots, the persisted
signed bytes are independently reloaded/verified and the original
two-chunk material is actually authenticated again: GET 5 manifests /
16 blobs, no remote writes. No in-process prior receipt is passed into
the read. This test is not simultaneous product v1/signed authoritative
storage nor a migration of the existing live publication service.

Hardware signer latency, native filesystem behavior on other OSs,
normative owner discovery, new/active pin advancement/recovery and
authority issuance outbox integration remain distinct. No server/GUI,
production default, new protocol CDDL or real GHCR changes.

## Exact pending issuance and signed state (third experiment)

The explicit signed checkpoint store now supports Stage/Complete using
the same authoritative local state file and OS lock. Stage accepts only
the independently prepared exact `VerifiedCandidateIssuance`, exact
signed prior position and expected generation; the raw pending bytes
are atomically written and checked back. Same bytes are idempotent,
different pending operation conflicts. The ordinary Commit still
refuses a present outbox.

Complete requires the actual independently checked publication
`CandidatePinReceipt` matching the pending prior/next, cut and
operation/selection (existing v1–v4 exact matching). It cannot accept an
unknown remote outcome, decoded local signed observation, mismatched
prior/operation, wrong authority card or stale generation as success.
Under the same lock, the exact matching signed next envelope is
atomically replaced and independently read back first. Only then is
the still byte-identical pending file removed; directory sync is best
effort. Exact cleanup retry with the already persisted next generation
requires the matching actual receipt and removes the matching pending
without re-signing or re-publishing; after successful cleanup that
same exact next position can return its already verified local
observation without writing. No claim is made that an absent pending
file proves arbitrary prior session history.

Actual process-death tests before replacement and after replacement
before readback/cleanup leave the exact old or next signed complete
envelope, respectively, and keep the exact pending bytes in both
cases. A separate fresh-store retry using the actual checked matching
receipt completes cleanup without a new signed envelope. Stage
interruption before replace, wrong card/generation/operation, duplicate
stage, unknown result, stale cleanup and ordinary Commit with pending
all fail closed or preserve exact idempotence. These are actual
process-exit/local-filesystem checks, not power-loss or whole-local-state
rollback guarantees.

The actual loopback v4 same-person second admission fixture stages
the exact selected-person/device/approval-bound operation, refuses an
alternate v3 operation, injects a real partial upload failure, retains
the exact signed prior seq1/gen2 and pending bytes, retries the
same actual immutable plan, independently verifies real publication
and commits seq2/gen3 before cleanup. In the observed fixture:
partial HEAD/POST/blobPUT/manifestPUT=10/8/8/1;
exact retry=18/4/4/3. The original selected two-chunk material still
authenticates from the signed current state under key generation3
with GET 5 manifests/16 blobs. Local stage, failed local completion,
successful signed state completion and selected read do not themselves
write to the provider. This is the synthetic loopback workload, not
a live GHCR performance/availability claim or a product deployment.

The lower store/receipt boundary is now validated; the existing
application-wide publication orchestrator still uses its original
candidate store, not this explicit signed mode. Reconstructing the
required checked issuance context independently on a fresh real
process and integrating that exact recovery/cleanup path into the
candidate CLI/desktop shared service remain separate next steps.
No protocol CDDL, existing default runtime, installed GUI or live
provider write.

## Explicit shared candidate signed membership runtime (fourth experiment)

The candidate publication orchestrator now has a small internal store
boundary; the existing public `New`/`NewMembership` constructors and
their v1 persistence path retain the original behavior. A separate
`NewSignedMembership` explicitly selects the signed store only for
scale admission steps (v3/v4). Other steps are refused before staging
or publication. The candidate local constructor reads actual signed
initial Root/Grant/Anchor and immutable authority card under the
trusted genesis and exact candidate profile, then verifies the signed
local state belongs to that exact workspace/scope/device/Root/Grant
identity. It does not infer current authority from a caller-supplied
raw card or discover newer records.

The existing shared `begin/resume` path revalidates the exact pending
intent/selection, publishes in the same existing Snapshot, Coverage,
Anchor order and independently checks actual readback. Only then does
the signed adapter derive the exact resulting expected-generation pin
from the actual scale receipt, match the exact pending operation, get
the existing operation-owned signer, prepare the signed local state
and atomically complete it with the exact pending cleanup. The signer
is closed after use. A missing/unavailable signer after successful
remote publication and independent readback leaves the original
signed prior and exact pending intact. An exact already-next retry
requires no new local signature and performs no provider writes;
it still must independently revalidate the actual receipt.

Actual synthetic loopback source: a real partial v3 upload, followed
by a fresh explicit constructor and independently reconstructed
Genesis authority proof, then a deliberately unavailable signer
after successful independent readback, both retain the exact prior and
pending. A further fresh constructor and exact retry completes seq1/
gen2. An idempotent completed retry with signer unavailable neither
obtains a signer nor writes the provider. The existing shared
`ScaleStatusSession` then selects the actual prior existing person/
device and prepares/executes actual v4 same-person admission, advances
to seq2/gen3 and observes the new exact current status. The incorrect
authority identity constructor and unrelated first-Cut operation are
rejected before pending writes or signer acquisition. The fixture
uses operation-owned synthetic signer wrappers, not measured hardware
signer latency.

This is explicit **candidate shared service** integration, not default
CLI/GUI or actual installed native UI, nor a fresh real process
authority reconstruction after old data was pruned. The pre-GC bounded
prior witness path and signed exact read-only checkpoint remain
distinct; the latter must not mint authority issuance proof. No new
remote owner discovery, current-term activation, normative CDDL or
live GHCR.

## Existing tagged candidate app/CLI/desktop RPC in both modes

The existing direct app approval, terminal CLI approval and desktop
JSON-RPC approval integration suites now run their unchanged scenarios
in both the original v1 and explicit signed checkpoint modes. Only
test fixture wiring changes; no production command, RPC method or
native GUI registration is made. The signed fixture initializes the
same exact generated genesis and actual verified first admission in a
dedicated signed store. It then uses the same shared candidate app
and existing terminal/RPC ports for the next same-person admission.

Actual loopback tests in each of the six cases (3 suites × 2 store
modes) pass. The existing exact review/comparison, operation/generation
token, expiration, user cancellation/non-TTY, invalid input, corrupt
pending, wrong identity/foreign prior, stale/duplicate request and no-write
assertions are preserved. The real partial upload exposes pending
review, not success; explicit valid retry performs actual publication
and verified next state, with exact persisted seq2/gen3 independently
checked in each fixture. Signed CLI retry creates a new command and
port, fresh rooted signed store handle and new signed service, and
reconstructs the prior through the earlier bounded actual pre-GC
witness. Signed RPC also opens a fresh port with that reconstructed
prior and rejects the old port's token. The resulting current state,
roster and recovery observations match the actual verified completion.

Focused six cases observed 4.890 seconds total on the local single-CPU
test configuration; this is a correctness gate, not a native GUI or
production latency claim. The upper suite uses actual loopback OCI,
synthetic keys and a new local store handle in the same test process.
Actual process-death before/after atomic replacement is separately
tested in the lower store, not falsely claimed of the terminal/RPC
process here. Existing v1 mode is still tested and no default
registration, normative owner discovery or post-GC authority issuance
is added.

## Encrypted authority checkpoint experiment

This separate local candidate schema has signer domain
`enbu.next.local-authority-checkpoint.v1`. Its canonical CBOR envelope
is [body bytes, signature bytes]. The body binds version, exact pin,
Anchor, Snapshot, Coverage, bounded known owner references, and
ciphertext. The actual pinned authority's existing age recipient
encrypts the private canonical body (pin, ready/withheld inventory
state, ordered historical receipt IDs/sizes/generations, sorted retired
DeviceIDs, and rekey obligations plus prior key/chunk commitments).
No DEKs, member names, or private commitments are exposed in plaintext.
The decoder independently checks actual pinned card signer, recipient,
exact expected intact local pin, canonical encodings and budgets before
reconstructing evidence from actual verified current and permanent
control objects. It rejects missing or altered owner references even
when the enclosing signature is valid. It does not derive authority
from an ordinary reader observation or trust caller-asserted roles.

The candidate re-reads the bounded permanent signed Anchor chain
(up to 64 cuts and 65 owners) and complete current authenticated roster,
Snapshot and Coverage and binds historical receipt locations to actual
retained pages. A withheld inventory remains withheld; an independently
verified complete rekey and explicit full roster refresh are required
before a further admission. This is a restart authority operation, not
an ordinary selected-read path. Physical OCI locator mappings are still
provided by an independently checked known local fixture resolver, not
production discovery or a normative owner directory.

Synthetic loopback tests with selected two-chunk material observed:
first post-GC authority checkpoint 8,175 bytes, 8 manifest and 17 blob
GETs; removal with withheld inventory seq2/gen3 8,739 bytes, 10/18 GETs;
after actual rekey and full roster refresh seq3/gen4 8,909 bytes, 11/19
GETs. These are individual restore counts, not full lifecycle/admission
or 1,000-person performance. Old Join/Commit/Snapshot/Coverage objects
are actually unavailable in the tested fixtures. The rekey restores
identical selected material bytes; a fresh nonretired device can then
be explicitly admitted at seq4/keygen4. Admission while pending and an
exact stale retired DeviceID Join replay produce no writes. A valid
authority signature on an invalid encrypted private state, false ready
claim, incorrect pin/recipient, omitted history/retired/rekey evidence,
or altered owner locator is insufficient for acceptance.

DeviceID is the SHA-384 identity of the immutable card (keys.md
59–75 and README 73/118). Normalized signing-key uniqueness in the
Root/Grant threshold (README 105–113) is not a permanent ordinary
member-key ban. Existing explicit reapproval is distinct from stale
Join replay (README 247–265, keys.md 345–366, protocol.cddl 492; new
edits after removal/re-add README 600). This candidate preserves exact
retired DeviceID evidence and does not auto-reapprove, impose permanent
same-key bans, or decide changed-card/key/person continuity policy.

The current intact accepted local pin is the trust root: whole valid
local-state rollback is excluded by the specification (README 1207).
There is no claim of TPM monotonicity, power-loss durability, fresh
untrusted-device bootstrap or production discovery. This is raw local
signed/encrypted bytes plus real revalidation, not yet an atomic
administrator checkpoint store or an integrated default CLI/GUI path.
No normative CDDL, existing v1, ordinary signed-own-read path, live
GHCR or production activation is changed.

## Routed encrypted authority store experiment

Version 2 of the candidate administrator checkpoint is a distinct
local format using the existing signer under
`enbu.next.local-authority-checkpoint.v2`, the same canonical public
pin/Anchor/Snapshot/Coverage/owners body, and actual pinned recipient
age encryption. Its private body is [version, v1 private baseline,
route witness]. The route witness stores actual SHA-256 OCI manifest
IDs bound to exact logical locator (placement, role, signed owner,
root, SHA-256 canonical descriptor index), in the fixed order
Root/Grant/all permanent Anchor owners/current Snapshot/Coverage.
Only current Anchor retained routes are stored as sorted SHA-384
object ID and strictly earlier permanent-owner ordinal. The exact
permanent owner roots remain, but older hint maps are not required:
a read of a retained object directly selects its actual owner root
without recursively traversing older maps. All retained hints are
checked against actual owner descriptor indexes, and cannot shadow
current introduced data. Every fetched blob still verifies both
descriptor SHA-256/size and SHA-384 protocol ID. No tag, list, global
search, fallback or remote discovery occurs.

The candidate captures only the known roots from a previously
independently verified actual authority receipt and validates actual
manifests. Old Join/covered Commit/previous Snapshot and Coverage
routes are omitted. Fresh restore takes an independent intact local
pin, actual known device/card/root/Grant/access identity and a new
untrusted read-only transport without any historical route map.
It verifies signature before private decryption, rechecks actual
Root/Grant/Anchor/card and chain independently, binds each actual
descriptor and owner, and uses existing complete roster, rekey and
historical page checks. It does not authorize from the decoded
local observation alone. No root-discovery authority is delegated to
the resolver.

The distinct explicit store uses the same single candidate pin
filename/OS lock, not a mirror; rejects v1, own-read, raw v1 admin
experiment, corruption and partial state without rewriting. Only an
opaque freshly prepared checkpoint for an exact independent receipt
can update the store using the existing generation/link/fork CAS
and rooted atomic replacement/readback. Pending issuance is refused
by ordinary commit; integrating the outbox and recovery is a
separate next slice. This is not a new default state path.
Whole valid local rollback, power loss guarantees, production
owner-directory discovery, or general user enrollment are not
claimed. Local candidate bounds are 2 MiB envelope, up to 64 cuts
and 8,192 retained hints in the current map, not product caps;
large-scale bounded restart design remains separate.

The locally signed prior baseline is a trust assumption: current
history IDs/order and retained object bytes/sizes, current roster and
rekey consistency are independently observed, but a deleted historical
event cannot be re-derived from current data if it is absent from the
trusted prior checkpoint. The locally recorded history-generation
assignments and complete retired set come from the previously verified
authority transition, not a remote enumeration after GC. This candidate
does not defend against a malicious holder of the actual authority's
local signing key rewriting the entire accepted prior local state.


Actual fresh two-admission post-GC loopback measurement: storing all
historical/current maps took 11,078 bytes; current-map-only took 10,711
bytes (-367 bytes, 3.31%) with the same exact restore GET 9 manifests /
18 blobs, seq2/keygen3, one live version, one retained history page
and verified same-person next authoring. The discarded old map had 7
hints; the current map has 15. A one-admission fixture changed
9,884 -> 9,882 bytes and kept GET 8/17 (capture GET 6/0). Capture
currently checks every permanent required root manifest, so ordinary
write capture is still linear; reducing redundant immutable evidence
rechecks needs a separate measured exact-prior contract. Neither
figure is a GC/scale or remote discovery guarantee. In the compact
two-admission fixture, a fresh explicit synthetic Join root was
attached only for testing by the checked resolver, then actual third
same-person publication and independent readback completed seq3/
keygen4, same live version and history. Old data remained unavailable.
Both CAS boundaries were tested by actual child process interruption
before/after replacement, not power loss. Existing state formats and
ordinary stored pending safeguards remain separate.

## Routed authority outbox and same-operation descriptor reuse

The explicit encrypted routed store now stages and completes actual
verified scale v3/v4 admissions under the same single pin/outbox lock.
Non-scale verified intents and any preexisting incompatible pending
format cannot be consumed or overwritten. A complete replacement first
authenticates and atomically reads back the exact new signed/encrypted
checkpoint, then removes only its exact unchanged pending bytes.
Unknown publication, unrelated receipt, decoded observation, stale
generation, invalid signature or missing actual proof cannot authorize
advancement. When the actual exact next state is already committed,
independent matching readback permits cleanup with no new local
signature. Actual child-process interruption is tested before staging,
after staging, before and after state replacement, and after completed
cleanup; this does not simulate physical power loss.

A combined explicit candidate admission readback/preparation operation
can reuse only the immutable actual descriptor indexes verified in
that exact readback's private fresh OCI session. It binds the exact
source, locator, manifest digest, accepted prior pin, actual authority
identity and signed successor returned by the independent publication
verifier. The same operation still fetches every required permanent
or current root whose descriptor index it did not actually read.
No prior-operation or persisted descriptor cache is accepted as current
availability. A missing uncached owner, foreign source or changed
manifest digest fails closed. Current role, rekey, history, whole
actual publication inventory, material and signed-link checks are all
unchanged. An operation-owned signer is acquired only after actual
independent verification succeeds; local preparation performs no
provider or pin/outbox writes. Existing separate verifier entry points
do not retain the optional descriptor-session evidence.

One synthetic actual loopback v4 readback + compact checkpoint capture
measured 16 manifest / 51 blob GETs separately versus 9 / 51 using
same-operation reuse, seven fewer manifest GETs (-43.75%, total GETs
67 -> 60, -10.45%). Decrypted canonical private witness and exact local
pin were byte/value identical. This is not a full lifecycle/admission
request target, performance result on live GHCR or 1,000-person scale.
The fresh restart still independently rechecks its own actual objects;
there is no cross-restart cache reuse. The v3 first-admission path also
checks the independently verified actual signer and successor.

Actual v4 partial publication (HEAD/POST/blob PUT/manifest PUT
10/8/8/1) left the exact accepted prior and exact pending bytes. A new
rooted encrypted local store and fresh loopback transport reconstructed
the prior without its retired initial data or historical route recipe.
Explicit existing-device selection and the complete persisted v4 intent
were independently reverified before exact successful retry (18/4/4/3),
then actual readback and signed/encrypted state seq2/gen3 completion.
After predecessor data and answered Join retirement, another fresh
restart revalidated current authority; an actual selected two-chunk
material read fetched 5 manifest / 15 blob GETs and matched original
plaintext digest, no provider writes during restore or cleanup.
The candidate is not the existing app's registered service, actual
native GUI or production owner discovery. No normative CDDL or live
GHCR behavior is changed.

## Routed shared candidate membership service experiment

The existing candidate service now has an explicitly selected routed
mode. The original v1, signed-own-read mode and currently shipped
application registration are unchanged. Its constructor requires the
intact expected local pin, independently known actual own card/identity
and known root/Grant access, and a bounded internal set of explicit
known Join root bindings. It verifies the signed/encrypted local
checkpoint, reconstructs actual current authority and immutable
resolver through a fresh loopback read-only transport, and projects
only that checked authority/reader pair into the existing typed
service/ScaleStatusSession. It requires actual Join review, selection
and comparison still; an incoming root provides no automatic approval.
Wrong expected pin/card/recipient/manifest or missing pending evidence
fails closed. No caller historical recipe or retained-route map is
necessary for this candidate constructor.

The existing ordered publication service independently reverifies the
exact pending bytes before mutation. In routed mode, exact actual
publication readback uses D8's same-operation descriptor check and
operation-owned signer only after verification; the new encrypted
routed checkpoint then completes the exact outbox CAS/cleanup. Existing
plain/signed paths retain their existing readback and completion.
When actual independent prior evidence is still in the old session,
already-next cleanup uses fresh actual plain readback, no publication
and no new signature. New ready sessions keep only current retained
routes and current Snapshot/Coverage, permanent owners and unanswered
known Join roots. This does not mutate old session evidence or delete
any provider object.

Important bounded recovery limitation: if a process dies after the
atomic state replacement and before pending cleanup, a fresh process
has only the new signed local envelope. Pending bytes cannot recreate
the old independently verified authority/selection proof. The new
constructor explicitly refuses this fresh already-next cleanup
condition and preserves exact pin/outbox. Existing in-process prior
proof permits actual independent retry while required old roots remain
available. A future separate local encrypted prior-witness outbox
format and retention contract is required for generalized fresh
after-replacement cleanup. No automatic previous-proof assumption,
premature GC, durable remote locator discovery, normative protocol
change or product startup/CLI/GUI registration is added. This service
constructor currently builds the existing same-person v4 review port;
the separate lower v3 routed outbox/combined verifier is tested but a
new-person application submission/recovery port is outside this slice.

Actual loopback shared-service regression: a v4 operation failed after
partial publication (HEAD/POST/blobPUT/manifestPUT 6/2/2/1), retained
the prior signed/encrypted state and exact pending, then restarted from
a fresh rooted encrypted store and compact current resolver after old
initial data retirement. Explicit actual Join comparison and existing
approval selection were rechecked; wrong nonce or altered approval,
wrong pin/card/identity or known manifest did not publish or acquire the
completion signer. Fresh exact retry (18/10/10/3) completed seq2/gen3,
and the immediate compact next session read the same live version
and original selected plaintext digest. These counts use the shared
ordered publisher, not the earlier manual loopback ordering or a
provider/scale performance comparison.

The exact surviving pending bytes were then reintroduced in the test
to simulate interrupted cleanup after the independently verified
replacement (actual child-process interruption is separately tested
at the lower store). A new rooted service handle refused without any
provider read/write, preserving exact state/pending bytes. The same
old session retained independently checked prior authority and required
old roots, explicitly reviewed again, and performed actual independent
readback with no new signer and no republish before exact cleanup.
After predecessor data and answered Join retirement, the fresh ready
service reconstructed the new current compact authority and read the
same actual two-chunk material digest without provider writes. There
is still no fresh already-next prior-witness format, real native GUI
or default product registration in this slice.

## Exact staged prior recovery wrapper and signed local v3 binding

The explicit routed administrator store now writes a distinct
canonical local pending wrapper, in the existing single atomic outbox
file under the same candidate pin lock. It contains the exact original
verified v3/v4 application pending wire, exact prior signed/encrypted
routed checkpoint wire, exact prior pin, and SHA-384 checksums covering
both byte strings. Length/format/canonical bounds are checked before
use. Existing v1/plain and signed-own-read formats are unchanged;
a bare historical routed pending file is not automatically converted,
consumed or overwritten by this mode. Stage checks the actual signed
current prior bytes, exact position and generation, and independently
verified intent before replacement. The wrapper checksums are not a
disk authentication MAC, and before replacement the user comparison
and actual independent pending verification remain required.

The next local checkpoint prepared after actual publication has a
separate version-3 local signer domain
`enbu.next.local-authority-checkpoint.v3`, signing the canonical
tuple [3, complete v2 public body, SHA-384(exact canonical staged
wrapper bytes)]. Its private encrypted payload and own-device age
recipient stay unchanged. It adds one digest to the existing one
checkpoint signature, not a second signature or new protocol
primitive. Existing v2 routed ready/prior checkpoint reads stay
valid; a v2 already-next checkpoint cannot authorize wrapper cleanup.
A normal no-outbox pin commit cannot stage a bound v3 checkpoint.
The signed digest fixes the exact original pending/old local state
representation across the atomic pin-replacement/cleanup gap.
The combined service rechecks the exact staged wrapper and local
prior before publishing, carries that digest into actual checked
readback/preparation and rechecks it atomically at completion.
An existing v3 ready checkpoint after exact cleanup merely carries
its historical signed digest; it is not new pending evidence.

A fresh already-next candidate service may now reconstruct both
actual current and embedded prior signed/encrypted local checkpoints
with the known independent own card/identity and intact expected
pin, using fresh local-only transport and exact prior/current role,
owner, roster, key, history and descriptor checks. The prior is
accepted only when the exact pending wrapper matches the signed
current digest and original prior position/generation. Actual
explicit Join comparison/selection and independently verified pending
and full actual readback are still required before cleanup. It neither
publishes another object nor acquires a new signer. A missing
required prior object, different valid signed prior/alternate wrapper,
wrong digest/signature/card/recipient/Join/selection/generation or
mixed local format fails closed and preserves the exact local files.
Retaining required old roots until pending cleanup is an explicit
local fixture/lifecycle assumption, not a remote availability or
GC guarantee. Whole valid local-state rollback remains outside the
specification's trust guarantee. No normative wire, production
registration, actual installed native GUI, live provider or discovery
behavior is changed.

In the actual synthetic two-chunk service fixture the wrapper was
4,226,169 bytes: exact pending 4,215,760 bytes, signed/encrypted prior
9,882 bytes, framing/checksums 527 bytes. The local addition is
10,409 bytes (about 0.247% of this particular much larger pending
plan). This is not an upper bound or a general storage optimization
for all pending sizes. The existing measured same-operation readback
GET 16/51 -> 9/51 and exact decrypted witness remain unchanged. No
remote availability assertion is taken from the signed wrapper.

The exact conditional state/pending bytes survive five actual
child-process interruption boundaries: before and after durable
stage, before and after atomic checkpoint replacement, and after
cleanup. Physical power loss is not simulated. Separate actual
loopback service tests simulate the exact surviving pending wrapper
after verified replacement, then construct a fresh rooted store and
independently restore both current and prior. Wrong card, recipient,
known Join, expected generation, explicit comparison or approval
selection, missing required predecessor Snapshot and obsolete bare
pending format do not publish or clean up. The fresh cleanup session
cannot prepare a newly authorized issuance. Valid alternate
same-position signed/encrypted prior, recomputed alternate wrapper,
different actual pending plan, wrong valid v3 signed digest, v2
already-next and modified digest with old signature all fail closed,
with exact separate pin/outbox bytes checked after refusal. Correct
fresh explicit review, re-selection and actual readback clean up
without another signer acquisition or any provider publication. Same
session retry remains idempotent; later fresh ready service still
reads original selected two-chunk material after predecessor
data retirement. This closes the previous experiment's fresh
already-next blocker when required actual old roots are available,
not an independent remote retention or production recovery guarantee.
