# Isolated positional path-index slice on the revised next protocol

This is an independent next-protocol candidate, not current product
activation. The updated CDDL is used without modification: path index
has positional upper levels and page references, each page contains the
interior nodes of its 64-leaf subtree. For shallow trees the page includes
the signed root. The leaf is fetched separately through the last
authenticated parent seal, as the load simulator actually does.

The initial normative codec preserves exact array ordering and null
node positions, rejects the older sparse tuple format, checks local
byte/item/depth limits and fails closed on missing selected positions.
The selected index only supplies hints. Actual node/level/index/
generation/authority and parent seal checks remain mandatory; a page
digest does not prove ownership or authorization.

The explicit positional reader has a bounded concurrent batch of at most
31 interior object reads and at most 64 MiB aggregate caller budget.
Only supported local sources and explicitly forwarding wrappers can
batch; the loopback HTTP transport explicitly declares concurrent read
safety and undeclared transport implementations receive zero requests. unsupported wrappers return a typed error rather than silently
using a serial path. The exact OCI manifest cache is synchronized per
operation; no duplicate same-root manifest fetch and no cross-operation
cache. The next leaf is fetched after the verified parent walk.

Actual optional single-owner genesis authoring produces the positional
root page and index and verifies it through fresh local OCI publication.
The same-depth admission author uses complete authenticated roster
inventory's cached dense-subtree cardinality plus bounded verified
additions, an exact prior index/selected page and the actual newly
authored tree path. It changes only the selected page and index,
including the next contiguous page boundary. Independent verification
derives node IDs from actual recipient parent-seal path evidence and
checks the exact projected next index, binding unchanged refs and the
changed page. It does not accept a caller-supplied path assertion.

Empty-subtree ordinal holes remain unsupported; explicitly fail closed.
A bounded single-depth growth proof is described below. Existing legacy direct/sparse
candidate paths remain distinct until their other service operations
are ported. No current-app registration, durable positional mode,
automatic recovery/shard/discovery migration, production latency
claim or live GHCR write. Actual local request counts and HTTP overlap
are not the simulator's RTT estimates.


Initial local evidence (1000→1001 same-depth admission): actual total
GET 16 manifests /121 blobs, versus earlier explicit direct fixture
16/111, and 22 uploaded objects versus 21. The extra path page/index
work is not a request-count improvement; the aim is parallel interior
node fetches with unchanged exact trust checks. The same-fixture reader
comparison is measured separately rather than inferred from model RTT:
1000-person reader GET 6 manifests/45 blobs (direct) vs 6/48
(positional), 128-person reader 6/157 vs 6/160. The added three
reads are one index and two selected pages. The actual HTTP barrier
requires all four interior-node requests in each of the two depth-five
reader/writer batches to arrive before releasing them; all eight
arrived, peak overlap four. This is actual local concurrency, not an
end-to-end latency guarantee. Selected-node missing/corrupt HTTP
fixtures fail closed (3 manifest and 13–14 blob GETs, cancellation
dependent, no writes). The 64→65 page append is independently
verified, as is 1000→1001 within one page. All newly introduced
control objects consumed by readback; incorrect selection and retained
routes fail closed.


## Full old-capacity boundary: single depth growth

This independent extension accepts exactly one level of growth at the
old four-ary capacity, with complete authenticated dense prior ordinal
cardinality and exact prior signed references. Arbitrary depth jumps,
missing ordinals and overflow remain unsupported. The existing
independent tree-growth verifier checks the promoted old root, its
previous root child seals and the fresh target chain. The positional
verifier then derives the promoted ID from the actual checked new root
slot 0 and the target IDs from the authenticated recipient path. The
author instead derives the same IDs from the actual introduced tree
node bytes and exact coordinates, generation and authority.

For depth 1→2 and 2→3, the previous root page is rewritten with the new
root and promoted old root; old child rows move one level deeper.
At depth 3→4 the old root page becomes page 0 of the new level with
only its root ref replaced by the promoted node; add a new page 1.
At depth 4→5 and higher, existing page payloads and their exact IDs are
unchanged; prepend the new upper row, shift prior upper rows and append
the next contiguous page. This does not assert storage availability of
retained roots or authorize GC, and the immutable prior arrays are
not mutated.

Actual synthetic loopback OCI publication and independent authority,
recipient and continuing reader readback, with old roots preseeded:

| Admission | Depth | New control objects | HEAD/POST/blob PUT each | Manifest PUT | Total independent readback GET manifest/blob |
| --- | --- | ---: | ---: | ---: | --- |
| 4→5 | 1→2 | 12 | 18 | 3 | 16/82 |
| 16→17 | 2→3 | 13 | 19 | 3 | 16/101 |
| 64→65 | 3→4 | 15 | 21 | 3 | 16/156 |
| 256→257 | 4→5 | 17 | 23 | 3 | 16/104 |

All four have exact live/history 1/1 and all introduced control
objects independently consumed. Separate pure projections depth 1–5
assert expected rows, retained page IDs, old-root mismatch, immutable
prior wire and hole/capacity/overflow rejection. Wrong Join nonce,
explicit leaf, identity, and missing prior routes fail closed. These
are individual local synthetic fixture counts, not real provider
latency or a whole-lifecycle performance target. No product
activation, durable positional membership or provider writes.

## Explicit positional same-key ordinary Cut and durable issuance

This later isolated candidate extension permits ordinary Commit creation,
first Cut and subsequent bounded/incremental same-term unchanged-key
Cuts on the explicit positional mode. The existing exact Root,
Generation, Roster, Seats, Tree and Paths equality gate remains. The
initial authenticated scope opens the actual selected positional page
and parent seals; its scoped role proof is retained only within that
same in-memory unchanged-key verification. A fresh resumed service
reconstructs its prior proof by actual readback from exact retained
genesis/pinned roots, not the saved pin alone. Ordinary Cut introduces
only its signed Anchor control object, no new path packs, and preserves
independent whole-Commit replay, coverage, history and material checks.

Actual local only tests:

* Authored genesis→Commit→first Cut for 25 byte inline and 4,194,321
  byte chunked value. Independent fresh readback GET 9 manifest /23 blob
  and 9/25 respectively; retained selected path index/page read verified.
* Actual second Cut with two material versions (4,194,321 /4,194,320
  bytes), prior history page carried byte-for-byte, exact independent
  old/new version hashes and Coverage, two chronological history pages.
  Four separated publication groups: HEAD47 POST35 blobPUT35 manifestPUT13;
  total GET manifest35/blob87 across the actual test.
* All seven existing first publication interruption boundaries (before
  and after accepted Snapshot, Coverage, Anchor; actual fresh readback
  failure) also tested in explicit positional mode with exact staged
  pending and pin; fresh service retry, no stale-generation write, no
  repeat publication after completed retry.
* Second durable Cut after accepted Coverage response fault: restart
  wrong mode and intercepted actual old selected PathPage HTTP GET
  fail before publication, exact pin/pending preserved, then fresh
  successful retry. Sibling conflict, stale generation and rollback
  remain rejected.
* Actual retained three-Cut history, incremental fourth after accepted
  Anchor response fault with a reconstructed prior receipt, current
  pinned read, and fifth update preparation (not fifth publication).
  Loaded local pin cannot mint a proof. Independent correctly signed
  successor with changed Paths is rejected, not treated as ordinary Cut.
  Old direct/sparse candidate tests remain as previously supported.

No default product/CLI/GUI registration, new persisted schema, signed
admin/routed positional store, membership removal or arbitrary tree
hole policy, durable post-GC cold discovery, real provider traffic, or
performance guarantee. This candidate relies on its exact old owned
control roots; current fixture is not a GC/liveness proof.

## Explicit positional public scale authority and ordinary local outbox

The public isolated authority receipt binds its actual verified path
mode in-process. Fresh reopening compares it with the explicitly supplied
initial context, and re-reads exact current signed Anchor/control/roster
and material/history. A mismatched mode is refused before local staging.
Existing direct-only signed own-read, encrypted authority, routed authority
checkpoint and pinned checkpoint witness formats explicitly reject the
positional receipt; no implicit direct restoration or new persisted
checkpoint schema. Existing signed membership service refuses unsupported
positional input before reads or signer acquisition. Plain existing local
membership outbox service is explicitly supported for this candidate.

The pending and published scale audit readers opt into bounded batches only
when their source explicitly supports concurrency. Per-operation seen maps
are synchronized independently of network I/O. All newly introduced objects
must still be consumed by actual independent checks; retained objects must
belong to exact prior verified owners with real descriptor reads. No
fallback if a transport cannot batch; no partial success if a selected
object fails. This does not make caller-supplied owner routes trusted.

Actual public local tests, synthetic data only:

* First reader admission from single-owner genesis, partial Snapshot or
  interrupted publication, independent reconstruction of prior authority,
  exact pending wire, approval/owner/unused inventory rejected; final pin
  sequence1/gen2, repeated completion no writes.
* Second distinct reader and same-person V4 device selection both survive
  interrupted publication and fresh prior reconstruction. Wrong original
  selection/approval/pending kind, mode and stale generation denied;
  actual pinned status sequence2/gen3/key generation3, live1/history1.
* Actual public plain local service 16 consecutive admissions, 17 admitted
  readers total, seq16/local gen17/key gen17, live1/history1. Individual
  service counts below include verification and publication, excluding
  initial Join preparation/author and pending preparation. This is
  authority-side verification of actual signed membership, not proof of
  every recipient's possession or successful decryption.

| Growth | Service manifest/blob GET | HEAD | POST/blob PUT | Manifest PUT | Introduced control objects |
| --- | --- | ---: | ---: | ---: | ---: |
| 4→5 | 15/69 | 19 | 15 each | 3 | 12 |
| 16→17 | 17/75 | 20 | 16 each | 3 | 13 |

Fresh separate public independent final signed readback uses the two exact
new recipient interior node IDs: HTTP barrier receives both before
release, measured overlap peak2, total GET10/52, no publication. Removing
one of those actual selected blobs prevents a receipt and preserves the
completed pin/no writes. No timing claim. Importantly this sequence has
**1,434 retained route entries at only 17 readers**: the explicit historical
route fixture is not the target scalable authenticated owner directory.
The ordinary service counts (including multiple checks) do not meet
the previous full lifecycle request bound. Future retention/owner route
design must preserve ownership and liveness proofs; no cap raising,
unowned blob shortcut or GC assumption.

No default application/GUI registration, actual GHCR traffic, production
latency or scale claim. Positional removal, routed checkpoint/recovery
and cold/GC discovery remain separate unresolved work. Existing direct
tests and old persisted formats unchanged. Deep ordinary pending audit
wrapper remains explicitly unsupported rather than silently batched.
