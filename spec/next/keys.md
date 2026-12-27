# Next protocol: membership and key distribution (draft)

Status: design draft for the maintainer's review. This is the only
membership and key mechanism of the next protocol, for one person as for
thousands; [README.md](README.md) and [protocol.cddl](protocol.cddl) have
no other. The model is
[next_keys.qnt](next_keys.qnt); the cost targets are in
[performance.md](performance.md).

## Why

Measured on main 3deef56 with the real application against an in-memory
store (scratch test, 2026-12-19): every Control holds the whole roster
(about 4.7 KB per device) and every Keys object one age wrap per reader
(about 1.9 KB). With 1,000 devices in genesis and 10 later admissions, one
admission downloaded 99 MB, one write 152 MB, and a device 10 changes
behind 46 MB. Admissions and writes fetch every Control since genesis
again (twice and three times), so a team built one person at a time costs
gigabytes per write at 1,000 devices. The nightly perf job puts all
members into genesis and does not see this.

A flat member list and keyset per Anchor would have the same shape: each
membership change would write O(devices) (about 27 MB per scope at 3,000
devices), keep it forever, and a device that comes back would replay it
for every Anchor on its path. So the next protocol has no flat member
list or keyset at all.

Goals of this document:

- A membership change costs O(log N) bytes in key material and O(1)
  roster pages, never O(N).
- A device that slept for years catches up in O(log k) records for k
  missed Anchors plus O(log N) key records, independent of how much
  happened.
- No new cryptographic primitive and no new trust: standard HPKE from the
  Go standard library, age as today, one Authority per scope as today.
- Daily operations take a constant number of network round trips.

## What we take from the literature

| Source | Taken | Not taken, and why |
| --- | --- | --- |
| LKH (Wong, Gouda, Lam 1998; RFC 2627) and its repair rLKH (Panjwani, TCC 2007) | A key tree held by one key manager (here: the scope Authority). On every change, fresh independent secrets on the changed path, each encrypted **only under its children's current keys**. The group secret is a sink. With an IND-CPA cipher and an acyclic key graph this is proven secure against adaptive corruptions; a larger arity gives a better bound. | Original LKH's login rekey (new key under the old group key): Panjwani shows it is unsafe. |
| TreeKEM / MLS (RFC 9420) | Tree math, path secrets turned into key pairs with HPKE `DeriveKeyPair`, binding every encryption to its position (`info`). | Member self-updates, a delivery service that orders commits, epoch ratchets for forward secrecy: enbu stores data for current readers and has one key manager per scope. |
| Tainted TreeKEM (Alwen et al., S&P 2021) | Each node records which device made it; when that device stops being trusted, every node it made is made again. | Blank-free tree bookkeeping for many committers: only the Authority commits here. |
| Quarantined-TreeKEM (Chevalier et al., CCS 2024) | Detect inactive members from public state and stop them being a liability. | Secret sharing of quarantine keys among members: enbu has no always-online members, and a device's key never weakens the tree by staying unchanged. |
| FR-CGKA (Alwen, Mularczyk, Tselekounis, CRYPTO 2023), DMLS draft | Concurrent key changes are resolved deterministically; the losing branch's secrets count as known to its maker. | Keeping old epoch secrets for fork replay: the losing branch's Commits are imported like other late edits instead. |
| Skip chains (CHAINIAC, USENIX Security 2017), Certificate Transparency consistency proofs | Back links to `seq - 2^i` so a verifier reaches an old pin in O(log k) signed records. | Collective signing: one Authority signs. |

No maintained Go MLS library fits: `github.com/emersion/go-mls` is
untagged, unaudited and has no post-quantum suite, and OpenMLS and mls-rs
are Rust (cgo would break the reproducible builds). MLS as a whole would
also bring the parts listed as not taken. The tree is small (one data
structure and two operations), so it is implemented in enbu on top of
`crypto/hpke` and verified as described under Verification.

## Records

### Person, device card and roster

A **person** groups the devices of one human. Rights, names and suspensions are
stated per person and device in the scope's roster.

A **device card** is the immutable, content-addressed public part of a
device: its signing key and its age recipient, nothing else (about
4.7 KB). It carries no name: the self-declared name travels in the
join request to the scope's Authority, and the final name lives only in the
encrypted roster, so a storage reader who follows a seat to a card learns
keys, not who holds them. Cards are fetched by digest and cached forever. A device
needs another device's card only to verify that device's signature (the
first Commit it reads from it) or, for the Authority, to wrap to it.

The **roster** of a scope is split into pages of at most 64 persons,
sorted by person ID. A page lists, per person: name, rights, leaf position
in the scope's tree, and per device its device ID and the state (`active` or `suspended`). A page is about 15 KB for
64 people with three devices each. The Anchor names a **roster index**:
the ordered list of pages, each with the lowest person ID on it as a fence
(about 130 bytes each with its page key, about 2 KB for 1,000 people), so a device picks
its own page without opening the others. Each page is encrypted under a
**page key** of its own, drawn fresh whenever the page changes; the index
is encrypted under the scope data key and carries each page key sealed
under that data key (counted above). A change rewrites one
page and the index. When the data key changes (any refresh), only the
index is written again, resealing every page key; unchanged pages are
shared by digest across Anchors and stay cached, and a device that holds
only the current data key still opens every page. A removed person keeps
the page keys of pages it already read, which hold nothing new to it; any
page changed after its removal has a page key it never sees.

The Anchor also names a plaintext **seat index**: pages of at most 64
`(device ID, leaf position)` pairs sorted by device ID, behind
an index of first-card fences (about 2.5 KB for 1,000 people with three
devices; a page is about 3.7 KB, and a device reads the index and one
page, or neither when unchanged). Device IDs are random, so a person's
three devices usually sit on three pages and every addition or removal
rewrites three: with 256 seats a page that was about 40 KB per change at
1,000 people, more than everything else it writes, and with 64 it is
about 11 KB (spec/next/loadsim; 64 is within 5 % of the best page size at
1,000 and 10,000 people). A suspended device keeps its seat with no leaf.
This is how a device that holds no current data key yet (its first sync,
or its first sync after a refresh) finds its leaf; it cannot read the
roster until it has climbed.

### Device identity

A device has one identifier, its **device ID**: SHA-256 of its device
card. A Recovery Code key has a card too and is named the same way. Every
record uses it, and nothing else names a device: a signature's `signer`,
`commit.author`, `origin.author`, the Snapshot's `candidate.author`, the
Grant's `authority`, seats, seed wraps, `made-by`, recovery seals and
join requests. The Root carries its signers' cards whole, so it
verifies on its own. A verifier fetches a card by its ID (cached
forever), checks the signature with the key in it, and finds the
device's rights through its seat (device to leaf), the leaf's person and
that person's roster page by the fences: a few fetches, all cached by
digest, never a scan of the roster. A suspended device has no leaf and so
no rights.

### Key tree

Each scope has a 4-ary tree whose leaves are the persons with `read` in
that scope (arity below).

- **Person key.** The Authority draws a 32-byte seed and derives an HPKE
  key pair (`MLKEM768X25519`, X-Wing) with `DeriveKeyPair`. The leaf
  record holds the public key and the seed age-wrapped to each active
  device of the person (hardware or keyring identities, as today).
- **Node.** Every interior node has a fresh 32-byte secret, the key pair
  derived from it, and per present child one HPKE `Seal` of the secret to
  the child's public key. The `info` of every seal binds
  `"enbu.tree.v1" || workspace || scope || generation || level || index || child slot`,
  where generation is the one the record was sealed in (stored in it):
  a subtree that did not change keeps its records and their generation.
- **Root.** The root has a secret and no key pair. The scope data key is
  `HKDF-SHA-256(root secret, info = "enbu.data-key.v1" || workspace || scope || generation)`.
  The root secret and the data key never encrypt another tree secret
  (sink).
- **Taint.** Every leaf and node records `made_by`, the device that drew
  its secret.
- **Suite.** Every seal is HPKE base mode with KEM `MLKEM768X25519`, KDF
  HKDF-SHA256 and AEAD AES-256-GCM, all from `crypto/hpke`. The wire
  shapes (`keys-head`, `roster-page`, `tree-node`, `tree-leaf`,
  `path-index`, `seat-index`, `join-request`) are in
  protocol.cddl.
- Node records are packs, content-addressed and referenced from their
  parent and from the Anchor (`tree`), so an unchanged subtree is shared by
  digest across Anchors.

A device reads its leaf position from the seat index, fetches the root and
the depth-many nodes down to its leaf (one round trip per level, or one in
all through the path index below), opens its seed with its own identity
and climbs: about 1 age open and 5 HPKE opens at 1,000 people. It needs
nothing older than the current tree, however long it was away. The leaf
names the person; with the data key the device then reads its own roster
page through the fences (its rights and names).

To spare round trips, the Anchor also carries a **path index**: the node
references of every level above the 64-leaf subtrees (none up to 256
people, 4 at 1,000, 84 at 10,000), then one reference per subtree of 64
leaves, each to a page listing that subtree's node references (about
1 KB). The index is about 0.7 KB at 1,000 people and 8 KB at 10,000. A device reads the
index and its page, then asks for its whole path in one parallel batch at
any depth; a change rewrites the index and one page (the upper nodes it
changes are on its path, which the index is rewritten for anyway).
The seat, path and roster indexes are the only records that grow with N
(one entry per 64 people, rewritten whole): performance.md counts them
and why they stay one level.

**Arity.** Removing a person refreshes the depth-many nodes on its path,
each sealed once per child, so a removal costs about
`arity × ⌈log_arity N⌉` seals (one X-Wing seal is about 1.1 KB):

| Arity | Depth at 1,000 | Seals per removal at 1,000 | Depth at 10,000 | Seals at 10,000 |
| ---: | ---: | ---: | ---: | ---: |
| 2 | 10 | 20 (≈ 22 KB) | 14 | 28 |
| 4 | 5 | 20 (≈ 22 KB) | 7 | 28 |
| 8 | 4 | 32 (≈ 35 KB) | 5 | 40 |
| 16 | 3 | 48 (≈ 53 KB) | 4 | 64 |

The product is smallest at 3 to 4. A larger arity makes the tree
shallower, but the path index fetches the whole path in one round trip at
any depth, so depth costs only HPKE opens (well under a millisecond each).
A blank (vacated) node is replaced by its children in its parent's seals,
which grows with the arity. rLKH's bound improves with arity but stays
polynomial at depth 5. Hence 4.

Measured 2026-12-19 (Go 1.27.5 `crypto/hpke`, X-Wing + HKDF-SHA384 +
AES-256-GCM before the move to SHA-256, which changes neither sizes nor
cost measurably; one core of a 4-core cloud VM, `GOEXPERIMENT=runtimesecret`):
node key from its seed 0.13 ms, one seal 0.17 ms, one open 0.13 ms; a
seal is 1,168 B and a node public key 1,216 B, so a node record is
`arity × 1,168 + 1,216` B. Per removal, the Authority makes depth node
keys and `arity × depth` seals and writes depth node records; a member
downloads the same records (a node carries all its children's seals) and
does depth opens and depth key derivations:

| Arity | Node record | 1,000 people: Authority CPU / member CPU / bytes | 10,000 people: Authority CPU / member CPU / bytes | Full refresh at 1,000 (distrust) |
| ---: | ---: | --- | --- | --- |
| 2 | 3.5 KB | 4.7 ms / 2.6 ms / 35 KB | 6.5 ms / 3.7 ms / 49 KB | 999 nodes: 0.47 s, 3.4 MB |
| 4 | 5.8 KB | 4.0 ms / 1.3 ms / 29 KB | 5.6 ms / 1.8 ms / 40 KB | 333 nodes: 0.27 s, 1.9 MB |
| 8 | 10.3 KB | 5.9 ms / 1.1 ms / 41 KB | 7.3 ms / 1.3 ms / 52 KB | 143 nodes: 0.21 s, 1.5 MB |
| 16 | 19.4 KB | 8.4 ms / 0.8 ms / 58 KB | 11.2 ms / 1.1 ms / 78 KB | 67 nodes: 0.19 s, 1.3 MB |

CPU is milliseconds at every arity, so bytes per change decide: 4 is the
smallest at 1,000 and 10,000 people (binary ties only at 10). 16 halves
the member's CPU but doubles every change's bytes; the rare full refresh
favours larger arities by less than the everyday changes cost them.
Request counts and round trips do not depend on the arity (path index).
The 4-ary choice stands.

### Recovery Codes

A Recovery Code is a Root signer, not a person, so it has no leaf. The
keys-head carries `root` (the newest Root the publisher knew) and
`recovery`: the current tree root secret sealed (HPKE, the same suite) to
each recovery-signer of that Root whose scopes include this scope. Which
code keys are required, optional and excluded is stated with the
keys-head in protocol.cddl: a code key that a Root up to max(the pin,
`root`) removed is never sealed to again. A refresh writes these seals again with the root, at most a few
per scope. With the root secret the code opens the data key and, through
the roster index, every page, like any device.

## Operations

All operations are done by the scope Authority and published in one
Anchor. "Refresh path(x)" means: draw fresh secrets for every node from
`x`'s parent to the root, derive their key pairs, and seal each new secret
to every present child's **current** public key; increment `generation`.

| Change | Roster | Tree |
| --- | --- | --- |
| Add a person | write their page | new leaf (new person seed), refresh path(leaf) |
| Add a device to a person, or resume a suspended one | write their page | new person seed for its active devices, refresh path(leaf); a person that left the tree gets a new leaf. The device opens nothing from before it was added or from while it was paused |
| Remove or suspend a device, device lost | write their page | new person seed for the remaining devices, refresh path(leaf) |
| Remove or suspend a person | write their page | delete the leaf, refresh path(old position) |
| Writer change only | write their page | none |
| Several changes in one Anchor | each page once | refresh the union of paths once |
| A device that made nodes is no longer trusted (Authority device removed, lost, or its Grant ended without a normal handover) | — | new person seed for every leaf it made, refresh every node it made and their ancestors (in practice the whole tree once) |
| Normal handover between trusted Authorities | — | none required; the new Authority may refresh the whole tree at its first Anchor |
| Two Authorities raced (concurrent Grants of one term) | — | the winner (README, Trust plane) refreshes every node the loser made; Commits under the loser's Anchors are imported like late edits |

Every change above that takes a device or a person out of the tree
(removal, suspension, a lost device, a distrusted Authority device) is a
reader removal in the sense of the README (Cut), and so is the rekey of a
Recovery Code replacement: the new data key at once, then every current
value of the scope encrypted again over the following Anchors. That is
O(live bytes) per scope, shared by every removal made before it finishes.
The admin screen shows the size before a pause or removal ("about 3.2 GB
will be encrypted again") and offers to pause several devices together.
Adding a person or a device, resuming and writer changes re-encrypt
nothing.

Rules that the model checks (next_keys.qnt):

1. **Children only.** A new secret is sealed only to the current public
   keys of its children, never to its own previous value, to its parent or
   to the root (Panjwani's repair of LKH).
2. **Fresh and independent.** Every refreshed node gets a new random
   secret; no secret is derived from another.
3. **Join refreshes the path.** Adding a person, adding a device to a
   person and resuming a suspended device each draw a new person seed and
   refresh the path, so the device cannot open any earlier generation's
   data key, nor one from while it was paused. Old data keys reach a
   device only through an explicit history grant.
4. **Removal refreshes the path and the person key.** The removed person
   and the removed device can open no secret of the new generation.
5. **Taint.** A secret made by a device that is no longer trusted is never
   part of the current tree.
6. **Present state suffices.** Every active device can derive the current
   data key from the current tree alone.

## Suspending idle devices

Suspension is an admin's decision, made by hand (decided 2026-12-19):
nothing expires by itself, and there is no lease or renewal record.

- An admin picks devices to suspend (several in one Anchor). The roster
  marks them `suspended` and the tree treats them as removed (new person
  seed; a person with no active device leaves the tree).
- To help pick, the admin screen shows per device the date of its last
  Commit the admin's device has seen. A device that only reads shows none;
  enbu learns nothing more about use, on purpose.
- A suspended device that comes back sees "this device is paused; an
  administrator has been asked to resume it", and publishes a
  signed **join request** for each scope it was paused in: the same
  record a new device sends (protocol.cddl `join-request`), with the same
  comparison code shown on both sides. It holds no current data key, so the request
  is signed and only its name is encrypted (to the Authority); it carries
  no secret, only its card, its seat's pause ID (16 random bytes the Authority draws when it suspends
  the device, kept in the seat until it is resumed, however many Anchors
  follow). The code is derived from its device ID. An admin approves it in the same banner as a
  join. The device keeps its keys and its local state; the approval draws
  a new person seed and refreshes the path (Operations), so it opens
  nothing written while it was paused unless a history grant says so.
- Removal stays a separate, explicit decision.

Threat model: an abandoned laptop, a discarded disk or an old backup of a
device cannot read anything written after an admin suspends the device.
Until then it reads like any member: suspension needs an admin to notice,
and a lost or stolen device is removed, not suspended. Resuming always
needs an admin's approval, matching the invariant "revoked rights never
return without explicit re-approval". The plaintext tree and seat index
reveal to storage readers which device cards hold `read` in the scope, how they group into persons,
and which cards are suspended; names and rights stay in the encrypted
roster. A join request with a pause ID reveals that a suspended device asked; an
approval needs the matching code; the request names the seat's pause
ID, and is approved only while the device's current seat still holds it,
so a request from an earlier suspension is
stale and dropped after a resume and a new suspension; an admin who did
not expect it declines.

Beginner UX: nothing to do while devices are used, and nothing happens
behind anyone's back. The two screens are the existing join banner (now
also for resumes) and the admin's device list, which shows each device's
last Commit date and a "pause" action beside "remove".

## Catching up

This is the only way a device moves its pin, whether it missed one
Anchor or thousands (a new device is the case with no pin: it skips steps
2 and 4). A device that missed k Anchors:

1. Finds the newest Root, Grant and Anchor by name: it probes the next
   name, as every sync does, and when that exists probes seq + 2, 4, 8
   and 16 in one batch, then 32 to 256, and so on, then narrows the gap
   sixteen ways per batch: about ⌈log₂ k / 4⌉ + ⌈log₁₆ k⌉ round trips.
2. Verifies the newest Anchor and follows its **skip links** back to its
   pin: an Anchor at seq n carries the statement IDs of the Anchors at
   n - 1, n - 2, n - 4, ... within the term, so the pin is reached in at
   most ⌈log₂ k⌉ + 1 signed records. Which records those are follows
   from the pin's seq and the newest seq alone, so the device fetches
   all of them by name in one batch and then checks that each one's skip
   link names the next (names find records; links prove them). The batch
   is at most ⌈log₂ k⌉ + 1 names, so storage cannot make it fetch more;
   an Anchor whose link check fails is dropped, and the walk goes on
   from the last verified Anchor by its links, one record at a time, as
   main verifies a parent before fetching its children (#1049). At each Anchor it takes the skip
   that lands lowest but not below its pin's seq, so it lands exactly on
   that seq: on its pin (accept), on another Anchor there (a fork,
   reported and halting like any other), or, across terms, not on the
   pin's term and seq at all (the base skips the pin: review).
   `next_catchup` checks that this accepts exactly the descendants of the
   pin, reports a fork only where one exists, and stays within the bound. Across terms it follows the Grant
   chain one Grant per term, since each Recovery-only Grant needs its own
   review: O(t) records for t terms crossed (terms are rare; a returning
   device usually crosses none).
3. Reads the current seat index and its own seat page, its tree path
   (one batch through the path index; a device with a pin asks for the
   path of the leaf it had together with the seat page, and again only if
   the seat names another leaf), climbs to the data key, then reads
   the roster index and its own roster page.
4. Does not read the roster of intermediate Anchors. It
   keeps every revocation it saw before sleeping (its pinned roster) and
   refuses any of those devices, like a new device's starting point
   (README, Discovery and cache), unless the current roster lists the
   device active with an `approval` value other than its baseline: each
   (re)approval draws a new one, so an explicit re-approval is visible
   without replaying the Anchors in between. The baseline is the value it
   pinned (kept, with the device ID, for every device it saw revoked)
   or, after a handover with no verified path from its pin (the Grant's
   base skips the pin), the value in that term's first Anchor, because an
   addition on the way re-approves nobody (README, Trust plane); an
   emergency term's first Anchor is the Root-approved membership itself.
   Needing review is a separate question: a Recovery-only Grant whose base
   descends from the pin is reviewed, but its path is verified, so the pin
   stays the baseline and a re-approval on that path counts. The intermediate Anchors were signed
   by the same Authority chain it verifies. `next_keys` checks this as
   `catchUp`: the answer equals that of replaying every Anchor, and
   comparing with the pin across a reviewed handover, or keeping the value
   on resume, is caught.

If it was suspended meanwhile, its seat in step 3 has no leaf, and it goes
to the join request without downloading anything else.

## Round trips

Bytes matter less than waiting. The targets in performance.md are stated
in round trips (RTT) as well as requests and bytes:

- Every independent fetch of one step is issued in parallel, bounded:
  at most 16 name probes (small manifest GETs over one HTTP/2 connection)
  and 4 object transfers outstanding, the waves of four in which main
  already reads independent pages (#1017); ciphertext held until verified
  stays within that bound. A step of n fetches then costs
  ⌈n / limit⌉ RTT, usually one. Probes and reads are one GET each, never
  a HEAD first: the size comes with the body (#1043).
- Immutable objects (cards, pages, nodes, packs, Commits) are cached by
  digest in local state and never fetched twice. Only names (tags) are
  looked up again.
- No head hints: the next names are probed in parallel, and a device far
  behind probes four doublings per batch, then narrows sixteen ways per
  batch, and fetches its whole skip path in one batch. At 1,000 missed
  Anchors that is 12 round trips in all instead of 28 one by one
  (spec/next/loadsim, with the bounds above). "Sync with nothing new"
  is the parallel probes plus the Inbox listing: 2 RTT.
- A step whose inputs are known in advance (path index, roster pages,
  device cards of new Commits) is fetched in one batch.

## Verification

| Layer | Tool | What |
| --- | --- | --- |
| Tree secrecy, taint, suspension, catching up | Quint `next_keys.qnt` (simulation and, for small bounds, Apalache) | Symbolic knowledge closure: who can open which secret from every wrap ever published; the six rules above as invariants; catching up by `approval` agrees with replaying every Anchor (`catchUp`), across a reviewed handover too; mutants that drop a rule must be caught |
| Catching up | Quint `next_catchup.qnt` | Skip-link walk accepts exactly the pin's descendants, reports forks only where they exist, stays within ⌊log₂ k⌋ + 1 records |
| Wrapping and removal | Tamarin `next_tree.spthy` | Secrecy of the new root secret against a removed person who keeps every old secret, the taint rule against a distrusted maker, join secrecy; unbounded sessions (proved) |
| Implementation against the model | Go model-based test | Replays Quint traces (ITF) through the real tree code and compares who can open what |
| Primitive | Go standard library | `crypto/hpke` (RFC 9180, X-Wing hybrid), `crypto/hkdf`, `crypto/rand`; age as today. No custom cryptography |
| Cost | `test/perf` with a latency and bandwidth model | Membership growth one person at a time, dormant devices returning after k changes, request and round-trip budgets that fail CI when a cost grows with history |

## Open questions

- Whether the roster is per scope (as here) or per workspace with
  per-scope rights. Per workspace would share pages across scopes but
  needs one Authority for the whole workspace roster.
- Whether a new Authority refreshes the whole tree at every normal
  handover (simpler rule, O(N) once per handover) or only when the old
  Authority is distrusted (cheaper).
