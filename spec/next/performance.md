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
requests not answered yet and at most 2W Snapshot tags (W scopes in the
workspace); write I = U + L + D_c + J + 2W. Only H must have no effect; A, U, L and D appear in the
formulas below and are measured as such. Request counts follow the
discovery procedure in the README exactly (S scopes the device reads,
the Directory included, page size P of the
backend's listing, n new Commits):

| Operation | Requests | Bytes | Local work |
| --- | --- | --- | --- |
| `status` with nothing new | 0 HTTP | 0 | reads local state only |
| Sync with nothing new | 1 Root probe + per scope the device reads 1 Grant probe and 1 Anchor probe + max(1, ⌈I / P⌉) Inbox listing pages: 1 + 2S + max(1, ⌈I / P⌉) (S = 20, I ≤ P: 42) | O(S + I) | O(S + I) |
| Sync with n new Commits | the above + n Commit fetches (a Commit root and its Changes pack each); no cross-Commit packing in the protocol | O(new data) | O(n) |
| Push of one edit | 1 Commit root (manifest + its layers) | O(edit) | O(edit) |
| Device back after k Anchors | 1 + ⌈log₂ k / 4⌉ + ⌈log₁₆ k⌉ probe batches, the ⌈log₂ k⌉ + 1 Anchors of the skip path by name in one batch, then the seat and path indexes, its seat and path pages, its tree path in one batch, and the roster index and its roster page (keys.md, Catching up) | O(log k) records + O(log N) tree nodes + 3 indexes of ⌈N / 64⌉ entries; no intermediate roster | O(log k + log N) |
| New device join | Root chain + directory + per scope (Grant, newest Anchor, Snapshot packs) | O(current state) | O(current state) |
| Cut | O(Commits since the last cut) reads, 1 Snapshot root, 1 Anchor | O(current state) for a full Snapshot | O(current + new) |
| Audit of a cut by a device that applied the same Commits | 1 Anchor and 1 coverage pack; the Snapshot pack is not fetched (`snapshot-digest`) | O(Commits since the last cut) | O(current state), recomputed locally |
| Removing readers | 1 Anchor with the new data key at once; then every current value's chunks encrypted again, spread over the following Anchors in bounded shares; removals made before it finishes share the work | O(live bytes of the scope) written once per removal | O(live bytes) |
| Pruning | O(deletion plan) deletes, resumable, rate-limited (GHCR ≥ 1 s apart) | — | O(plan) |
| Open after restart | 0 HTTP; verification results come from the cache | 0 | O(current state) |

Snapshot size: a candidate names its author by device ID (32 bytes), not
by the 2.6 KB ML-DSA-87 public key. For a small value (inline material, or
one chunk) a candidate is then a few hundred bytes: about 0.3 to 0.5 MB
for 1,000 live artifacts, `previous` included. That is the fixed overhead
per candidate; a chunked value adds 32 bytes per 4 MiB chunk (about 8 KB
for a 1 GiB value, twice that with a chunked `previous`), so a scope of
1,000 values of 1 GiB has a Snapshot of about 8 MB. Only the Authority
writes it at a cut; devices compare `snapshot-digest`. With 1,000
devices, 20 scopes and daily cuts, downloading the Snapshot for every
audit would cost about 8 GB a day across the workspace for small values
(60 GB with full public keys), and about 160 GB a day if every scope held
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
protocol has only keys.md's roster pages and 4-ary key tree. Targets per
membership change and per scope, three devices per person and one
Recovery Code, as the load simulator (below) builds the records from
protocol.cddl:

| People N | Tree depth | Authority writes per add / remove | The 3 indexes in it | A member's download per change (average / largest) | Member round trips |
| ---: | ---: | --- | ---: | --- | ---: |
| 10 | 2 | 44 / 20 KB | 0.2 KB | 19 / 23 KB | 7 |
| 100 | 4 | 65 / 39 KB | 0.6 KB | 20 / 34 KB | 7 |
| 1,000 | 5 | 80 / 55 KB | 5.1 KB | 22 / 41 KB | 7 |
| 10,000 | 7 | 122 / 94 KB | 51 KB | 66 / 85 KB | 7 |

An addition at 1,000 people writes the cards of the three new devices
(14 KB), the new leaf (7 KB: its public key and
the seed wrapped to three devices), five nodes (23 KB), the person's
roster page (9 KB), the three seat pages its devices land on (11 KB),
its path page, the three indexes and the Anchor (7 KB). A member downloads
the Anchor, the tree root, the three indexes, its seat page when that
changed and the nodes it shares with the changed path; the largest download is a member in the
changed person's own subtree.

The three indexes (seat, path and roster) are the only records that grow
with N: per 64 people about 116 B in the roster index (with the sealed
page key), 160 B in the seat index (three devices, 64 seats per page,
16-byte fences) and 34 B in the path index, about 310 B per 64 people per
change, against 4.7 KiB per device for the full roster of the current
protocol. The indexes stay one level (decided 2026-12-19): a second level
would make them O(log N) at the price of one more round trip and one more
record kind, which pays off only around 50,000 people (about 250 KB of
indexes per change), far beyond the expected size.

Every row is a fixed number of round trips: the probe, the Anchor, the
tree root with the three indexes, its seat and path pages with the upper
nodes, the subtree's nodes on its path, its leaf when it changed, and its
roster page when it changed. Unchanged records are cached by digest and
skipped. A device back after k changes adds only the probe and walk
rounds of keys.md (Catching up), measured at 1,000 people:

| k | Anchors on the skip path | Probing and walking one record at a time | Batched by name (keys.md) |
| ---: | ---: | --- | --- |
| 1 | 1 | 4 RTT, 20 KB, 0.5 s | 4 RTT, 20 KB, 0.5 s |
| 10 | 2 | 12 RTT, 41 KB, 1.5 s | 7 RTT, 46 KB, 0.9 s |
| 100 | 3 | 19 RTT, 58 KB, 2.3 s | 9 RTT, 80 KB, 1.1 s |
| 1,000 | 6 | 28 RTT, 95 KB, 3.4 s | 12 RTT, 142 KB, 1.5 s |

(times over the "home" link of test/perf: 120 ms, 50 / 10 Mbit/s, with
at most 16 probes and 4 transfers outstanding, keys.md Round trips). The
current protocol's returning device takes 15 to 18 rounds after #1017 on
a mock OCI registry at 1,000 devices. At
10,000 people each row adds about 40 to 50 KB and no round trip. The test of the
implementation is `task perf/growth` (test/perf/README.md, added in
#988), which admits devices one at a time over a modeled network and
fails when requests or round trips grow with history. Its 2026-12-19
measurements of the current protocol are the baseline: after the local
frame cache, reads take 4 requests and writes 20 whatever the history,
while each admission still downloads the whole roster (≈ 4.7 KiB per
device).

## Load simulation (spec/next/loadsim)

`task spec/load` runs a simulator of the procedures above, before any
implementation: it builds every record as a sized object from
protocol.cddl in an in-memory store (no cryptography), runs discovery,
catching up and membership changes against it, and counts requests by
kind, bytes and round trips. Its tests fail when a bound of this page
breaks (skip path length, sync requests, membership growth from 1,000 to
10,000 people, round trips). Beyond the tables above it found:

- The workspace's load on the registry is set by idle syncs. With 3,000
  devices syncing every 5 minutes for 8 hours, 20 scopes cost about
  12 million requests a day (420 a second during the day); 100 scopes,
  2,000 a second. GHCR publishes no registry rate limit, so the spike
  measures it (item 4). A device therefore probes only the scopes it
  reads, the Directory included (S above counts those), and the app syncs
  on focus and after a push, and backs off while idle, rather than
  polling at a fixed rate.
- The Inbox is one listing for the whole workspace, so a sync lists the
  Commits of every scope since its last cut: 1,000 Commits a day are
  11 pages of 100 on every sync (1.3 s of round trips), 10,000 a day 101
  pages. The workload above (55 a day) fits one page. Whether GHCR serves
  larger pages is spike item 3; past that, one Inbox repository per scope
  is the scale-out, at the cost of one more package per scope to set up.
- Pruning deletes one package version per covered Commit plus about
  three roots per scope and cut. One delete a second (86,400 a day) keeps
  up with 50,000 Commits a day; if GitHub counts package deletion among
  its 500 content-generating requests an hour (12,000 a day), the backlog
  passes 13 million tags within a year at that rate, and the Inbox listing
  with it. Spike item 4 decides which.
- Idle syncs are mostly probes, so their round trips follow the probe
  bound: 20 scopes take 3 RTT with 16 probes outstanding, 11 with 4, and
  100 scopes 15 with 16. Probes are small, so their bound is set apart
  from the transfer bound.
- A new device opens a scope in 10 or 11 round trips and 30 to 100 KB from 10 to
  10,000 people, Root chain and Snapshot not counted.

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
   manifest pushes and name probes (GET by tag, never HEAD).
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
manifest, GET blob, PUT, LIST page, DELETE), round trips and peak request
concurrency, bytes up and down, local CPU time and peak memory, for both
history sizes, and fails when a condition
above is not met. The current `test/perf` meter (request counts per
operation) is the starting point, and the speed work on main
(#1017 to #1049) set the method: a loopback OCI registry with a fixed
delay per GET, alternating runs against the exact base, medians, and the
GET count and peak concurrency reported unchanged or explained.
