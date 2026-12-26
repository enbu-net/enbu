# Candidate streaming material primitive and implementation sequence

First isolated material primitive implemented after candidate CLI exact
publication. No existing norm wire,
main/v1/default or real GHCR changes. The current whole Data []byte,
CandidateFixtureBundle.Objects [][]byte and signed pending frame
embedding ciphertext cannot merely raise JSON or CLI size cap.

1. Implemented unexported isolated nexttrust material primitive. Given explicit
workspace/scope, declared positive uint64 size bounded by existing
CandidateCreationBudget.MaxMaterialBytes/MaxChunks <=4096 and
MaxPlanBytes and actual chunk/pack budget; not a writer authorization
or standalone publish proof. Use existing nextcandidate.SealPack
normative Material kind AES256-GCM with existing AAD, fresh random
nonce, independent candidateOpenPack. One DEK per material, never
exposed in CLI/UI or written to storage; internal BlobMaterial used
only later in encrypted Changes. Reuse chunk size fixed4MiB, one
plaintext read scratch at a time, SHA256 running aggregate. Cipher
pack may allocate several bounded-size buffers inside canonical
codec; do not claim literal constant one-copy heap. Spool interface
receives only encrypted pack + exact SHA256 ObjectID; untrusted
independent readback verifies canonical Pack bytes, exact object ID,
workspace/scope/kind, AEAD, plaintext exact length/order and total
SHA256. No raw plaintext/DEK on disk; no remote access. Error returns
no material proof, clears transient plaintext/DEK and may leave
unreferenced synthetic ciphertext; cleanup separate, never claim
rollback of untrusted spool. Existing no-stream path unchanged.

Reader contract: bounded exact chunk read, tolerate n>0+EOF only when
exact total declared length; reject premature EOF and n>0 non-EOF
even if total reached; check extra byte or exact EOF after final data;
reject zero progress after explicit finite retries, invalid reader n,
context cancellation at boundaries, any overflow or chunk/plan cap.
Never sign or publish on partial input, never truncate. Empty blob
rejected per existing contract (inline empty separate).
Independent verification may reopen all spool objects once, bounded
one selected chunk, no new key derivation/protocol cryptography.
Local actual fixture file store private t.TempDir mode0600; only
synthetic encrypted content. Boundary tests 4MiB-1/4MiB/4MiB+1 and
multi-chunk, wrong scope/ID/kind/digest/AEAD/missing/truncated chunk,
bad declared size/nonEOF/zero progress, budget and abort. Explicit
fixture MaxPackBytes >= 4MiB+norm header overhead, no production cap
increase. Measure synthetic generated reader and actual local spool
for 8/32/64 MiB under same Go/process settings, peak RSS and max heap/
I/O totals; no large whole input in memory. Report codec bounded
allocations and current transport limitations honestly.

2. After primitive proof only: descriptor-only root authoring,
bounded exact object source (no []byte whole bundle), independent
manifest digest/size/root reconstruction from exact ciphertext order.
Reuse current actual member role/base/causal proof before data read,
new plan separate, no normative format change. Local candidate
signed streamed pending body binds exact semantic/physical refs,
size, original selection/position/role, ordered ciphertext object IDs
and authenticated manifest. No DEK/plain metadata/foreign filenames.
Rooted dedicated lock/ciphertext stage and readback exact, publish
only after atomic signed wrapper; crash before wrapper produces no
eligible pending intent. Retry only same ciphertext with no signer.
Unknown retains wrapper+objects; exact cleanup after independent
complete readback only; missing/corrupt/wrong owner/pos retains
review. Existing v1 signed local member pending unchanged, no
automatic migration, streamed local format explicit candidate only.
No remote delete/shared retirement. Local blob HTTP streamed reads,
exact manifest write after all chunks verified; post-accept unknown
fresh retry zero new sign and no redundant reupload on exact existing
root. Actual provider semantics not inferred from synthetic loopback.

3. CLI/file/desktop streaming transport after actual protocol
publication integrated, not simply JSON embedding bytes. User-selected
local source with explicit byte budget and only path/descriptor input
to runtime, no raw secret argv/log; stdin and local path dev contract
separate. Product cold discovery/secure state/runtime remain distinct.


## Actual final isolated primitive evidence

- Actual synthetic private disk spool t.TempDir, only canonical encrypted Pack objects. Existing normative AES-GCM Pack author and independent opener reused; independent stage readback checks exact object digest, workspace/scope/kind, AEAD and ordered plaintext hash after complete declared input/EOF. No signed member plan, locator, owner binding, outbox, writer authority or remote write. Failed stage may leave unreferenced ciphertext; no cleanup/durability claim.
- Actual boundaries 1 byte/4MiB−1/4MiB/4MiB+1/8MiB/8MiB+17 yielded 1/1/1/2/2/3 encrypted packs, each re-read by independent verifier. 1-byte pack86B, exact4MiB pack4,194,392B; 8MiB+17 encrypted8,388,886B. Positive repeated exact full digest verified (distinct chunk positions), negative reordered/digest/short-final-reused/corrupt/AEAD/wrong scope/missing/truncated readback, input size/extra/non-EOF/no-progress/malformed read count, cancelled midstream, spool failure, aggregate/per-chunk budget and uint64 overflow all reject without material proof.
- Focus normal initial0.900s; refactored final race7.096s, lint0, vet/archlint. Full exact gate separate in PR evidence.
- Reproducible comparison: Go1.27.5 linux/amd64, fixture-tag test binary SHA256 18e6a3e9bc6201984b024985d8ecbc1f9001a418bdceedd2e53d2a78d60a7a76. Run one fresh process per benchmark size/mode with -test.run=^$ -test.bench=^BenchmarkCandidateStreamedMaterial/64$ -test.benchtime=1x -test.count=1 or BenchmarkCandidateBufferedMaterialComparable; CPU6, GOMAXPROCS1, GOEXPERIMENT=runtimesecret, GOGC25/GOMEMLIMIT800MiB, separate owned temp spool. Each uses identical generated plaintext and independently computed expected SHA256 checked in result; same actual ciphertext spool and independent full readback. Baseline existing buffered material helper receives full generated byte slice, retains all ciphertext packs until writing them, releases before independent verification. Process maxRSS captured with Linux wait4 for each child; 3 repetitions per size, reversed mode order on second repetition.

| Generated plaintext | Buffered maxRSS KiB | Streamed maxRSS KiB | Median reduction |
|---|---:|---:|---:|
| 8 MiB | 37,884 | 30,996 | 18.18% |
| 32 MiB | 100,520 | 34,952 | 65.23% |
| 64 MiB | 170,012 | 35,288 | 79.24% |

Streamed peak samples across all 8/32/64 MiB: 30,076–35,792 KiB. GOGC100 sensitivity at 64MiB (two pairs, same GOMEMLIMIT): buffered216,632/216,748 versus streamed39,264/46,860 KiB; midpoint reduction80.13%. These are local primitive controlled-fixture process peaks, not an exact universal memory cap. Logical descriptor inventory grows with chunks; fixed-size crypto/codec buffers dominate here.

64MiB GOGC25 total allocated bytes/op median634,789,920→571,878,376 (~9.91% reduction); substantial aggregate allocations remain. GOGC25 median ns/op buffered→streamed: 8MiB83.0→88.2ms, 32MiB321.4→318.5ms, 64MiB886.5→1009.1ms; GOGC100 64MiB measurements differ and host timing was variable. No speed improvement claim. The measured benefit is peak residency only, not fewer HTTP operations or a production file transfer guarantee. Stage descriptor, signed intent and actual publication/integration must be independently designed and verified.
