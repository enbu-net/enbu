# Candidate fixture actual local OCI publication and fresh readback

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This experiment uses the existing synthetic exact root/binding format,
not normative storage layout. A separate imperative shell permits only
explicit literal-loopback HEAD/POST/PUT for two fixture repositories:
immutable digest-addressed blob upload and manifest PUT. It never
accesses live GHCR, user data, tag/list/discovery, deletion, credentials
or redirects. Pure nexttrust independently verifies the bundle's
canonical descriptor-index SHA-256, root/owner/placement, and exact
layer SHA-256/size and protocol SHA-384 before shell I/O. The strict
httptest registry validates uploaded content digest and size and every
referenced same-repository blob before accepting a manifest. A fresh
separate read-only source subsequently verifies the actual admission
sequence; no publication cache is reused by the reader.

Two publication modes compare checking every referenced blob with
caching only successfully uploaded same-repository descriptor digests
within a single synthetic publishing operation. A HEAD hit of an
unverified preexisting blob is not added to the upload cache. Separate
publisher calls never assume earlier operation cache, and a manifest
with an absent referenced blob rejects rather than obtaining a
success result. A local mock intentionally dropping an uploaded blob
causes publication rejection. Independently corrupted retained blob
bytes fail fresh readback. These are local mock behaviors, not provider
retention or production lifecycle guarantees.

## Measured HTTP requests and bytes

Six actual admissions, using real OCI blob POST+monolithic PUT and
immutable manifest PUT, then independent actual reader readback:

| publication strategy | HEAD | POST | blob PUT | manifest PUT | fresh verified manifest/blob GET |
|---|---:|---:|---:|---:|---:|
| every referenced blob checked | 193 | 117 | 117 | 24 | 29 / 198 |
| same-operation uploaded-descriptor cache | 117 | 117 | 117 | 24 | 29 / 198 |

Both upload 212,976 blob bytes and 68,111 manifest bytes in that run.
Exact byte sizes and selected negative seat lookup path may vary a
little with freshly generated credentials; the count tests enforce
the actual bounded operation relationship.

60 actual additions from two to 62 persons, fixed depth three, 64-seat
and roster pages, all members/keys instantiated, local registry:

| publication strategy | HEAD | POST | blob PUT | manifest PUT | fresh verified manifest/blob GET |
|---|---:|---:|---:|---:|---:|
| one operation with uploaded-descriptor cache | 927 | 927 | 927 | 186 | 245 / 1,814 |
| fresh operation per admission (same registry, no old cache) | 3,745 | 927 | 927 | 186 | 245 / 1,814 |

Both upload 2,109,731 blob bytes and 1,190,366 manifest bytes in this
run. Each admission's three roots (excluding initial ordinary Commit)
introduce 15 new blob IDs: in the single-operation cache experiment
15 HEAD, 15 POST, 15 blob PUT, 3 manifest PUT = 48 sequential
publication requests. In fresh-per-admission mode, exact HEAD rises
from 24 to 99, uploads remain 15, and publication requests rise from
57 to 132. Per-admission uploaded blob bytes grow 24,488→41,493 and
manifest bytes 8,476→30,529, because the flat root enumerates the
current control objects, and changed pages contain more members.
The supplied fixture has synthetic local content-addressed behavior;
stable new objects do not imply stable total bytes or fresh HEAD work.
These are synchronous HTTP calls over loopback (not real distributed
latency); the full read+write lifecycle is **not** the old main branch's
32-request gate, nor the same workload/contract.

## Provider contract / layout implications (official public read only)

OCI distribution permits a registry to reject a manifest that names
absent referenced content; that rejection is optional, not a portable
proof of all transitive references. OCI image indexes and descriptors
provide content references and digest/size validation, not lifetime
guarantees. GitHub package docs document version deletion and access
requirements but do not guarantee a surviving root retains shared blob
bytes after another version is deleted. The #932 README itself leaves
that measurement open and says to copy the kept chunks into a new
Snapshot if necessary. No live provider test/write was done.

- [OCI Distribution Spec](https://specs.opencontainers.org/distribution-spec/)
- [OCI Image Index Spec](https://specs.opencontainers.org/image-spec/image-index/?v=v1.1.1)
- [OCI Descriptor Spec](https://specs.opencontainers.org/image-spec/descriptor/?v=v1.1.1)
- [GitHub Container Registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry)
- [GitHub deletion and restoration docs](https://docs.github.com/en/packages/learn-github-packages/deleting-and-restoring-a-package)

A paged layout needs a separate candidate root commitment, exact
selected-page descriptor binding and verified survivor readback,
rather than silently changing the current flat fixture index or
assuming that root deletion is safe. No retirement was performed here.
