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
