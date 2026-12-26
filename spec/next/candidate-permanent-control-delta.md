# Permanent-control delta fixture: actual #932 lifetime boundary

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The #932 Storage description requires permanent Anchor roots to hold
only introduced roster/seat/tree/path packs and device cards. Earlier
Anchor roots are never retired. It requires each data Snapshot to
independently own all currently retained material (including the first
Snapshot of a new term). Commit, Coverage, carry and deletion-plan
roots have their own lifetimes. This experiment changes only the
permanent Anchor descriptor set. All other bundle bytes and locators
remain unchanged. No old Snapshot or Coverage root is assumed retained
indefinitely.

A local fixture binding distinguishes the old logical full locator
from the actual delta-owned locator; a supplied exact owner hint
identifies each reused object. The read session only permits earlier
owners from the actual consecutively verified same-term Anchor
ancestry accumulated during the series. The exact selected prior
root must contain the expected object, and existing SHA256 descriptor,
length, SHA384 and signed protocol checks remain intact. An arbitrary
earlier proof or a wrong/missing/future locator is insufficient; no
implicit global root scan or fallback. The initial client has no
hidden publisher cache and proceeds from genesis through the supplied
series. This does **not** establish bounded discovery of owner hints
for a cold reader starting at the latest durable pin. The hints are
explicit fixture input, not a normative signed ownership index. Their
count grows with the sampled chain; production needs a content
transport locator or authenticated owner index and exact pin context.

Measured actual strict local HTTP, identical logical 60 additions:

| Metric | Full Anchor descriptors | Permanent delta descriptors |
| --- | ---: | ---: |
| Blob HEAD | 3,745 | 1,167 |
| Upload POST / blob PUT (each) | 927 | 927 |
| Manifest PUT | 186 | 186 |
| Fresh manifest GET | 245 | 404 |
| Fresh blob GET | ~1,814 | 1,813–1,818 |
| Uploaded blob bytes | 2,109,731 | 2,109,731 |
| Manifest bytes | 1,190,366 | 432,494 |
| First/last admission blob HEAD | 24 / 99 | 19 / 19 |
| First/last admission manifest bytes | 8,476 / 30,529 | 7,007 / 7,010 |

Delta per independent admission operation successfully reads 5–7
manifests (first 5, last 7, initial 4), reconciling actual local HTTP
GET counts. For six admissions, delta has 141 HEAD, 117 upload
POST/PUT each, 24 manifest PUT, 36 fresh manifest GET and 198 blob
GET; manifest bytes 54,005. Explicit retained-owner routes total 48
and 2,578 respectively, an important non-production cost. At least
52 sequential publication requests per delta admission (19 HEAD,
15 POST, 15 PUT, 3 root PUT) remain before read verification. This
is not the old production 32-operation growth gate, nor a GHCR
measurement. It supports the spec's permanent-control ownership
rule, not full admission or rekey implementation.

A separate exact signed Commit/Snapshot fixture retains the same
material chunk under both roots. Fresh full survivor-object readback
is performed before retirement and again after local graph retirement.
The local mock removes only blobs unowned by any remaining manifest
in the data repository: the retired root becomes unavailable while
the retained Snapshot remains exact. Explicitly removing the shared
chunk causes fresh readback to fail. This is a defined local mock
graph, not evidence of GHCR deletion semantics. Production must verify
provider survival guarantees under the permitted contract or use
the #932 Authority copy fallback; a mere successful manifest PUT or
single selected read is not a proof of all live data retention.
