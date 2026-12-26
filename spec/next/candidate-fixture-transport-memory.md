# Fixture-only HTTP transport lifetime

The 17/61-person current-route comparison repeatedly constructed a fresh
loopback HTTP transport for each independent verifier. Its idle
connections and per-connection state remained until the local server
closed. Reusing the underlying pool only for one comparison fixture avoids
that duplication. Every new reader still gets its own verified bindings,
every operation still independently checks manifests, descriptors and
object bytes, and there is no shared verified-byte cache. No cross-fixture
transport reuse, protocol change, request-domain reduction, gate change,
or production path change. The local fixture pool explicitly closes idle
connections when the test finishes; the normal local-server cleanup
remains intact.

Controlled local race-binary comparison on pinned CPU6, GOMAXPROCS=1,
GOGC=25, GOMEMLIMIT=800MiB, the exact existing
`TestCandidateCurrentOnlyRouteComparison17And60` test and subtests.
The baseline and reuse-only candidate are run in A/B/B/A order.
The final candidate adds the explicit idle-connection cleanup and is
then independently rerun. The measurements are child process times and
peak RSS (Linux KiB), not GitHub CI runner durations. Shared host
contention and the large timing spread limit speed conclusions.

| Variant | Wall seconds | User+system seconds | Peak RSS KiB |
|---|---:|---:|---:|
| Baseline 1 | 81.008 | 79.7835 | 804244 |
| Reuse 1 | 92.177 | 89.5378 | 418808 |
| Reuse 2 | 88.532 | 86.4880 | 415404 |
| Baseline 2 | 100.429 | 98.4234 | 876528 |
| Reuse with explicit idle cleanup | 84.426 | 82.9400 | 496764 |

All five runs passed unchanged tests. All 12 normalized measured log rows
(including actual request counts, comparison bytes, fresh readback,
interruption/retry, missing/invalid owner and old blob/manifest refusal,
and local pin state) were identical; only source line numbers and test
elapsed time are excluded from the comparison.

Before the explicit cleanup the peak RSS average was reduced by about
50%; the final cleanup-bearing candidate also used about 41% less peak
RSS than the two baseline runs' average. **This is evidence of lower
fixture memory use / CI stability potential, not a proven speed gain.**
The two-pair wall and CPU times overlap and are noisy. The 10-minute
single-package race budget remains unmet in the earlier monolithic proof;
this change does not weaken tests or claim to solve that budget.
