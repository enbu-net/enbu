# Next protocol: performance targets (draft)

These are acceptance conditions for the implementation and its benchmarks,
not part of the wire format and not storage limits. They are checked by a
long-running simulation (DST) and by benchmarks against the fixture,
an OCI registry (zot) and an S3-compatible store (RustFS), counting
requests through the storage adapter, not by timing alone.

## Workload

| Parameter | Value |
| --- | --- |
| Cumulative Commits | 1,000,000 (scaling run from 10,000) |
| Cumulative artifact updates | 10,000,000 |
| Simulated lifetime | 50 years of daily use |
| Members | 1,000 devices (reusing the current `task perf/test` setup) |
| Scopes | 20 |
| Live artifacts per scope | 1,000; values up to 1 GiB (chunked) |
| Cuts | every 256 Commits or daily, whichever first |
| Terms | a handover every year, one emergency recovery every 10 years |

## Conditions

The core condition: growing cumulative history from 10,000 to 1,000,000
Commits with the same current state (live artifacts, Inbox size, members)
must not change the cost of any daily operation. Each row is compared
between the two histories; "same" means within 10 % and with no term that
grows with history.

| Operation | Requests | Bytes | Local work |
| --- | --- | --- | --- |
| `status` with nothing new | 0 HTTP | 0 | reads local state only |
| Sync with nothing new | 1 probe per scope (next Anchor name) + 1 Inbox listing page | O(scopes) | O(scopes) |
| Sync with n new Commits | the above + ≤ ⌈n / pack size⌉ pack fetches | O(new data) | O(n) |
| Push of one edit | 1 Commit root (manifest + its layers) | O(edit) | O(edit) |
| Device back after k Anchors | k Anchor fetches, issued in parallel after O(log k) probes | O(k) small records | O(k) |
| New device join | Root chain + directory + per scope (Grant, newest Anchor, Snapshot packs) | O(current state) | O(current state) |
| Cut | O(Commits since the last cut) reads, 1 Snapshot root, 1 Anchor | O(current state) for a full Snapshot | O(current + new) |
| Pruning | O(deletion plan) deletes, resumable, rate-limited (GHCR ≥ 1 s apart) | — | O(plan) |
| Open after restart | 0 HTTP; verification results come from the cache | 0 | O(current state) |

Further conditions:

- Local verification never re-verifies a record whose statement ID is in
  the verified cache; caches never expire by time (see the cache table in
  [README.md](README.md#discovery-and-cache)).
- No step reads all historical Commits, Anchors or Coverage; Coverage is
  read only between the horizon and the pin.
- Local state size is O(current state + Inbox + outbox), independent of
  cumulative history.
- Storage size after pruning is O(current state + Commits since the
  horizon + unhandled late Commits).
- An interrupted cut, prune, recovery or migration resumes from durable
  state without redoing finished requests.

## Reporting

Every benchmark run records, per operation: HTTP requests by kind (GET
manifest, GET blob, PUT, LIST page, DELETE), bytes up and down, local CPU
time and peak memory, for both history sizes, and fails when a condition
above is not met. The current `test/perf` meter (request counts per
operation) is the starting point.
