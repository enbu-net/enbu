# Paged OCI root candidate (separate from flat fixture contract)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The existing flat candidate fixture locator's manifest field remains a
SHA-256 of its canonical flat descriptor list. It is not reinterpreted
as an OCI index digest or a Merkle root. The proposed paged binding
provides a separate expected OCI image-index digest and separate
SHA-256 canonical routing commitment, with the existing logical
root/owner/role/placement carried explicitly. A publisher checks the
original flat descriptor-index digest before encoding synthetic input
into the new candidate. A reader of the new paged format checks the
new routing commitment; it does **not** claim it recomputed the flat
index from unrequested pages. A distinct format/layout choice is
required for production protocol compatibility.

Both variants use standard OCI image index pointing to immutable image
manifests where supported. A child page has a separate canonical
descriptor-list SHA-384, and its OCI manifest descriptor SHA-256 and
size are bound by the verified root index. An exact selected object
must match that page's canonical descriptor commitment, descriptor
SHA-256/length and protocol SHA-384. No global blob search or alternate
root fallback.

* Digest prefix grouping: fixed high nibble of protocol SHA-384 (16
  independent possible page slots), group IDs sorted and unique, each
  page's actual descriptors checked to match that prefix. Lookup can
  route directly from object ID with no object-ID enumeration in root.
* Coarse semantic grouping: tree leaves by stable leaf-index bucket,
  tree nodes by level/index bucket, other pack kinds by content family
  (materials and cards by kind plus digest prefix). This requires an
  explicit exact object-ID routing table in the root because callers
  only possess SHA-384 object ID and root; a semantic kind or coordinate
  is not inferred from the digest. Root binding commits each page's
  sorted exact IDs; selected page contents must match that list. The
  routing table may grow with live objects; measurement includes it.
  This is a fixture grouping policy, not a new requirement on #932.

The selected page manifest excludes owning-Anchor annotations so its
immutable bytes may be reused by a new root; the actual checked root
index binds its exact child digest. This is not proof of provider
garbage-collection retention. A same-repository local publisher can
use an exact GET and byte/digest/size comparison of a prior page
manifest before skipping individual layer HEADs, or an immutable
page successfully published within this operation. The strict local
registry tests recursively verify every referenced child manifest and
blob exists when accepting a new index. OCI Distribution only permits
(not requires) rejection of missing refs; real provider behavior cannot
be inferred from that mock. Fresh selected readback checks actual
nested bytes; if a needed page/blob is absent, reject, never guess.

The #932 draft stores control roots permanently; data Commit roots
hold introduced chunks and Snapshot roots keep all current values'
chunks, with old Snapshot and Coverage horizon and explicit deletion
plans. It explicitly leaves GHCR shared-chunk retention unverified and
says to copy retained chunks when needed if provider retention fails.
A paged OCI root must not be retired until a fresh independent verified
survivor has the complete protected live data it needs. A local test
may simulate retirement and transitive GC according to an explicitly
defined mock graph, not pretend OCI or GHCR has those semantics.
Fresh selected verification does not establish all data reachable.

Official public reference only:
- OCI Distribution Spec: https://specs.opencontainers.org/distribution-spec/
- OCI Image Index: https://specs.opencontainers.org/image-spec/image-index/?v=v1.1.1
- OCI Descriptor: https://specs.opencontainers.org/image-spec/descriptor/?v=v1.1.1
- GitHub package deletion docs: https://docs.github.com/en/packages/learn-github-packages/deleting-and-restoring-a-package

## Measured local result: hold, do not adopt

Identical synthetic 6/60 monotonic reader admissions, one fresh local
publication operation for each admission. All readers verified the
actual signed replay, selected roster/key path, and retained material.
The experiment uses the strict loopback mock, not GHCR.

| 60 admissions | flat | prefix pages | semantic pages |
| --- | ---: | ---: | ---: |
| Blob HEAD | 3,745 | 3,174 | 2,966 |
| Blob upload POST / PUT (each) | 927 | 927 | 927 |
| Page manifest GET | 0 | 1,150 | 1,116 |
| Page manifest PUT | 0 | 754 | 922 |
| Root manifest/index PUT | 186 | 186 | 186 |
| Fresh reader manifest GET | 245 | 1,118 | 1,325 |
| Fresh reader blob GET | 1,814 | 1,817 | 1,817 |
| Uploaded blob bytes | 2,109,731 | 2,109,731 | 2,109,731 |
| Page + root manifest bytes | 1,190,366 | 1,552,564 | 1,772,650 |

For six admissions, prefix uses 217 blob HEAD, 103 page GET, 91
page PUT; semantic uses 249, 124, 112, respectively. Both use 117
upload POSTs/PUTs each, 24 index PUTs, and 197 fresh blob GETs.
Fresh manifest GETs are 125 and 146, respectively. Page reuse reduces
some HEAD checks, but the extra operations and bytes make both more
expensive. A selected lookup fetched precisely two manifests and one
blob; corrupt routing or a missing nested object rejected; the strict
local index PUT rejected a reused page whose referenced blob was absent.
These are fixture tests, not a provider's deletion guarantee.

The rejected experiment's source remains local, not in the draft
implementation. The preferred next direction is the existing #932
rule: permanent Anchor control roots own only introduced packs and
unchanged packs remain in prior permanent roots (README, Placement).
Snapshot roots must continue to hold all live material independently;
no cross-lifetime sharing or provider retention assumption.
