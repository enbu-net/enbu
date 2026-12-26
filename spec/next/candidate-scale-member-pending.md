# Separate signed local member pending intent (isolated actual candidate)

Local candidate only, independent from the authority v1–5 issuance or
pin namespace. The member's existing composite signer signs the
already prepared, independently verified exact immutable Commit once
(for its actual protocol envelope), then one additional local intent
signature before staging. Compact domain-separated transcript under
the existing Sign/Verify API:
`enbu.next.local-member-pending.v1 || 0x00 || canonical CBOR([1,
SHA384(canonical body bytes)])`. Both current composite signing
algorithms have their existing fixed signature size (ML-DSA-87+64),
reserved before signing. No new cryptographic primitive. Canonical
CBOR body has version/known exact prior position, own DeviceID,
path mode, exact Root/Grant/Anchor/Snapshot physical locators,
owner chain sorted by verified sequence, exact selected root set
sorted by unique StatementID, exact immutable Commit physical
locator and its ciphertext objects. No plaintext names/data/keys,
clear artifact IDs, private signer or other member data. Protocol
wire SHA256 unchanged; SHA384 is only local transcript binding.
This separate bounded local format (64MiB and ≤4096 objects, retaining
existing candidate chain bound) is not a normative format or proof
of trusted monotonic storage. Current fixture author may permit a
larger local object count, pending format rejects that explicitly.

On recovery, raw disk bytes are an observation only. Strict canonical
parse and exact physical context equality, actual current known
public scope witness and own recipient/card/role, independently
verify the original local composite signature, reconstruct edit IDs
from actual decrypted signed Changes, and recheck all selected
whole-root replay/base/material and pending descriptor inventory.
No new signer, no prior clear artifact IDs, no autoapproval or late
import at a newly accepted position. A stale/current role mismatch,
unknown/missing source proof, malformed/corrupt envelope or wrong
physical locator fails without overwriting the exact pending bytes.
An independently observed actual published root plus digest of the
same signed pending frame is the separate opaque cleanup proof;
no authority/own pin movement, no provider durability or newest
claim. Unknown response does not authorize cleanup.

Root-relative dedicated regular pending basename + fixed lock,
mode0600, bounded bytes, exact idempotent stage, different staged
intent conflict, atomic temp+rename/readback and exact CAS under
same cooperating lock before cleanup. Directory sync best effort as
existing fsutil; intact local state and cooperating processes only,
whole valid local state rollback and power-loss guarantee excluded.
No app default registration or live provider.

Actual fixture: existing local synthetic writer own
promotion, signed ciphertext pending verified transcript independently,
read after close/reopen, exact no-sign recovery, wrong signed physical
Grant (correct signature), corrupt/extra bytes, stale known position,
different valid pending conflict, unknown actual partial publication
retains exact bytes, exact retry/readback and independently verified
completion. Four real child-process deaths at actual stage before/after
atomic replace and cleanup before/after remove exercise filesystem
mechanics on separately parent-verified signed fixture bytes; child
raw hook exists only under fixture build tag, no assertion of the
child independently authorizing the remote operation. Parent actual
recovery still independently verifies current member signature/proof.
Fresh process normative cold public-witness discovery remains
unimplemented; test reopens local store and reconstructs signed
intent against independently checked in-process scope witness.

Focused actual fixture: canonical encrypted member pending frame
22,199 bytes (two actual previously published current selected-root
locators, reverse input digest order canonicalized, one replacement
and one new blob). The independent transcript and wrong-domain tests
pass for both existing ML-DSA-87 composite suites; actual admitted
own-software-member recovery uses the existing software identity,
not hardware latency or a P-256 restart claim. A correctly own-signed
canonical alternate frame omitting the actual observed-base source
is refused despite the globally available original Commit, and a
correctly own-signed changed physical Grant locator is refused.
One protocol signature and one local pending intent signature for
each fresh prepared intent; no new signer on reopen, unknown partial
retry, or independent completion. Wrong/corrupt/trailing bytes and
stale accepted position leave exactly original file, alternate valid
signed pending conflicts. The child process exits at all four
filesystem boundaries (before/after rooted atomic stage and remove)
with signed parent fixture bytes; fresh member proof recovery,
actual partial publication/identical retry and normal opaque
completion separately verified. Rooted store tests cover regular
file/symlink isolation, exact stage/cleanup compare and replaced
lock. The new isolated imperative shell has only explicit
artifact/nexttrust/clock/fsutil graph dependencies. Authority pin,
v1–5 authority outbox, remote default and app untouched.
