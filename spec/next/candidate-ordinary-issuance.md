# Experimental local ordinary scale issuance v5

Not normative protocol or production registration. Current exact ordinary
proof-only Cut is separate. Old v1/2/3/4 local wire byte-for-byte preserved;
existing routed/signed storage mode deliberately rejects this new operation
until a later independently verified checkpoint integration.

- Local section Kind = enbu.next.scale-ordinary-issuance.candidate, Version 5.
  CBOR [prior existing body-array, ordinary-selection digest]; maintain the
  exact existing outer SHA384 checksum framing (local corruption detection,
  NOT a MAC or new normative protocol hash). Distinct typed ordinary digest
  and domain enbu.next.scale-ordinary.selection.v1, canonical CBOR
  [domain, exact prior CandidatePinValue, sorted exact Commit locators].
  Digest local SHA384. Locator includes all five exact typed fields: Placement, Role, owner
  StatementID + envelope ObjectID, role-derived Root ID, Manifest ID; reject duplicate StatementID
  (even different valid envelope), wrong kind/root, empty, out of replay
  budget before allocation. Sort by StatementID bytes (input enumeration
  order immaterial). Bound canonical selection bytes separately: 4096 locators and
  1 MiB explicit local resource cap: no global protocol change.
  No secret name, keys or decrypted payload stored in the selection digest.
- Decode dispatch by exact kind/version/shape: legacy unwrapped v1-3 and
  wrapped v4 unchanged, v5 wrapped with distinct nonzero typed digest.
  No auto migration, wrong/mixed kind/version/shape/zero digest rejects.
  v5 exactly one Anchor-control object and one Coverage, exact three roots.
  Decode is only syntax/checksum/root reconstruction, not authorization.
- Add distinct ordinary selection field to opaque CandidatePinReceipt and
  CandidateIssuance. Published exact ordinary readback computes it from
  actual selected roots and prior, not caller boolean. Matching proof
  conditions require v5 exact ordinary digest and r.scale, and existing
  v1-4 must reject nonzero ordinary proof field, preventing mode crossover.
  CandidatePinReceipt.valid also restricts ordinary field to scale successor.
  Existing device selection separate and v5 requires it zero.
- Prepare/resume needs actual accepted prior scale authority, original
  selected locators, exact prior owner routes, retained hints and pending
  wire. Preflight bounds, compare exact selection (now order-insensitive),
  verify exact prior state and all three pending root objects (one control
  Anchor only), reuse candidateScalePendingAuditReader's strict read/owner
  proof and ensure seen inventory exactly matches. Compute Cut semantics
  through existing independent ordinary author verification path; proof
  rejects subset, duplicate, changed envelope/root, wrong mode, tampered
  selection, pending/missing, signed wrong horizon, stale prior, extra
  unconsumed object. Never treat checksum as authority.
- Own local nextissuancelocal Service BeginScaleOrdinary / ResumeScaleOrdinary
  with explicit typed context; exact before-write reverify and independent
  published OCI readback, same existing outbox/CAS/cleanup mechanics. No
  signed/routed checkpoint/default/CLI/GUI activation; deny unsupported
  modes before event stage, no role switching. Fresh store and prior receipt
  independently reconstructed from actual genesis + first membership Cut.
  Before publish fault (actual local interrupted partial upload), retry wrong
  set/mode/duplicate refuses, exact reordered set resumes without signer,
  validated pin sequence advances once, pending removed only after exact
  readback; post-replace crash/restart test if existing generic shell supports
  it without new trust contract.
- Scope evidence only loopback synthetic local HTTP/OCI, existing actual
  ordinary scope (opaque direct, no sole old tombstone, no Previous/import,
  no rekey/recovery, horizon fixed), no source-owner discovery or GHCR writes.
  Keep test/request counts and exact gate results separate.


## Actual local evidence

V5 pending wire for two synthetic small direct opaque creations: 7994
bytes. Actual local partial publication retains exact staged bytes and
prior pin. Store close/reopen and independent actual genesis + previous
membership replay reconstruct the prior authority. Wrong subset,
duplicate, different signed envelope/manifest selection, stale local
generation, wrong mode, and invalid signed horizon fail without
publication. Exact same selected set in reverse order resumes without
signer: independent fresh readback + publication GET 17 manifests/60
blobs; HEAD9/POST3/blob PUT3/manifest PUT3. Pin advances exactly once to
sequence2/local generation3, outbox deleted only after verification.
Reissuing the same prepared bytes after a lost response is read-only
actual readback. Recipient material and history exact as in preceding
ordinary Cut. A correctly encoded syntactic v3 wrapper of the very same
three roots cannot match the actual ordinary receipt.

Separate fixture-only fault after the actual pin CAS but before outbox
cleanup leaves the exact advanced pin and exact pending wire. Close/reopen
with independent prior proof, wrong selection/stale generation refused;
correct actual readback GET17/60 and **zero remote writes**, same local
generation3 and exact pending cleanup. The injected hook is not an OS
process-death experiment or a power-loss durability promise. Existing
signed and routed mode low-level Stage/Commit/Complete explicitly refuse
the new ordinary v5 mode before any local write; current v1–4 wire formats
and existing v4 paths remain unchanged. Their actual partial/retry
regressions also passed. Distinct manually assembled CBOR body/envelope
vectors verify exact v1–4 and v5 bytes; recomputed corruption checksum
with nonzero altered digest can be decoded but cannot authorize original
intent. The SHA384 digest and checksum are local format only; normative
next protocol object IDs and crypto remain SHA256-based.

Focused exact post-refactor race: 10 selected tests PASS, 26.239s;
existing targeted lint 0 issues. Full normal/race/upper/static results
recorded for exact final tree before any candidate publication. All
counts are separate local loopback synthetic operations and not hosted
GHCR, full lifecycle 32 requests, production scale or latency. No actual
CLI/GUI registration, signed/routed ordinary support, direct writer
authoring, retention/GC, recovery/cold bootstrap or late import.
