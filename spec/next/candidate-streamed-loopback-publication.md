# Candidate streamed member immutable loopback publication

This is a separate local-only candidate transport slice. It is not a service,
product provider, new wire contract or default route. It uses the existing
literal-loopback HTTP restriction (no external host/DNS, credentials,
redirects, tags, lists or deletes). No authority pin, outbox completion,
pending deletion, cleanup or installed GUI/CLI integration.

## Verification boundary

- The actual rooted local stream session supplies a read-only stage
  capability. The interface is untrusted, not a persistence or identity
  assertion. Its exact signed intent is bounded and independently copied;
  original selection comes only from authenticated intent. No signer,
  caller edits or caller-selected root overrides are accepted. Fresh
  accepted member context, signed Commit/Changes, old selected bases,
  actual complete Material, exact physical root and version order are
  verified via the existing signerless recovery before any HEAD/POST/PUT.
- The new detached descriptor-only shape reuses the verified canonical
  OCI physical encoding: fixed config, signed record + encrypted Changes
  prefix, ordered unique Material ObjectID + descriptors and immutable
  manifest. No DEK, plaintext, material ciphertext aggregate, authority
  receipt or trusted availability assertion. Explicit total publication
  bound is checked before writes against all unique physical blob sizes
  including config, prefix and manifest regardless of dedup/HEAD. The
  prospective root is not accepted in the prior root map.
- The original pending bytes must still match before first write, before
  manifest PUT and after independent readback. Actual Material Pack bytes
  are fetched one bounded physical descriptor at a time and independently
  snapshotted; exact digest/size is checked by existing blob primitive
  before HEAD/POST/PUT. No aggregate whole-material publication buffer
  (one Pack plus bounded defensive copy per individual upload, not a
  measured full runtime RSS claim). Existing HEAD is not trust proof.
- Only exact manifest not-found permits same immutable root publication;
  corrupt/unknown manifest response does not. Existing exact manifest
  must still pass complete fresh readback with no repair writes if any
  object is missing/corrupt. Explicit 404 on a formerly seen root also
  permits retry of exact signed immutable bytes, since no trusted
  historical publication receipt is retained by this slice.
- Independent fresh remote-only verification checks actual exact manifest,
  fixed config blob, signed record and encrypted Changes, exact unique
  ownership/descriptor and all actual Material reads; it runs actual
  signerless authenticated recovery against a fresh prior read operation
  and confirms exact root/versions. No local spool fallback. Verified
  manifest descriptors cached only in that one actual remote readback.
- Outcomes are Published, AlreadyPublished or Unknown. Partial, uncertain
  or unverifiable remote result never counts as success; exact signed
  pending stays intact. Actual fresh local session/publisher retry
  rechecks again, no new signer. No global newest, discovery, real GHCR
  retention or power-loss/durable completion guarantees.

## Actual synthetic local fixture

An independently promoted member publishes a mixed replace/delete/create
with three Material Packs (>4 MiB binary), previously existing selected
root and exact physical manifest compared to the independent buffered
fixture oracle. Both original stage and fresh retries use real rooted
local storage and loopback OCI. The oracle alone aggregates material for
equivalence; the publication path does not.

- Late untrusted aliased intent mutation refuses before any write;
  later Pack mutation after successful preflight refuses invalid object
  and manifest write, leaving exact pending. Wrong accepted position,
  own identity/role, supplied selection override, candidate root included
  in prior bindings, aggregate and per-blob budgets, actual local missing
  or damaged Pack all fail before publication.
- Dropped blob makes first publication Unknown. Fresh exact mixed retry:
  GET14 manifests / 42 blobs, HEAD6, POST1, blob PUT1, manifest PUT1; actual
  exact opened root verified. Existing exact retry GET14/42, zero
  HEAD/POST/PUT and signer. These are full local step HTTP counts,
  not model RTT, a real GHCR benchmark, or a general scaling claim.
- Present manifest with missing/corrupt Material, config, record or
  Changes fails Unknown with zero repair; corrupt exact manifest also
  Unknown. Explicit absent exact manifest permits same root PUT
  (all existing blob bytes are freshly checked in readback).
- Separate actual second signed stage with new selected roots: server
  accepts exact manifest then returns failure (not simulated power loss).
  Fresh exact retry GET16/40, zero HEAD/POST/PUT and signer. No authority
  pin changes or pending removal for either publication.

Only local Linux synthetic fixture evidence; no real Windows/macOS
installation or native GUI verification, no cross-platform vet repeated.
