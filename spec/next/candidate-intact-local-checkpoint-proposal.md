# Candidate exact checkpoint reopen from intact local state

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
