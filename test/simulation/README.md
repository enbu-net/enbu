# Deterministic Artifact simulation

The scheduler runs real application instances over one in-memory object store.
Each device has its own keys, pins and durable outbox. A round
delays the first publication until both editors have read the same base, then
injects a disconnect or a crash before or after one remote write. A fresh
application retries its outbox. Both devices must see exactly the acknowledged
Commits and export their original bytes before and after explicit resolution.

Run `go test -tags fixture ./test/simulation` for the fixed scenarios, the smoke
recording and its replay, the operation catalog and the oracle mutation tests.
Set `ENBU_SIM_EXPLORE=1` and use `-count=1 -run '^TestSimulation$'` for generated
schedules. `ENBU_SIM_SEED` is the starting seed. Zero-based `ENBU_SIM_SHARD`
selects a lane among `ENBU_SIM_SHARDS`. Each lane takes `ENBU_SIM_SEEDS` seeds,
stepping by the number of lanes. `ENBU_SIM_STEPS` sets the minimum number of
scheduled storage operations per seed. A round always runs through resolution.

With `ENBU_SIM_ARTIFACTS` set, each active seed has a JSON lines journal and a
failure saves a JSON tape. Run `-count=1 -run '^TestReplay$'` with
`ENBU_SIM_REPLAY` set to that JSON file. Replay checks runnable actors, chosen
boundaries, fault positions and application outcomes. Keys and signed object
addresses are fresh on every run. The oracle checks actual Commit IDs against
each run's acknowledgements and compares their logical results across runs.

Full CI also sets `ENBU_SIM_EXHAUSTIVE=1` to divide the historical nightly
regression seeds among lanes in `TestHistoricalSeeds`. Their original names and
seeds are preserved. They now generate Artifact operations. The retired
protocol's action sequences and recordings cannot be replayed.

## Operation coverage

`TestEveryAppOperationHasSimulationDriver` checks typed calls and this table.

| Application operations | Deterministic scenarios |
| --- | --- |
| `ArtifactInit`, `ArtifactQuery`, `ArtifactApply`, `ArtifactQueue`, `ArtifactRetry`, `ArtifactExport` | Atomic publish and restart at each remote write boundary, including a lost reply and a durable Commit |
| `ArtifactHistory`, `ArtifactHistoryForSelection` | CLI ID and desktop selection see the same history. Current baseline superseded by an edit; old version is listed only after its epoch grant and never after pruning the original |
| `ArtifactEnroll`, `ArtifactAdmit`, `ArtifactRemoveMember`, `ArtifactGrantHistory`, `ArtifactExportHistory` | Enrollment, current-only visibility, explicit access to old ciphertext, and revocation |
| `PreviewArtifactRecovery`, `PreviewArtifactRecoveryCommit` | Verify one local or remote recovery edit, including deletion, concurrent alternatives, missing parents and incomplete material. Leave the pin, working copy and remote history unchanged. |
| `ArtifactPreparePrune`, `ArtifactPrune`, `ArtifactRecover` | Interrupted cut, partial delete, and recovery of an accepted two-Artifact Commit racing activation |
| `TrackDotenvArtifactPath`, `ReadArtifactDotenv`, `SaveArtifactDotenv` | Create a non-destructive dotenv proposal and publish after the user applies it, without changing publication mode. |
| `ArtifactTrack`, `ArtifactPush`, `ArtifactPull`, `ArtifactRemove`, `ArtifactSync`, `ArtifactCheckout` | Changed files in one publication, partial sync, independent paths, stale edits and restart after a deletion |
| `PreviewArtifactPull`, `ApplyArtifactPull`, `ArtifactExportLocal`, `ArtifactExportView` | Candidate changes during confirmation, revoked device reading its outbox, and exact merges after pruning |
| `RetryArtifactControl` | Reopening a staged membership change after a lost reply, including refusal of a different confirmation |
| `ArtifactBranches`, `ArtifactResolveControl`, `ResolveArtifactBranches` | Concurrent admissions, incomplete review and selection with both heads |
| `ArtifactLocation`, `ArtifactScreen`, `ArtifactPanel`, `TrackArtifactPath`, `CheckoutArtifactPath`, `RemoveArtifactPath`, `RecoverArtifactCommit` | Reopened descriptor, stale removal, preserving checked out bytes and recovering a queued edit after a cut |
| `InitArtifactRepository`, `ArtifactRequestDocument`, `InspectArtifactEnrollment`, `AdmitArtifactRequest` | Descriptor creation, reopening and out-of-band review of a device request before sharing a file |
| `AdmitScopedArtifactRequest` | Interrupted scoped admission keeps the prior Control, rejects a changed role on retry, and resumes the exact reviewed binding. |
| `ArtifactRunEnvironment` | Running against the same merged dotenv view that export returns, without replacing the two live candidates |
| `ResolveArtifactCandidate` | Refusing stale and incomplete reviews, preserving a selected large file through pruning, and resolving to a deletion |
| `ForRepository`, `DefaultStorageURL`, `CreateIdentity`, `IdentityInfo`, `DiagnoseIdentity`, `RunNames` | Repository defaults, device identity and run approvals survive a reopen. |
