# Current control graph observation (B0, test only)

This is an experiment against the current candidate, not a new normative
retention contract. It neither alters a route nor deletes data. All historical
owner locators, signed Anchors and route maps from the full series remain
usable exactly as before. No claim about safe retirement or GC, late/offline
commits, publication cost, global discovery or GHCR behavior follows from
the observation.

The workload actually authors, publishes and independently verifies 60
successive new one-device reader admissions, starting with one active person,
using the public candidate local service and a loopback OCI HTTP fixture.
No member's private key is available to the observer. The new test-only
full oracle independently reopens the current verified authority context,
validates the complete current roster and seat correspondence, reads every
referenced current card (except the Grant-owned authority card is not
counted in the Anchor control set), walks the current parent-sealed tree
and verifies each positional path-index hint against that tree. Every
observed object is attributed to exactly one owned/retained route, with
actual immutable manifest/descriptor and object checks. This deliberately
expensive full graph traversal is an oracle only, not an ordinary read.

A separate test-only delta observer independently reopens the old and new
verified contexts, checks the one-person admission and affected old path,
observes changed roster/seat/path indexes and page references, and checks
the actual new owned manifest's introduced typed objects. It does not
traverse all old/new descendants. Its pure set projection equals the
independent full oracle's exact typed IDs after each of the 60 transitions,
including the two depth growth boundaries. Neither observation creates or
updates an issuance proof, durable checkpoint or a route. It uses already
verified proof contexts rather than claiming the delta alone authorizes
an admission.

Measured actual loopback HTTP GET counts below are manifest/blob, not
round-trips or elapsed production latency. Only the observation readers
share a fixture-scoped underlying HTTP transport (no verified-byte cache);
each observer still uses fresh trust/object-read sessions, and actual
public service issuance retains its existing transport behavior.

| Active people/devices | Current live control IDs | Owned | Retained live | Latest retained hints outside current graph | Removed/added delta | Delta GET | Full oracle GET |
|---:|---:|---:|---:|---:|---:|---:|---:|
| 1 | 8 | 8 | 0 | 0 | — | — | — |
| 4 | 14 | 9 | 5 | 24 | 7/9 | 10/47 | 7/27 |
| 5 | 18 | 11 | 7 | 32 | 7/11 | 10/51 | 8/32 |
| 16 | 42 | 10 | 32 | 129 | 8/10 | 12/52 | 19/56 |
| 17 | 47 | 12 | 35 | 137 | 7/12 | 12/55 | 20/62 |
| 61 | 148 | 11 | 137 | 564 | 8/11 | 14/56 | 64/163 |

At 61 people the latest map contains 701 hints, of which 137 refer to
current live control objects and 564 are outside this current graph.
The latter are not proven obsolete: a historical proof, archive or late
offline operation may still require them. No pruning, hidden fallback,
ownership-policy change or new archive format is implemented. The live
set itself grows with members; it is not constant. The two observer GET
counts are independent measurement costs, not savings demonstrated in
the production admission path or compliance with the older 32-request cap.

Scope: active monotonic single-device admissions, populated dense
positions, same term; no suspended members, multi-device rekey, recovery,
GC or unknown history. Changed/absent/duplicate observation inputs are
rejected; intentionally incomplete projection disagrees with the full
oracle. Removing an actual historical-owned live leaf from the provider
fails verification; restoring the exact bytes restores the exact live set,
without any provider write or durable local pin change.
