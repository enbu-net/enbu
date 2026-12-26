# Historical control route observation (test-only known chain)

The current protocol draft retains Root, Grant, Anchor records and
roster/seat/tree/path packs/device cards forever, for historical authorization
(README Retention). It also specifies digest + placement lookup, rather than
requiring a historical physical owner locator. Our isolated candidate
currently adds an exact immutable OCI owner descriptor check. Current-map
compaction therefore cannot itself reconstitute old role evidence: the
latest retained hints are not the complete old context.

This test-only experiment separates the archive lookup problem. An opaque,
in-process witness binds to the exact already verified same-term authority
receipt and exact source object. It independently rereads every known
permanent owner manifest and exact signed Anchor, checks current chain,
owner locator, role/placement, descriptor commitments and actual record
bytes. Entries are bounded. It does not fetch every other blob in those
manifests, so it is not evidence of all-object current availability.
A selected historical control read uses the exact owning manifest and
fresh verified object bytes, never a global/list search or a cached
verified-byte result. The requested Anchor's own record is read from its
own root. The earliest exact manifest containing an object is a
deterministic candidate transport rule: duplicate same digest and exact
size across increasing owner positions can share that immutable content,
but conflicting size, same-owner duplicate, future-only owner, unknown
target or over-budget entry is refused. No fallback to later owners on
failure. This is not a normative duplicate-introduction policy or
production archive directory.

The witness has no persistent/decoded representation, stores no raw keys
or names, grants no right or issuer authority, and is valid only for this
exact in-process known receipt/source; wrong source, stale/mixed receipt,
wrong target or identity fails closed. No claim of discovering newest
Anchors, cold restart/discovery, cross-term recovery, or handling an
arbitrary historical source. The candidate existing bounded history still
applies, not a product bound. No route/retention changes, data deletion,
approval, import, or pin changes.

Actual loopback experiment: eight actual successive single-device reader
admissions, each independently published and verified by the existing
public fixture service, with the older retained hint maps omitted. Nine
known permanent owners' archive audit uses 11 manifest/13 blob GETs.
Rebuilding that same witness while old seq3 Snapshot and Coverage roots
*and their pack blobs* are deliberately unavailable in the local fixture
uses the same 11/13. The authority's older verified writer role uses
5/14 GETs and the reader admitted at seq1's older reader-only role uses
6/20. These are actual selected control reads and use only the managing
device's existing authority identity, not the member's private key.
Future device, missing selected old card/owning manifest, corrupted
owner manifest and insufficient directory budget fail; restoring exact
bytes restores the role. No additional publication writes or durable
pin/outbox changes, current status remains exact.

## Historical writer continuity observation

The spec's late-import rule requires the signer *and named original author*
to be writers without a break since the source Anchor. The isolated
observation explicitly checks the roles in every exact Anchor of the
bounded same-term known chain from source to pinned current. Each position
requires an active authenticated writer and unchanged approval/person
identity; any changed approval/person is classified review, not silently
approved. An authenticated reader-only role is insufficient. Missing
historical evidence or invalid lookup is Unknown, not removal proof and
not continuity. The supplied device pair is not bound to a signed source
Commit at this stage.

For the actual writer authority (same signer/original identity) at seq3..8,
all six positions were independently read, 33 manifest/89 blob GETs,
and the known-chain role observation completed. A reader named as original
author fails at seq3; a future-only author is Unknown. When intermediate
seq5's actual permanent manifest is unavailable, both endpoint writer
reads still succeed but the continuity observation remains Unknown after
only two complete positions. No inferred uninterrupted status from the
endpoints. This is intentionally linear explicit authorization-history
audit, not ordinary reader performance or an optimized late import path.

No source Commit or its Origin, coverage status, horizon or base version
resolution is verified here; an actual auto-import also needs all of them,
including the correct latest authority discovery/pin, real source
signature and original author, and the spec's unknown/behind-horizon
review rules. No claim about true app/GHCR storage retention.
