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
