# Candidate desktop member RPC (local candidate)

Build tag enbu_next_candidate only. Separate explicit desktop port
and HandleNextCandidateMember entry point; not included in existing
Service/Server/Methods/generated bindings. CLI and installed GUI
not part of this test. Runtime constructor remains bound to one exact
accepted scope/member/record position and actual own identity.
No physical locator, provider URL, keys or pin proof passed over RPC.
No actual provider other than literal-loopback synthetic OCI fixture.

Strict JSON-RPC explicit nonnotification request with bounded 2MiB
raw envelope, exact header fields/no duplicates/trailing data. Reuse
existing strict approval envelope decoder by wrapper retaining original
16KiB limit and behavior. Parameter tuples exact arity and non-null
lists, no case-folded or duplicate arbitrary metadata object keys:
- Begin [position, selected statement IDs, edits].
- Resume [position].
- position [anchor statement hex, term decimal, sequence decimal].
- edit [kind, artifact hex or empty for create, observed version
  tuples, value tuple or null only for delete].
- observed version [commit statement hex, artifact hex].
- value [name, media type, merge enum, tags array, annotation
  pair array, canonical padded base64 data, blob boolean].
Typed enum kind=1 create/2 replace/3 delete, merge=1 opaque/2 text/
3 dotenv; no string labels used as enum. Exact lowercase fixed
hex statement 32 bytes and artifact 16 bytes. uint64 positions use
canonical decimal strings ONLY at JSON boundary, preserve 2^53±1
and max uint64, reject signs/zero/leading zeros/overflow/fraction.
Reject unpaired escaped UTF-16 surrogate rather than silently
replace metadata. Bounded local transport 1MiB decoded total
data/2MiB text/4096 items, not a protocol or product filesize limit;
larger file transfer is a separate candidate design.

Outcomes represent exact state, not unconditional success.
Completed returns typed semantic VersionID pairs only (published
member Commit, not authority-Cut/live status). PendingUnknown,
ReviewRequired, Conflict, StageUncertain include only numeric state
and coarse app error code, no versions; NoPending is not a proof of
a prior remote outcome. JSON-RPC error for malformed/unauthorized/
stale input with no operation state, fixed safe messages/typed app
error, no raw provider/path/key/payload. No secret/base64 content
returned. Resume takes no signer or new edit/selected bytes.

Actual test from reusable architecture-correct upper tagged
fixture: real admitted read-only own identity denied at entry point,
malformed input and unknown selected statement no writes/sign,
partial Begin typed pending/no versions, duplicate Begin no
additional signing, fresh store+port Resume exact current witness
with no signer acquisition, completed exact signed versions, empty
NoPending, actual selected replace/delete via public typed IDs.
Default methods absence asserted, no job/runner changes. Unit cases
for fixed ID sizes, lowercase/canonical base64, exact decimal 2^53±
and max uint64, nested nullable/arity/escaped-surrogate/duplicate
envelope and malformed raw JSON, byte budget and annotation duplicate.
Final focused race desktop1.125s, RPC1.088s, upper8.847s, lint0,
vet and archlint; actual fresh Resume GET23 manifests/58 blobs
with no signer acquisition, second selected replace/delete GET43/112
own two signatures. Prior typed app and existing v1 / signed
approval RPC tests rerun. No claim of real installed GUI,
production CLI/default,
live GHCR, remote discovery, production power-loss durability.
