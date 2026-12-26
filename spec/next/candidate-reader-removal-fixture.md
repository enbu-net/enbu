# Candidate same-term reader removal and bounded re-encryption

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This isolated fixture follows the #932 Cut rules: removal immediately
changes the scope data key/generation; current material may retain its
old DEK in the removal Snapshot, and a following cut replaces that
material representation (new DEK and chunks) without changing its
plaintext identity. Already obtained old plaintext/keys cannot be
taken back. We make no deletion/erasure claim.

The test uses actual generated synthetic identities, signed genesis,
emergency initial Grant and first Anchor, a signed old material
Commit, a signed same-term removal Anchor and Snapshot/Coverage,
a new signed ordinary Commit after removal, and a signed successor
re-encryption Anchor. It independently opens the original key tree
and committed material as the removed and continuing readers. The
removed reader's original rights/card/leaf are checked, not supplied
as an authorization boolean.

The removal transition checks consecutive signed links, generation
1→2, fresh root secret and scope key, changed roster page/key and all
page wraps, exactly one removed single-device person with all other
members unchanged, and exact new signed seat lookup denial. Seat
and UI permission checks alone are not a cryptographic guarantee:
for this bounded **depth-one** fixture, the previously verified old
leaf secret is independently reopened and tried against every new
root HPKE seal. Every reachable direct leaf is checked against the
old public key and removed identity, including actual attempts to
open its age wraps rather than trusting their device labels. A
signed fixture that keeps an old removed leaf in the tree despite
the roster/seat removal rejects with an explicit old-leaf error.

Continuing scope decrypts both actual signed new Snapshots and
the new ordinary Changes pack. The removed reader's old key fails
them. First removal cut exactly retains the old value/DEK/chunk;
the continuing reader verifies the full retained bytes from that
Snapshot root. Next unchanged-generation cut covers the exact new
ordinary Commit and replaces only the original live version's
material representation with a distinct DEK and distinct chunk.
Both old and new full material SHA384 are checked against the same
17-byte binary bytes; the removed reader's previously obtained
old DEK fails the actual checked new material ciphertext. Only
this one existing single-chunk material and one fresh ordinary
Commit are supported. Material limits are cumulative for the three
full reads and additional old-key chunk check.

Positive local OCI read-only fixture previously used 12 exact manifest
GETs and 69–71 blob GETs; these are complete verification fixture counts,
not production per-operation or GHCR admission performance.
Negative fixtures cover retained removed person, reused root secret,
reused DEK, reused chunk, mismatching actual new plaintext digest,
and old-leaf still receiving the root even after seat removal;
cumulative request/chunk budget rejection also checked.

No general multi-reader or deep-tree revocation, partial asynchronous
re-encryption progress, repeated removals, machine accounts, imports,
cross-term handover, durable pin, retirement, or production storage
activation follows. The candidate-format crypto remains proposed.
