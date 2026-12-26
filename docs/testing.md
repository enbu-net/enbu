# Verification

Run `task all/build`, `task all/test` and `task all/check` from the repository
root. The full suite includes Docker Compose services and OS identity
tests. For faster checks choose a narrower target.

| Command | Coverage |
| --- | --- |
| `go test -tags fixture ./pkg/artifact/... ./pkg/storage/... ./app/...` | Register, epoch cuts, storage contracts, local OCI graph and app operations |
| `task simulation/smoke` | Bounded deterministic regressions |
| `task simulation/test` | Deterministic exploration and strict replays |
| `task cli/test/scenario` | CLI against a disposable registry in Docker |
| `task storage/test/e2e` | OCI and RustFS contracts |
| `task identity/test/e2e` | Device and platform integration |
| `task perf/test` | Workspace growth and contention |
| `task gui/test` and `task vscode/test` | Shared screens and editor integration |
| `task spec/test` | Quint examples and type checks |

For the CLI scenarios with an in-process registry, set
`ENBU_SCENARIO_REGISTRY=local` and run
`go test -count=1 -tags fixture,scenario ./test`. These tests do not
establish hosted registry compatibility. In particular they cannot check
GHCR package permissions, package-version deletion or provider garbage
collection.

`go test -count=1 -run '^TestMiniocirGHCR' ./pkg/storage/oci` runs
[miniocir](https://github.com/enbu-net/miniocir) over loopback TLS. It sends
both Registry and Packages API requests to the fake and checks that
removing an old version found on the second API page leaves a newer
root and its shared layer readable from a fresh client. This checks the
enbu client against the emulation, not actual GHCR permissions, retention
or garbage collection.

The [model guide](../spec/README.md) lists additional formal checks.
See [performance](../test/perf/README.md) for scale parameters.

## Checking the Artifact architecture

Run `task cli/check` when moving Go code. For fast feedback, run
`go run ./tools/archlint .` and `go run ./tools/boundarylint .`.
The pinned graph in `tools/archlint/rules.go` must match production imports
across platforms and build tags. Remove unused edges and review the decision
file list when moving protocol logic. Test imports cannot keep an edge open.

Keep CLI and desktop operations in `app`. The repository owns signed history
and physical deletion. Run `task gui/check` to catch imports that bypass
the shared backend in views and hooks. Use `task simulation/smoke` to
exercise behavior across the package boundaries.
