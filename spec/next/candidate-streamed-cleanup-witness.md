# Candidate rooted cleanup-witness marker (no Pack deletion)

Explicit local marker-only prerequisite for future crash-safe cleanup.
No actual Pack deletion, automatic cleanup, service completion/default
activation, authority pin, live provider or current protocol wire changes.
Existing StreamedService deliberately remains review/blocked while this
marker exists. Future deletion requires separate reviewed implementation.

## Exact same-lock handoff

- Dedicated fixed basename next-candidate-stream-member-cleanup.cbor
  holds the **same original canonical signed compact intent bytes**.
  It is an untrusted witness, not a persisted completion proof, new
  authority receipt or permission to delete data.
- The public MarkCompletionWitness accepts explicit typed read-only
  transport, independently established prior accepted own access and
  bounded inputs. It runs actual fresh remote-only completion inside the
  same rooted session/lock; no cached opaque completion proof or arbitrary
  caller-provided verifier callback accepted. Only the private mechanical
  fixture hook accepts parent-supplied exact witness bytes/descriptors.
- Actual current regular source identity/hash/size and exact intent
  comparison after proof, all required local ciphertext Packs exact
  identity/size checked (conservative intact initial state), exact source
  re-read and marker absent, stable lock checked immediately before the
  single `os.Root.Rename` to the fixed marker basename. No copying or
  temporary duplicate, no overwrite or arbitrary path within cooperative
  lock model. Source inode identity, bytes and old pending absence
  checked after rename; required Packs re-read and retained. Best-effort
  directory sync like existing rooted writer. An error after rename never
  claims absence or reverses state. No arbitrary noncooperating OS race,
  full-state rollback or power-loss guarantee.
- Marker counts under same local MaxIntentBytes and aggregate storage
  cap. Mixed pending+marker, nonregular/symlink, oversize, wrong identity
  or missing proof fail closed. Marker makes ordinary ReadIntent and
  new Pack/pending operations fail review/conflict, including immediately
  before their atomic writes and even delete-only service Begin.
  Separate ReadCleanupWitness returns only bounded untrusted raw bytes.
  Existing marker requires a genuinely fresh same remote proof for
  idempotent handoff, same file identity (no rewrite).
- Scope limitation: proof needs exact original accepted prior context.
  If accepted Anchor advances/rekeys, fresh current scope can refuse
  stale intent; marker remains review. Future explicit current coverage/
  original Commit and lifetime semantics must resolve this without
  inferring current permission from historical role. No stale proof
  bypass or arbitrary deletion.

## Actual synthetic local fixture

Actual independently promoted member service publishes genuine two-create
streamed stage, three encrypted Material Packs; marker operation performs
fresh genuine remote-only verification under rooted lock, measured full
GET6 manifests/20 blobs, exact same-file rename and all three ciphertext
Packs byte-identical. Zero new signer, HEAD/POST/PUT or authority pin change.
Actual valid different published root substituted by read transport fails,
stale accepted scope never reaches prospective root, actual remote missing/
corrupt Material and cancellation after final prospective blob response
refuse marker before rename. No callback can supply cached or other proof.

Fresh store sees marker, existing service Resume and delete-only Begin
report review and cannot sign/write; explicit fresh remote recheck same
marker is idempotent same inode. Genuine original signed intent and
encrypted Pack bytes supplied to mechanical fixture child exits at before/
after atomic marker rename; fresh store sees exact old pending or exact
same-file marker, all Packs unchanged. Fresh real remote verification
after death and explicit handoff, no signer/remote write (child is storage
mechanics only, not author proof or power-loss evidence).

Mechanical tests for target already exists before rename (no overwrite),
source file or lock replacement, missing required local Pack, injected
post-rename error with exact marker retained, mixed state, wrong marker
bytes, ordinary Pack/pending pre-rename marker conflict, symlink where OS
allows, marker per-file/aggregate cap, rooted original directory move
(replacement pathname untouched or OS refuses open-directory move).
No Pack deletion or unrelated orphan cleanup in implementation.

These are actual Linux local synthetic fixture boundaries; measured HTTP
counts are not model RTT, real GHCR behavior, production scaling or
installed Windows/macOS/native GUI proof. Cross-platform vet not repeated.
