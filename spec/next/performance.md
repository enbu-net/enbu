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

A history list adds at most one bounded display page per nonempty cut and
keeps up to 64 page references per scope. Benchmarks must count those
bytes and the work of carrying the bounded index separately from edit
history; opening the history screen may fetch pages, but no-change sync
must not fetch history payloads. The same current state comparison keeps
the current page window fixed. History never pins old Commit bodies.

## Conditions

The core condition: growing cumulative history from 10,000 to 1,000,000
Commits with the same current state (live artifacts, Inbox size, members)
must not change the cost of any daily operation. Each row is compared
between the two histories; "same" means within 10 % and with no term that
grows with history.

Costs are stated in four separate variables, never folded into one
"history": edit history H (cumulative Commits), administrative history A
(Root updates, Grants, Anchors kept), U Commits made under the current
Anchors and not cut yet, pending late Commits L, and pending deletions D,
of which D_c are covered Commit roots whose tags still sit in the Inbox
repository. The Inbox listing holds U + L + D_c Commit tags, J join
requests not answered yet and at most 2S Snapshot tags; write
I = U + L + D_c + J + 2S. Only H must have no effect; A, U, L and D appear in the
formulas below and are measured as such. Request counts follow the
discovery procedure in the README exactly (S scopes, page size P of the
backend's listing, n new Commits):

| Operation | Requests | Bytes | Local work |
| --- | --- | --- | --- |
| `status` with nothing new | 0 HTTP | 0 | reads local state only |
| Sync with nothing new | 1 Root probe + per scope 1 Grant probe and 1 Anchor probe + max(1, ⌈I / P⌉) Inbox listing pages: 1 + 2S + max(1, ⌈I / P⌉) (S = 20, I ≤ P: 42) | O(S + I) | O(S + I) |
| Sync with n new Commits | the above + n Commit fetches (a Commit root and its Changes pack each); no cross-Commit packing in the protocol | O(new data) | O(n) |
| Push of one edit | 1 Commit root (manifest + its layers) | O(edit) | O(edit) |
| Device back after k Anchors | O(log k) probes + ⌈log₂ k⌉ + 1 Anchors through skip links, then the seat and path indexes, its seat and path pages, its tree path in one batch, and the roster index and its roster page (keys.md, Catching up) | O(log k) records + O(log N) tree nodes + 3 indexes of ⌈N / 64⌉ entries; no intermediate roster | O(log k + log N) |
| New device join | Root chain + directory + per scope (Grant, newest Anchor, Snapshot packs) | O(current state) | O(current state) |
| Cut | O(Commits since the last cut) reads, 1 Snapshot root, 1 Anchor | O(current state) for a full Snapshot | O(current + new) |
| Audit of a cut by a device that applied the same Commits | 1 Anchor and 1 coverage pack; the Snapshot pack is not fetched (`snapshot-digest`) | O(Commits since the last cut) | O(current state), recomputed locally |
| Removing readers | 1 Anchor with the new data key at once; then every current value's chunks encrypted again, spread over the following Anchors in bounded shares; removals made before it finishes share the work | O(live bytes of the scope) written once per removal | O(live bytes) |
| Pruning | O(deletion plan) deletes, resumable, rate-limited (GHCR ≥ 1 s apart) | — | O(plan) |
| Open after restart | 0 HTTP; verification results come from the cache | 0 | O(current state) |

Snapshot size: a candidate names its author by device ID (48 bytes), not
by the 2.6 KB ML-DSA-87 public key. For a small value (inline material, or
one chunk) a candidate is then a few hundred bytes: about 0.3 to 0.5 MB
for 1,000 live artifacts, `previous` included. That is the fixed overhead
per candidate; a chunked value adds 48 bytes per 4 MiB chunk (about 12 KB
for a 1 GiB value, twice that with a chunked `previous`), so a scope of
1,000 values of 1 GiB has a Snapshot of about 12 MB. Only the Authority
writes it at a cut; devices compare `snapshot-digest`. With 1,000
devices, 20 scopes and daily cuts, downloading the Snapshot for every
audit would cost about 8 GB a day across the workspace for small values
(60 GB with full public keys), and about 240 GB a day if every scope held
1,000 values of 1 GiB; the
digest leaves only new devices and devices that skipped Anchors fetching
it. Layered Snapshot packs merged geometrically (as in Git's reftable)
would lower the Authority's write per cut from O(live artifacts) to
O(changes · log); they are not adopted until a scope reaches about
100,000 live artifacts or cuts become very frequent, because an Anchor
that adds a reader must merge every layer anyway (old layers hold
replaced candidates and their DEKs) and one that removes a reader already
writes O(live bytes).

On GHCR the Inbox listing must contain Inbox tags only: control records
live in a separate OCI repository of the workspace (see the README), so
⌈I / P⌉ does not grow with A. Distribution's tag listing cannot start at
a prefix (an absent `last` drops the first tag), so a shared repository
would cost ⌈(L + A) / P⌉ pages: about 149 pages of 100 for 20 scopes
cutting daily for two years, against 3 for the Inbox alone. A contract
test checks the split on GHCR; other backends list by prefix.

## Membership and dormancy at scale (keys.md)

A flat member list and keyset per Anchor would be rewritten in full at
every membership change (about 27 MB per scope at 3,000 devices, kept
forever), and a returning device would download all of them; the next
protocol has only keys.md's roster pages and 4-ary key tree. Targets per membership change and per scope, with three devices per person
(roster page ≈ 15 KB, seat page ≈ 13 KB, seal ≈ 1.1 KB, device wrap ≈ 1.9 KB):

| People N | Tree depth | Authority writes per add or remove | The 3 indexes in it | A member's download per change | Device back after k changes |
| ---: | ---: | --- | ---: | --- | --- |
| 10 | 2 | 1 roster page + 1 seat page + 1 path page + 3 indexes + ≤ 2 nodes (≈ 40 KB) | ≈ 0.2 KB | path index (≈ 0.05 KB) + path page + 2 nodes; seats only when its own seat moved | ⌈log₂ k⌉ + 1 Anchors, seat and path indexes and pages, 2 nodes, roster index + page |
| 100 | 4 | 1 roster page + 1 seat page + 1 path page + 3 indexes + ≤ 4 nodes (≈ 50 KB) | ≈ 0.4 KB | path index (≈ 0.1 KB) + path page + 4 nodes | ⌈log₂ k⌉ + 1 Anchors, seat and path indexes and pages, 4 nodes, roster index + page |
| 1,000 | 5 | 1 roster page + 1 seat page + 1 path page + 3 indexes + ≤ 5 nodes (≈ 60 KB) | ≈ 3.4 KB | path index (≈ 0.8 KB) + path page + 5 nodes | ⌈log₂ k⌉ + 1 Anchors, seat and path indexes and pages, 5 nodes, roster index + page |
| 10,000 | 7 | 1 roster page + 1 seat page + 1 path page + 3 indexes + ≤ 7 nodes (≈ 120 KB) | ≈ 37 KB | path index (≈ 11.5 KB, with the 84 upper node refs) + path page + 7 nodes | ⌈log₂ k⌉ + 1 Anchors, seat and path indexes and pages, 7 nodes, roster index + page |

The three indexes (seat, path and roster) are the only records that grow
with N: one entry per 64 people, about 50 B each (110 B in the roster
index, which carries the sealed page key), rewritten whole at every
change. That is 210 B per 64 people per change, the "indexes" column
above, against 4.7 KiB per device for the full roster of the current
protocol. The indexes stay one level (decided 2026-12-19): a second
level would make them O(log N) at the price of one more round trip and
one more record kind, which pays off only around 50,000 people
(≈ 165 KB of indexes per change), far beyond the expected size.

Every row is a fixed number of round trips: the Anchor; the seat index
and path index; its own seat page and path page; its tree path in one
parallel batch;
then, holding the data key, the roster index and its own roster page.
Unchanged records are cached by digest and skipped. The test that
checks this is `task perf/growth` (test/perf/README.md, added in #988), which
admits devices one at a time over a modeled network and fails when
requests or round trips grow with history. Its 2026-12-19 measurements of
the current protocol are the baseline: after the local frame cache,
reads take 4 requests and writes 20 whatever the history, while each
admission still downloads the whole roster (≈ 4.7 KiB per device).

## GHCR spike (before implementation)

A small program against real GHCR, run early and in parallel with the
spec, decides the placement fallback and the freshness numbers:

1. Control-record visibility: publish a tag in one client, probe it from
   a second client (fresh token, no shared cache) in a tight loop, many
   times, also after deleting and re-pushing another tag. Correctness
   does not depend on it; it sets how stale a device's view may be.
2. Blob survival: push a manifest with a chunk, push a second manifest
   referencing the same chunk, delete the first package version, fetch the
   chunk through the second; failure means the copy fallback. Deletion
   safety rests on this property (README, Storage contract).
3. Tag listing: pages, `n` limits, ordering and the `last` behaviour with
   a few thousand tags.
4. Rate limits: package-version deletion spacing, burst behaviour of
   manifest pushes and HEAD probes.
5. Access: two packages, repository-inherited access, a reader token that
   can read both and write neither.

Results go into the contract tests, so a GHCR change shows up as a
failing test rather than a silent assumption.

A signed per-workspace index of the newest control names could replace
the 2S probes later, as a hint only (never proof of freshness or
completeness); it is not part of this draft, and neither are head hints:
probing by name is the only way to find the newest record. Batching several Commits into
one fetch (a sync pack) is likewise left until measurements show the n
Commit fetches matter.

Further conditions:

- Local verification never re-verifies a record whose statement ID is in
  the verified cache; caches never expire by time (see the cache table in
  [README.md](README.md#discovery-and-cache)).
- No step reads all historical Commits, Anchors or Coverage; Coverage is
  read only between the horizon and the pin.
- Local state size is O(current state + Inbox + outbox + A_seen), where
  A_seen counts the administrative records a device verified since it
  started (their statement IDs in the verified cache); it is independent
  of cumulative edits.
- Storage size after pruning is O(current state + Commits since the
  horizon + unhandled late Commits + A), where A counts administrative
  Anchors (each keeps its small Anchor record and the roster and tree packs it
  introduced;
  README.md, Retention).
- An interrupted cut, prune, recovery or migration resumes from durable
  state without redoing finished requests.

## Degraded and long-running scenarios

Measured separately, each against the conditions above where they apply:

| Scenario | What must hold |
| --- | --- |
| Authority offline for a year | pushes keep working; Inbox grows (L), sync cost grows only by ⌈L / P⌉ |
| Deletion API refused or rate-limited for months | the deletion queue (D) grows; push and pull are unaffected; sync lists covered Commit tags still awaiting deletion (D_c) and skips them by name, so it grows by ⌈D_c / P⌉ pages only |
| A device back after 10 years | it moves like a new device (pin older than every kept Anchor), reviews members, and its late edits get the unknown status and a reviewed recovery |
| Many old unrecovered Commits | Inbox listing and cut cost grow with L only; the Authority can discard edits of authors who lost write access |
| Scopes added and removed repeatedly | directory Snapshot stays O(live scopes) |
| Root updated repeatedly | a new device verifies the Root chain once (O(A_root)); later opens use the cache |

## Faults (DST)

The models treat each publish as atomic, so these are checked by the
deterministic simulation with injected faults instead, each against the
guarantees in the README:

| Fault | What must hold |
| --- | --- |
| A Pack fetch fails or returns a truncated body half way | nothing from it is applied; a retry fetches it again |
| A publish returns an error after the record landed | the retry finds the record by name and does not publish a second one (no equivocation) |
| A crash before or after `CURRENT` switches | the device opens the old or the new generation, never a mix |
| Local persistence fails (disk full) | the pin does not move; nothing is published that the device cannot remember |
| A crash between a cut's Anchor and its deletions | the next run resumes the plan, or leaves it to the next term |

## Reporting

Every benchmark run records, per operation: HTTP requests by kind (GET
manifest, GET blob, PUT, LIST page, DELETE), bytes up and down, local CPU
time and peak memory, for both history sizes, and fails when a condition
above is not met. The current `test/perf` meter (request counts per
operation) is the starting point.
