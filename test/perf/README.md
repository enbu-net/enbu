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
