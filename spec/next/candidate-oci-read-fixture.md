# Candidate fixture local OCI read adapter

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The existing fixture locator remains an immutable *logical* root
(role, placement, exact statement/object owner, synthetic root SHA-384)
with its canonical fixture descriptor-index SHA-256. The local OCI
binding has a **separate** exact OCI manifest SHA-256, plus control/data
repository selected by the checked placement. Neither digest is a GHCR
package-version identifier. No tag resolution, repository-wide object
search, missing-root fallbacks, registry mutation or production config.

The OCI candidate manifest is an ordinary OCI image manifest with empty
config descriptor and synthetic-only annotations that bind the exact
logical root, owner, placement and role. Each layer descriptor records
one existing object SHA-384 and separately its OCI SHA-256 and byte
length. The verifier reads the exact OCI manifest by digest, checks its
SHA-256, length, type, schema and root annotations, then reconstructs the
existing fixture canonical descriptor index sorted by SHA-384 and
checks the fixture descriptor-index digest. Duplicate names/object IDs,
invalid hashes, unknown structural forms, mismatched root metadata and
over-budget inputs reject. Then read the exact descriptor blob from the
same repository, check declared length, actual descriptor SHA-256 and
actual protocol SHA-384. Valid content in a different root cannot
replace a missing reference or establish ownership.

The pure nexttrust package verifies the candidate shape/digests and
creates a per-run reader from raw descriptor+byte transport responses;
it never imports net/http or ORAS. The separate nextfixtureoci imperative
shell uses the repository's existing ORAS client library for manifest/blob
reads, configured only for explicit loopback host and two fixture
repositories, no ambient credentials, proxy, redirect, retry or
HTTP write capability. A synthetic httptest registry is preseeded
in memory from the exact existing objects/manifest bindings; no live
GHCR or external network. The immutable adapter starts a fresh operation
session for each replay; verified manifest indexes may be cached only
in that session. A later operation must re-fetch its manifests; no
persistent ownership/access/cache/grant inference.

Start with 3 roles and a signed successor fixture, count actual HTTP
methods/paths by kind/read. Exercise exact positive parity, duplicate
descriptor/object hash/placement/manifests, cancellation/missing/oversize,
wrong blob digest/length and wrong protocol object identity. A blob
present in another root is not a root-local descriptor. Reject redirects.
After that small fixture passes, repeat with the already-generated
1,000-device synthetic objects. This measures actual fixture backend
GET counts, not remote registry latency, GHCR support, write,
admission-performance or retention guarantees.

## Actual operation evidence

The initial one-person signed fixture, including two applied/current
changes plus one independent concurrent change, one pending multi-edit,
and a checked successor's Coverage/Snapshot, produces the same audit
digest through in-memory and local OCI readers. One operation performs
11 exact manifest GETs and 24 exact blob GETs. A second operation
using the same adapter repeats these counts (no durable manifest
cache). No HEAD, tag, listing, write, redirect or other request occurs.

The complete 1,000-device one-device-per-person synthetic fixture uses
both exact readers and produces the same digest; the OCI reader performs
6 manifest GETs and 49 blob GETs. There are 16 initial bootstrap roster
pages, 2 ordinary role pages, 1 exact path index, 2 selected path pages,
10 selected tree objects (excluding the common root), and 5 actual
reader HPKE opens. Two writer commits apply. These counts cover fixture
read/replay/bootstrap, **not** 1,000 sequential admissions or production
scaling, and the fixture root manifest contains the complete introduced
objects rather than a validated production OCI manifest pagination scheme.

Negative evidence includes a deliberately false SHA-384 object name with
a fully consistent OCI manifest, descriptor SHA-256, byte length and
synthetic descriptor index. Exactly one manifest and one blob GET succeed,
then protocol SHA-384 rejects. Other failures cover duplicate JSON keys,
duplicate descriptor, wrong root annotations, wrong manifest and blob
bytes, mismatched descriptor length, wrong placement, cross-root object
lookup, canceled reads, oversize before blob requests, and redirects.
