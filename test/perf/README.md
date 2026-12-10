# Performance at scale

`TestWorkspaceAtScale` grows one workspace device by device and runs every
operation whose cost grows with the team: approving and removing members,
re-keying environments for their readers, reads and writes by devices that were
idle and by devices that are up to date, concurrent writes and the read that
merges them, per-environment roles, and compaction. It runs the real
application on in-memory storage and counts what each operation asks of
storage, so the numbers do not depend on a network. It fails when an operation
takes longer than the budget or a stored object outgrows its limit.

```sh
task perf/test                         # 100 devices
ENBU_PERF_MEMBERS=1000 ENBU_PERF_BUDGET=1m task perf/test
```

| Variable | Default | Meaning |
|---|---|---|
| `ENBU_PERF_MEMBERS` | 6 (`task perf/test`: 100) | devices in the workspace, at most `wsp.MaxPrincipals` |
| `ENBU_PERF_ENVS` | 4 | environments, each with 20 values |
| `ENBU_PERF_BUDGET` | 2m | longest any one operation may take |
| `ENBU_PERF_REPORT` | | file the Markdown table of results is appended to |

CI runs 100 devices on every pull request that changes code and 1000 in the
nightly run, and puts the table in the run summary.

## What grows with the team

- A Control stores only its change, so approving a member costs the same at
  any size; a device verifies each Control once and trusts the ancestors of
  the heads it accepted.
- Approving a member or giving a role extends each environment's key bundle
  with one wrap for the new reader. Removing a reader replaces the key, wrapped
  for every remaining reader (about 1.2 KiB per reader).
- Storage is a list of immutable objects, so a device needs the head of
  every Control and key bundle published since it last ran, once; the head
  cache keeps them. A device that fetched many one by one leaves a pack of
  them, so the next device that lacks them reads them in a few requests: at
  300 members a write by a device idle since joining takes about 130 requests
  instead of about 1500, and 8 concurrent writes about 1000 instead of 10900.
- Listing storage on OCI pages through every tag of the repository, so the
  meter charges a listing one request per 100 objects in storage, the page
  GHCR answers with. The OCI store answers the first time each kind
  and scope is asked about from its newest listing and lists again for every
  repeated question (`storage.Listing`),
  which the meter counts the same way.
- Accepting a revision checks that its author could write under every
  Control since the one it names; each Control's answer is kept beside the
  checkpoints, so an approval at 260 members takes about 0.25 s instead of
  22 s.
- A device that has never seen the workspace verifies every Control, each
  against its parent's policy: about half a minute at 1000 members, one
  evaluation of about 0.13 s per Control. One evaluation answers for every
  environment, the ones a Control does not list included (the policy sees
  them as the environment `*`), and a change is judged by `allow_change`
  alone, so the first read of a device that joined takes about 1 s at 1000
  members instead of over a minute.

## Request budgets

At the default size (6 devices) the everyday operations have a ceiling of
storage requests in `budget.go`, about a quarter above what they take, so a
change that adds round trips fails the run instead of slowing every command
down. Each line of the log also shows what the requests would cost at 200 ms
each, a typical round trip to GHCR. Raise a budget only with a reason, and
lower it when an operation gets cheaper.
