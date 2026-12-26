# Candidate fixture selected material verification

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This is an isolated read-only test lane under the nonnormative XChaCha
candidate format, not a product read or migration. Routine authenticated
replay validates the signed/decrypted material descriptors and their
shape; it never reads chunk payloads unless a specific live version is
requested. It does not claim that unrequested file material is readable
or has a validated plaintext digest.

The selected material is taken from the actual checked live replay
result, not a caller-supplied descriptor, key or locator. If the version
was already in the base Snapshot, its exact checked Snapshot root owns
the read. A newly introduced version uses the exact authenticated
Commit representation chosen by the replay worklist, never another
root containing the same object. The caller may explicitly select the
exact successor Snapshot root only after the fixture's signed
successor and full canonical Snapshot/Coverage comparison passed.
Tombstones and pending/nonlive versions cannot be read; no root search
or fallback, deletion, retirement, pin update or production storage
availability conclusion is implied.

For a nonempty blob, the validated size/chunk count and ordered object
IDs are retained exactly. The read uses the actual version DEK and
expected Pack scope/content type, verifies each exact referenced object
and OCI descriptor before decrypting with the candidate XChaCha role
key, and checks exactly 4MiB of plaintext except the final size. A
range must have positive length and fit the full size using checked
arithmetic; full mode requires zero offset/length arguments and
streams the entire ordered plaintext through SHA-384, comparing the
declared size and digest before returning a full verification result.
A range hashes only the requested bytes from its authenticated chunks;
the returned mode remains range even if its bytes span the entire
file, and it makes no claim about the declared full digest. Empty
inline material can be verified in full without storage I/O.
The fixture returns verification lengths/digest, not decrypted file
contents or keys. Chunks are bounded to 4MiB plus a small local envelope
budget; checked aggregate requested chunks/fetched bytes are charged
before reads, with no cumulative history limit. Each repeated digest
is a legitimate ordered occurrence, counted and hashed again.

## Actual synthetic verification

A synthetic binary value consists of a real encrypted 4MiB chunk twice
and a 17-byte tail (8MiB+17B total). The full read verifies the declared
SHA-384 from three chunk occurrences; a 5-byte range crossing the
4MiB boundary verifies just those 5 bytes after authenticating two
full chunk occurrences. Actual local OCI adds five exact blob GETs
for the two requests, and zero material GETs in routine metadata replay.
A missing introducing chunk fails even if the same object is present
in another root. An explicitly chosen checked successor Snapshot root
can verify the retained chunk. Wrong DEK, last size, scope, full-file
digest, nonlive version and aggregate budgets reject. A correct range
still verifies when the declared full-file digest is intentionally
different, because the full file was not authenticated by that range.

No production AEAD adoption, remote registry, write, retention, actual
shared-root deletion, range availability under removal, or admission
performance claim is made here.
