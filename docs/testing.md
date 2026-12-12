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

The [model guide](../spec/README.md) lists additional formal checks.
See [performance](../test/perf/README.md) for scale parameters.
