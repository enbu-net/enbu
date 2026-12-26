# Artifact workspace at scale

Run `task perf/test` to measure a 100-member workspace. CI measures 100
members on pull requests and 1,000 nightly. The command
`go test -tags fixture -count=1 -v ./test/perf` uses six members and checks request budgets at that size.

The fixture signs a genesis Control for N−1 distinct software identities and
wraps the scope key for every reader. The measured admission adds the final
device through the real enrollment and approval path. This isolates the cost
of a membership change in an existing team. It does not measure the cumulative
cost of N sequential admissions or opening their complete Control history.

Four independent devices publish different contents for the same Artifact
with an empty observed set. The test checks the conflict width, reopens the
workspace, exports a selected candidate, resolves the conflict, verifies the
result on another device and removes the most recent member.

| Variable | Meaning |
| --- | --- |
| `ENBU_PERF_MEMBERS` | Total membership after the measured admission, up to 4,095 for the default policy |
| `ENBU_PERF_WRITERS` | Independent writers, from two through the member count, default four |
| `ENBU_PERF_BUDGET` | Maximum measured time per operation, default `2m` |
| `ENBU_PERF_REPORT` | Append a Markdown table to this file |

The in-memory Store counts one request per method call and counts object
bytes transferred. A 200 ms estimate per call helps compare request counts.
Real HTTP pagination, parallel transfers and registry-specific calls can
change the elapsed time. The request limits in `budget.go` apply at the
default writer count for workspaces up to six members.

## History growth over a modeled network

`task perf/growth` (`TestHistoryGrowth`) measures what the nightly scale
check above cannot: a team that grows one admission at a time. It runs the
real OCI client (`oci.NewGHCR`) against go-containerregistry's in-memory
registry over TLS. Every HTTP request goes through `link` (`network.go`),
which counts requests, bytes and **rounds**: waves of requests a person
waits for one after another, where requests in flight together share one
round trip. The genesis holds `ENBU_PERF_BASE` members (default 6). Then
`ENBU_PERF_CHANGES` devices (default 12, 60 nightly) are admitted one by
one. After each admission a writer replaces one Artifact and the admin
reads, each as a new command would. A device that synced before the first
admission returns at the end.

The test fails when the last admission, write or read takes more requests
or rounds than the first one plus four. That catches any cost of one
request per change in history, and one of an object every few dozen changes.

| Variable | Meaning |
| --- | --- |
| `ENBU_PERF_BASE` | Members in the genesis, default 6 |
| `ENBU_PERF_CHANGES` | Sequential admissions, default 12 |
| `ENBU_PERF_NETWORK` | `home` (120 ms, 50/10 Mbit/s, default), `mobile` (250 ms, 10/2 Mbit/s) or `office` (40 ms, 500/100 Mbit/s) |
| `ENBU_PERF_SLEEP` | Non-empty: actually wait each round trip and transfer, so "Time here" is what a person waits. Otherwise the network time is only added up (the Network column) |
| `ENBU_PERF_TRACE` | Non-empty: log every HTTP request, to find the ones that repeat |
| `ENBU_PERF_REPORT` | Append the Markdown table to this file |

### Measured on 2026-12-19 (home network)

Before is main e3de7e6. After is this change. Network is the modeled round
trips plus transfers. "Time here" is CPU and disk in the test.

6 members, 12 sequential admissions:

| Operation | Before: requests | Before: network | After: requests (rounds) | After: network |
| --- | ---: | ---: | ---: | ---: |
| Read after admission 1 | 12 | 1.5 s | 4 (4) | 0.5 s |
| Read after admission 12 | 45 | 5.5 s | 4 (4) | 0.5 s |
| Write after admission 1 | 41 | 5.0 s | 22 (19) | 2.3 s |
| Write after admission 12 | 140 | 17.2 s | 20 (20) | 2.4 s |
| Admission 1 | 35 | 4.3 s | 24 (24) | 3.0 s |
| Admission 12 | 105 | 13.0 s | 24 (24) | 3.0 s |
| Device back after 12 admissions | 48 | 5.9 s | 32 (9) | 1.2 s |

100 members, 10 sequential admissions:

| Operation | Before: requests, down | After: requests (rounds), down |
| --- | ---: | ---: |
| Read after admission 10 | 39, 5.5 MiB | 4 (4), 9.8 KiB |
| Write after admission 10 | 122, 16.6 MiB | 20 (20), 753 KiB |
| Admission 10 | 93, 10.6 MiB | 23 (23), 23 KiB |
| Device back after 10 admissions | 42, 5.5 MiB | 28 (9), 5.1 MiB |

Over 60 admissions (6 members), reads stay at 4 requests, writes at 20 and
admissions at 23 (measured 2026-12-26). The Inventory each admission writes
carries every receipt, up to 256 to an object. With 16 to an object,
admission 60 took 35 requests and the write after it 24.

### What made the difference

- **Signed frames stay on the device** (`app/artifact_management_cache.go`).
  - Control, Keys and page frames are kept by address for every operation
    and backend; before, only previews on S3 kept them. Each command used
    to download every Control since genesis two or three times.
  - The local store reads a frame only if it matches its address, and the
    repository verifies its signatures again. So a cached frame is trusted
    no more than a fresh download.
  - Listing, presence, deletion and every other kind (Commits, baselines)
    still go to the backend.
  - On OCI a dependency is found through the manifest of the root that
    published it. A Control answered from the cache never had its manifest
    read. A missing dependency therefore reads the manifests of the
    Controls the cache answered (`IndexArtifactRoot`: manifest only, not
    the root's layer), and remembers which root located it for the next
    command.
- **Missed Controls are fetched eight at a time.** A listing downloads the
  Controls this device does not have in parallel. A device back after 40
  changes waits 12 rounds; main read them one request after another (48
  rounds after 12 changes).
- **One request per root on OCI.** A root is read by a `GET` of its tag,
  not a `HEAD` and then a `GET`. Blob uploads skip the existence check
  except for the shared config blob: a protocol object's bytes are new, and
  pushing a blob again is harmless.
- **An operation verifies each Control once.** Opening again after
  publishing, to accept or to refresh, reuses what the same Repository
  verified and checks only new Controls. Verification depends only on a
  Control's bytes and its parents under one genesis. Rejected Controls are
  never remembered.

### What still grows, and why

- **CPU.** Every command still verifies all Controls since genesis once.
  The Rego policy is evaluated over each Control's full roster, and each
  frame is hashed about four times. That is O(changes × members): about
  0.5 s at 40 admissions of 46 members. Skipping it across commands needs
  verified state that a local attacker cannot forge, signed by the device.
  That is a design change of its own.
- **Bytes per admission.** Each Control carries the whole roster, about
  4.7 KiB per device. Every device downloads each new Control once (753 KiB
  per write at 110 members after an admission). spec/next/keys.md replaces
  this with roster pages of 64 people.
- **Disk.** The frame cache grows like the registry's Control history.
- **Writes take 20 requests.** Three listings (open, the publish recheck,
  the refresh) are deliberate race checks. Each uploaded blob is two
  requests, and a tag is three (check, put, read back).

## Paged OCI discovery

`go test -run '^$' -bench '^BenchmarkLargeTeamInventory$' -benchmem ./pkg/storage/oci`
lists 122,000 names through the OCI client: 1,000 people × two devices × 60
Commit tags plus one Control tag per device. A fixture supplies 100 names
per page. Both searches must return the exact sorted digests and share all
1,220 pages of the same operation. Preparation is outside the measurement.
This measures local pagination, decoding and selection, **not** registry
latency, signed Control verification, or 2,000 sequential admissions.

Discovery remains bounded: 131,072 results per kind, 262,144 raw names,
32 MiB of raw name bytes, and 4,096 OCI pages. Duplicate and unrelated names
count toward the raw limits. An incomplete listing fails rather than
silently returning a prefix. No history is removed by discovery.

## Cold Control ancestry

`go test -count=1 -run '^TestDeepPinnedControlHistory$' -v ./pkg/artifact/repository`
publishes 1,025 signed label changes after genesis and opens from a cold
pin while the listing only shows genesis. The fixture checks that all 1,026
records verify, once each. It does not model a growing roster.

A Control open budgets 131,072 first visits, including unlisted ancestors,
and 1,048,576 parent links. A walk keeps up to 64 MiB of pending signed
bodies and signatures (not a bound on total memory); beyond that it retains
the parent links and rereads each omitted draft once by digest before
verification. Verified rosters and decisions still occupy memory.

To exercise both former thresholds, run
`go test -run '^$' -bench '^BenchmarkColdControlHistory$' -benchtime=1x ./pkg/artifact/repository`.
It reopens 20,002 signed Controls with a stable one-device roster. Fixture
construction is outside the timed loop. The read count includes draft
rereads but excludes initial publication.
