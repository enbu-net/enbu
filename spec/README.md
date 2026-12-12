# Protocol model

The [Artifact wire specification](artifact.md) and [CDDL](artifact.cddl)
describe the version 2 repository. `artifact_register.qnt` checks atomic
delivery, replay and concurrent edits and deletes for two Artifacts. Run its
examples with `task spec/test` and check the ten fetch and delivery steps with
`task spec/bmc MODULE=artifact_register LENGTH=10`. The Go register tests also
try all 120 delivery orders of these five commits. The separate
`artifact_epoch.qnt` model checks a two-epoch admission, an explicit history
grant, partial pruning and the import of one offline edit. Run its examples
with `task spec/test` and its bounded check with
`task spec/bmc MODULE=artifact_epoch LENGTH=7`.

The `artifact_replica.qnt` model separates publication from each device's
listing, local acceptance, and observation of a management cut. It checks
lost replies and recovery of a parent and its child using new Commit IDs.
Run `task spec/bmc MODULE=artifact_replica LENGTH=9` for the bounded model.

The `artifact_lifecycle.qnt` model explores two independent outbox items
across publication, lost acknowledgment, Control forks, two epoch changes,
pruning and recovery. Use `task spec/bmc MODULE=artifact_lifecycle LENGTH=12`
to check its invariant. The deterministic Go scenarios in
`test/simulation/artifact_lifecycle_test.go` drive failures before and after
each publication boundary, restart from the durable outbox and interleave an
accepted write with a retention cut. They also retry a partial delete and
verify the replacement baseline.

`control.qnt` is a [Quint](https://quint-lang.org) model of the workspace
Control DAG (`pkg/wsp`). Apalache checks it by bounded model checking: every
history of up to N steps, from every valid genesis, with every change the
policy accepts. `control_test.qnt` runs the examples of
`pkg/wsp/control_merge_test.go` on the model, so the model and the Go code
agree on the same histories. `control_choice.qnt` adds resolutions that keep
discarded branches (`Control.Kept`, `wsp.MergeKeeping`).

Two more Quint models cover one environment over a linear history of
Controls: `keys.qnt` the key bundles (who holds which key, and which key a
write seals with), `takeover.qnt` which revisions count (write authority and
`Control.Takeovers`), each with concrete examples (`keys_test.qnt`,
`takeover_test.qnt`) that pin the counterexamples below. Two more cover the
workspace moving while writes race it: `refound.qnt` founding it again
(`Control.Successor`) and `migrate.qnt` moving it to other storage
(`Control.Storage`), with examples in `refound_test.qnt` and
`migrate_test.qnt`, and `founders.qnt` two admins founding it again at once. `join.spthy` is a [Tamarin](https://tamarin-prover.com)
model of joining: the trust root, join requests, approval by fingerprint and
key wrapping, with composite signatures and hybrid wraps, and
`succession.spthy` one of devices moving their trust to a workspace founded
again, both proved for any number of sessions against storage as the
attacker.

```bash
task spec/test                       # typecheck, run the examples
task spec/bmc                        # every history of 3 steps, safety
task spec/bmc INVARIANT=forkResolvable
task spec/bmc MODULE=control_choice NEXT=stepChoice INVARIANT=choiceSafety
task spec/bmc MODULE=keys INVARIANT=keySafety
task spec/inductive NEXT=inductiveWrite INVARIANT=keptConfidential  # one check of keySafety at every depth
task spec/bmc MODULE=takeover LENGTH=3 INVARIANT=takeoverSafety
task spec/bmc MODULE=takeover_fork INIT=initFork LENGTH=2 INVARIANT=takeoverSafety
task spec/bmc MODULE=refound LENGTH=8
task spec/bmc MODULE=migrate LENGTH=8
task spec/simulate STEPS=12 SAMPLES=20000   # deeper histories, sampled
task spec/simulate/moves                    # refound, migrate and founders, sampled
task spec/simulate/founders                 # founders only, as pull requests run it
task spec/tamarin                    # prove the lemmas of join.spthy and succession.spthy
```

Both need `quint` (`npm install -g @informalsystems/quint`) and
`apalache-mc` (a release of apalache-mc/apalache, Java 17 or later) on `PATH`.
A violation leaves the trace in `.tmp/spec/MODULE-INVARIANT/_apalache-out/`, as TLA+
and as ITF JSON. Without network access to GitHub, where Quint fetches its Rust
evaluator, pass `BACKEND=typescript` to `spec/simulate`. `spec/tamarin` needs
`tamarin-prover` (1.10) and `maude` (3.5) on `PATH`.
`.github/actions/spec-tools/install.sh DIR` installs the versions CI pins
(`tools.env`) into DIR, checked by hash; CI unpacks the same files from GHCR.

CI (`.github/workflows/spec.yaml`) runs the examples and bounded checking on
pull requests that change the models or the files below. The two Control
checks run at once, each on its own Apalache server (`SERVER=`), beside the
key check (about 1.5 minutes) and the founding check (about 2.5 minutes)
followed by the storage move check (under 2 minutes), all in about 4 minutes.
Every history of three steps of the takeover model takes over ten minutes
since it models compactions, so pull requests sample it at random
(`task spec/simulate/takeover`, 20000 histories of 8 steps in about 20
seconds) and the nightly `takeover` job checks it exhaustively. Tamarin proves `join.spthy` and
`succession.spthy` in about a minute, and every night adds the simulation. `spec/bmc` checks a copy of the
Control model bounded at one Control per step, which halves the time without
losing a history. Four steps of the Control model need more than the 16 GB of
a runner.

## What the model covers

| Model | Go |
| --- | --- |
| `Content` | `wsp.Control`: principals, bindings, and one environment: whether the Control lists it (`listed`, `Control.Envs`), its roles and its `restricted` label. An unlisted environment is answered as `policy.UnlistedEnv`: its members read and write it |
| `reads`, `writes`, `isAdmin` | `pkg/policy/default.rego` |
| `decides` | `Control.Validate`, `validateRoster`, `decideControl` |
| `authorized` | `authorizeChild`: `requiredActions`, `allow_change`, `authorizationRoster` (a change that lists the environment is judged with the roles it gives on it), `policy.CheckWidening` |
| `change` | `UpdateControl`, and any Control a principal signs: `LoadControl` accepts a child of any verified Control, so a stale or removed device publishes the same way |
| `resolve`, `mayResolve` | `ResolveFork`, `ControlView.CanResolve` |
| `merge`, `mergeBase`, `branchStands`, `unionJoin`, `intersectJoin`, `joinOK` | `Merge`, `mergeBase`, `branchStands`, `union`, `intersection`, `checkJoin` |
| `resolveKeeping`, `mergeKeeping`, `discarded` (`control_choice.qnt`) | `ResolveFork` with `KeepAccepted`, `MergeKeeping`, `Control.Kept` |

Left out: signatures and digests (ids stand for digests; the merge base breaks
height ties by the smaller id), recipients (no operation changes a principal's
key), device names, policy changes, storage moves and successors (a new
genesis the Control names: its author needs `policy.change`, as for a policy
change, which is left out too; `migrate.qnt` and `refound.qnt` model how
content follows them), more than one environment, compactions,
and SignedStates and key bundles, which `keys.qnt` and `takeover.qnt` model
over a linear history of Controls.

## Properties

`safety` holds for every history checked:

- `governed`: every Control has an admin, so someone may change the policy.
- `membersApproved`: every principal was approved by an admin on some path
  from genesis; a join brings nobody in.
- `readersGranted`: every reader was let in by a device that already read,
  whether the Control lists the environment or not. Checking `CheckWidening`
  only for an environment both Controls list, as the Go code did, fails in
  one step: an admin who is not a member gives itself the member role, or
  lists the environment with a role for itself, and the next writer hands it
  the key.
- `joinNoWider`: a join gives nobody read access, admin or membership that no
  head gave them.
- `removalWins`: a principal or admin a standing branch removed is not in the
  join.
- `revokedChangesNothing`: while some branch stands, everything a join adds or
  removes comes from a standing branch, also when the union does not decide
  and the join keeps only what the standing heads and the base keep, so a device removed or demoted on one
  branch changes nothing through another, even a fork it publishes from an
  older Control after its removal.

Two properties fail, and the traces are kept as examples in
`control_test.qnt`. Both come from the same fact: storage accepts a child of
any Control, so a removed admin can publish, from the Control before its
removal, one that removes its remover, and no signature tells that from two
admins removing each other at once.

- `forkResolvable` (`mutualRemovalLocksTheWorkspaceTest`): when the only two
  admins remove each other, no device is an admin of both heads, so nobody can
  ever join them. The Go code now reports this as `control_unjoinable`
  (`ControlView.Unjoinable`), which tells an admin to found the workspace
  again, and the desktop app recommends three admins while there are fewer.
- `revokedChangesNothingEvenMutual` (`removedAdminTakesItsRemoverOutTest`):
  when every branch is discarded, the plain merge keeps what every head keeps.
  With a third admin, a removed admin's late fork removing its remover then
  takes the remover out. The `Merge` doc's guarantee holds only while some
  branch stands.

The fix for the second, in `control_choice.qnt`: an admin of every head may
keep discarded branches, which then count as standing (union only). Its
device keeps the branch it accepted before it saw the fork
(`ControlView.KeepAccepted`), so a late fork cannot void what devices already
accepted; a device that saw both at once keeps neither, as before. Verifiers
accept the plain merge or such a choice, which gives the resolver no power it
lacks, since an admin of every head could approve again whoever the merge
dropped. `choiceSafety` (`governed`, `membersApproved`, `readersGranted`,
`joinNoWider`) holds for every history of three steps with these resolutions;
`revokedChangesNothing` is left out on purpose, since a kept branch's changes
count. In the Go code a discarded branch also breaks nobody's membership or
right to write (`countedParents`), so the remover's writes after the removal
stay valid, and so do the revisions members wrote on the discarded branch
while it was the only head they knew (`MembershipUnbroken`): whoever can get a
branch discarded would otherwise take back every write made on it.

## Keys (`keys.qnt`)

| Model | Go |
| --- | --- |
| `Bundle` | `wsp.Keys`: a key of its own wrapped for its readers and chaining its parents' keys, or an extension (`Extends`) wrapping its base's key for more readers |
| `keyHeads`, `authorCurrent` | `wsp.KeyHeads`, `wsp.KeysAuthorIsCurrent` |
| `effective` | `protocol.EffectiveReaders` |
| `write` | `protocol.PlanKeys` (reuse, extend, rotate) and `openableHeads` |
| `plant` | any bundle a device that may not read signs as a principal of any Control: `VerifyKeys` and `Keys.validate` (a key of its own lists its author as a reader) |
| `holds` | who can open a key: its author, the readers it is wrapped for, and whoever holds a key that chains it |

`keySafety` holds for every history of four steps (CI checks three) with
three devices, at most three Controls, three bundles and two revisions:

- `confidential`: nobody opens a revision unless the policy let them read the
  environment when it was written or since. A device that never had access,
  or lost it before the write, opens nothing new whatever bundles it signs.
  This assumes none of the devices that could read the revision signed a
  bundle while locked out, since one that read it can always hand on what it
  read.
- `readable`: every reader at a revision's Control holds its key.

The first check of the model found a counterexample: a member that may not
read the environment wraps a key of its own for exactly the readers, and
their next write reuses it, so the member reads what they write. It came from
the model leaving out a rule the Go code has: `Keys.validate` refuses a key
of its own whose author is not among its readers, so the author counts among
`EffectiveReaders` and such a bundle is never current. Taking the rule out of
the model brings the counterexample back in two steps; so does extending a
key after a reader was removed, or rotating to anything but the current
readers.

A second counterexample was in the Go code too, six steps deep, past the
bounded check; it showed up while proving `keySafety` inductive. A device
added as a reader by an extension, later stripped of `env.read` but kept as a
member, still holds the key. It extends the bundle beneath the one that added
it, of whose key it is not counted a reader, for nobody. That extension was
wrapped for exactly the readers by a current member, so the next write reused
it and the device read what was written after it lost access. The author of
every extension now counts among the devices that may hold the key
(`KeyHolders`, `mayHold`) even when it does not read the base key, and a head
is reused or extended only when all of them read; its wraps still count only
from a reader (`EffectiveReaders`), so a device that listed itself before it
could read is extended for, not taken as served
(`removedReaderExtensionIsNotReusedTest`, `TestPlanKeys`).

The model and the Go code are also compared step by step: `task spec/traces`
runs the model at random (2000 traces on pull requests from a fixed seed,
20000 new ones every night) and `pkg/protocol/keys_itf_test.go` replays each
write against `protocol.PlanKeys`, given what the model's writer knew (the
bundles, the heads, those it opens and those whose author is current, kept in
the ghost variable `planned`). PlanKeys must choose as the model did: reuse,
extend the same head for the same readers, or rotate. The model computes
whom each key reaches on its own, so this checks `EffectiveReaders` too. A
few traces stay in `pkg/protocol/testdata/keys-traces.json`, so `go test`
replays them without Quint; they include traces that catch PlanKeys reusing a
head whose author is no longer current.

### At every depth (`keys_inductive.qnt`)

A bounded check covers every history up to its length, and the key model's
longest history (two Control changes, three bundles, two revisions) is seven
steps, past what the solver checks in reasonable time. `keys_inductive.qnt`
proves `keySafety` for all of them: `keyInductive` holds after `init`, and
from any state where it holds (`anyKeyState`: every Control, bundle and
revision within the bounds, constrained by nothing but `keyInductive`) every
step keeps it. `keyInductive` is `keySafety` with these facts added:

- `wellFormed`: a history the actions could have built. Readers are
  principals, a bundle names only earlier bundles and existing Controls, a
  key of its own is the bundle's id and lists its author among its readers
  (`Keys.validate`), an extension carries its base's key, the author of a
  bundle held every key it chains or extends when it signed it, and a
  revision names a bundle and a Control that exist.
- `signersRead`: whoever signed a bundle could read at the Control it names
  and wrapped it only for readers there, or is counted among the devices that
  signed one while locked out (`corrupt`).
- `honestInOrder`: honest bundles name Controls in the order they were
  signed, and a revision names a Control no older than an honest bundle it is
  sealed with.
- `honestShapes`: an honest extension extends the one head for readers it
  adds, and an honest key of its own chains exactly the newest bundles its
  author opened then (`openableHeads`).
- `effectiveHold`: every device a bundle counts as a reader
  (`EffectiveReaders`) holds its key, which a write that reuses or extends a
  head relies on.

Each conjunct is checked on its own for each kind of step (`change`, `write`,
`plant`), plus the base case: 22 checks (`task spec/inductive`), each on its
own runner every night: most take 2 to 35 minutes on a runner, a write
keeping confidentiality 45 minutes to over an hour. All 22 hold (first run
on 2026-12-06).
`task spec/test` typechecks the module, and `quint run --invariant
keyInductive` samples reachable states to catch a conjunct that does not hold
at all.

## Takeovers (`takeover.qnt`)

| Model | Go |
| --- | --- |
| `current` | `AuthorIsCurrent` and `protocol.Authority.Current` (`MayWriteBetween`) |
| `vouched` | `protocol.Authority.Vouched`, `TookOver`: a listing of the revision or of one built on it counts only from the Control that took the right away (in the Go code, where the Control forks, from every Control that took it on a branch that counts) |
| `kept` | `protocol.Authority.KeptByCompaction`: a floor of a record the Control lists that counted (`current` or `vouched`) under the parent of the first Control that listed it |
| `trustedHeads` | `session.trustedHeads`: a head that does not count is set aside and its parents stand in for it |
| `change` | a Control change with `listTakeovers`, over storage as it is when the change is made, or one that lists any revisions at all: no Control is refused for its takeovers |
| `write` | any revision a principal of any Control signs, with any parents: a viewer, a stale writer, a device removed since |
| `compact` | `CompactHistory`: any principal (a policy may give `history.compact` to anyone) publishes a Control listing a record (a floor and the revisions it removes); honestly, the floor counts and the record removes what lies beneath it, otherwise any floor and any removed revisions |
| `drop` | storage deleting a revision a record removes, at any later step: until then readers still see it, and it counts for nothing (`Compacted.Mergeable`) |

`takeoverSafety` holds for every history of three steps (four before
compactions were modelled; four now run a runner out of memory) with three devices,
at most three Controls and three revisions, compactions included:

- `wroteWithRight`: every head that counts was written by a device the
  policy let write it under the Control it names.
- `lateWriteSetAside`: a revision published after a Control took its
  author's right to write never counts, whatever Control it names.
- `noResurrection`: a revision that stopped counting never counts again,
  even when its author may write again.
- `countedSurvives`: a Control change drops nothing that counted when it was
  made, as long as it and the changes since listed their takeovers honestly:
  every such head is, or is below, a head that counts now.

Checking only the Control a revision names and the current one breaks
`lateWriteSetAside`, and so does vouching for every revision; a Control that
lists no takeovers breaks `countedSurvives`. Trusting a listing from any
later Control, as the Go code did, breaks `lateWriteSetAside` and
`noResurrection` in three steps: a member who lost the right to write lists
its own late revision in another change it may still make
(`forgedTakeoverIsIgnoredTest`). Believing a record for its floor whatever
the floor was, as the Go code did, breaks both as well: a device allowed to
compact floors a late revision of a writer who lost the right and brings it
back. A floor now counts only when it counted under the parent of the first
Control that listed its record (`compactionFloorCountsTest`,
`forgedFloorIsIgnoredTest`); the model names a record by its floor, and the
Go code judges each record where it was added, so a second record for the
same floor counts on its own. A compaction keeps the revisions a takeover
lists above its floor, beside the head too and even when the floor is the
head, since they are what made the floor count, and keeps every record whose
floor it keeps, since a floor may count only through the record added while
it counted. Vouching follows parents through the revisions storage
still holds, as `Graph.Ancestors` does. Left out here: forks of the Control DAG
(`takeover_fork.qnt` below) and the revisions a write across a compaction
strands.

The model and the Go code are compared step by step as for `keys.qnt`:
`task spec/traces` also runs `takeover.qnt` at random and
`pkg/protocol/takeover_itf_test.go` replays every step against
`protocol.Authority`, the decisions of `app/access.go` taken out as pure
functions (`MayWriteBetween`, `TookRight`, `Current`, `Vouched`,
`KeptByCompaction`): the heads it trusts before each step must be the heads
the model counted (`prevHeads`), and some must count only as a compaction
floor. A few traces stay in
`pkg/protocol/testdata/takeover-traces.json`.

### Across a fork (`takeover_fork.qnt`)

The same decisions over a Control DAG that forks: a change makes a child of
any Control (a device that has not seen the newer ones forks late), two
changes of one Control fork it, and a join keeps additions from both
branches and lets a removal win (`wsp.Merge` with every branch standing;
discarded branches are `control.qnt`'s). What counts is decided as the Go
code does it, at the head a device reads from:

| Model | Go |
| --- | --- |
| `since` | `ControlView.Since`: the Control a revision names and every Control of the head's history it does not precede, a branch beside it that the head joined included |
| `lost`, `mayWriteBetween` | `lostWrite`, `mayWriteBetween`: a Control ends the right only when it does not give it and it is an end of the walk or a parent of it gave it, so a branch that never gave the right takes nothing |
| `tookOver` | `tookOver`: a single-parent Control that does not give the right while every Control before it on the walk did |
| `vouched` | `session.vouched`: every Control that took the right lists the revision or one built on it, and at least one did |
| `takeoversFor` | `takeoverHeads`: on each path down from a trusted head, the first revision whose author the change takes the right from |

The properties are `takeover.qnt`'s, checked whenever the DAG has one head
(a device reads nothing while it is forked), except that `countedSurvives`
also asks the changes beside a Control to list their takeovers honestly (a
concurrent change that takes the same right and leaves the head out drops
it, as any change that may take a right may), and leaves out a late
revision: one admin's change counts it, but it landed after the other
branch took its author's right, so `lateWriteSetAside` drops it.

`task spec/bmc MODULE=takeover_fork INIT=initFork LENGTH=2
INVARIANT=takeoverSafety` checks every history of two steps from any fork of
the genesis (`initFork`: any members and writers, a revision before the fork
or none, two changes each listing honestly or not), so writes on either
branch, the join and writes after it, in about 12 minutes; CI runs it every
night. A deeper or larger check does not fit in a runner's memory, so
`initFork` also lets the revision land between the two changes: after one
admin looked and before the other did. Letting one taker vouch where two
branches took the right then breaks `lateWriteSetAside` in one step, the
join (`lateWriteListedByOneTakerTest`).

## Founding again (`refound.qnt`) and storage moves (`migrate.qnt`)

Content is the set of writes a storage holds, so the models ask whether a
write arrives, not which value wins (the deterministic simulation checks
that). Three devices: the admin who moves the workspace, another admin and a
member, two writes, and another admin's change on an earlier Control, which
forks the DAG.

| Model | Go |
| --- | --- |
| `namePending`, `carryRead`, `carryWrite`, `nameCarried` | `RefoundWorkspace`: `Successor.Pending`, `carryWhileFounding` until a round reads what the last one read (`sameCarry`) |
| `finalRead`, `finalWrite`, `founderStops` | `completeFounding` and `moveToSuccessor`'s bases; `finishFounding` |
| `copyAll`, `recheck`, `record`, `copyLate` | `migrateStorage`: `copyRefs`, the fresh look and `errSourceChanged`, `recordMove` |
| `follow`, `followed` | `followSuccessor` (copies into a successor that holds none of the content yet), `followStorage` and `moveTo` (copy what the new storage lacks) |
| `writeOpen` | opening a session: `refuseWhileFounding`, following first, a member stops on a fork |
| `writeCheck`, `writePublish`, `writeConfirm`, `writeAgain` | `controlUnchanged` before and after publishing, `controlMoved` (reopen, `moveWrite`, `movedInFork`) |

Every history of eight steps holds. A founding with a write racing it takes
about thirteen, which the examples pin and the nightly run samples (histories
of up to 30 steps):

- `nothingEarly`: until the move is named (carried, or recorded), the new
  place holds only what the old one holds: the move may copy early, but
  nothing is written only there.
- `followersSeeAcked`: a device that works in the new place finds every
  write that returned.
- `noLostWrite`: once the founder or the mover is done, every write that
  returned is in the new place.
- `nothingLeft`: once the founder is done and no write is under way
  (`refound`), or once every device has followed (`migrate`), nothing
  written in the old place stayed behind, except, when founding again, a
  write that landed after the founder's last read: it fails with
  `storage_moved`, or writes again in the successor before it returns.

Each rule matters: a write that does not check the Control after publishing
breaks `noLostWrite`, and a founder that skips the final carry breaks
`nothingLeft` (`refusedWhilePendingIsCarriedTest`). The carry rounds before
the carried naming serve progress, not safety: with the final carry, naming
the successor carried after any round keeps every property. The
storage move model found a write lost to readers: a member's write that
published just after a move, when another admin's stale change forked the
old Control, returned success (`controlMoved` keeps a published revision
across a fork), yet the member cannot join the fork and follow, so devices
in the new storage did not see it until an admin joined the fork. Such a
write now fails with `storage_moved` (`movedInFork`), as one racing a
founding already did (`staleForkRefusesTest`; the Go test is
`TestAWriteRacingAMoveAndAStaleForkIsNotAcknowledged`). The revision stays
in the old storage, so the write may still take effect once an admin
follows. When founding again, it does if it landed before the founder's
last read, which carries it (`refusedWhilePendingIsCarriedTest`); after that
read only a follower can carry it, and a follower copies an environment only
into a successor that holds no revision of it yet (`followSuccessor`; the
model copies only into an empty successor), so a late revision of an
environment the founder carried stays behind (`refusedWriteStaysBehindTest`). Limit: a read whose session opened
before the founding may have seen such a late revision, which then
disappears. Left out: two moves at once (merged to the smallest URL),
two foundings at once (`founders.qnt` below), compactions, Control changes carried over
(`wsp.CarryChanges`), join requests, signatures, keys and access.

### Two admins founding again at once (`founders.qnt`)

Only the namings of the old Control DAG: founders `x` and `y` each name
their genesis pending, then carried on their own pending Control; any admin
may publish an unrelated change; an admin joins heads it loaded; and a
device follows when the only head names a carried successor. Every publish
may build on a Control that has had children since it was loaded, as a
slow or stopped device would, joins included. `noneLeftBehind` asks that
the merge of the heads names, carried, every successor a device followed.

It found two ways a device was left behind, both with the merge that took
the base's naming unless a head named another, and then the smallest
genesis:

- `y` names its genesis pending and carried, and devices follow; `x`, which
  loaded the Control before, names a smaller genesis pending there. The
  join named `x`'s, which nobody carried. A carried naming now comes before
  a pending one.
- A join chose `x`'s pending naming over `y`'s; `y`, still holding its own
  pending Control, names it carried there, and a late join of an older set
  of heads leaves two bases, so a naming equal to one of them counted as
  unchanged. The merge no longer compares with the base: a successor some
  head's own history named and that head names no more lost a join already
  and loses again (`supersededSuccessors`).

300,000 sampled histories of up to ten Controls hold; pull requests sample
20,000 and the nightly run 200,000. Apalache gets through only four steps in
ten minutes (the invariant ranges over every Control's ancestors), so this
model is sampled, not checked exhaustively. The Go tests replay both
counterexamples (`TestACarriedSuccessorBeatsALatePendingOne`,
`TestASuccessorAJoinPassedOverStaysPassedOver`). Left out: content and
writes (`refound.qnt`), discarded branches and access.

## Joining (`join.spthy`)

| Model | Go |
| --- | --- |
| `Found`, `!Invite` | the genesis and the digest `enbu.toml` or an invite code names (`control_genesis`) |
| `Request` | `wsp.NewJoinRequest`: a request signed with the device's new signing key, naming its recipient |
| `Approve` | `enbu member approve`: `VerifyJoinRequest`, the fingerprint the person read out, and the Control that adds the device |
| `Write` | a key bundle wrapping a fresh key for the device's recipient, and a signed revision sealed with it |
| `Read` | the device checks the genesis against the digest, the signatures of the Control, the bundle and the revision, and opens its wrap |
| `csign`, `half` | `signing.Verify` of a composite key: an ML-DSA-87 half and a classical half (Ed25519 or P-256) over the message tagged with the composite domain, both of which must verify |
| `wrap` | age's hybrid recipient (`pkg/age`): ML-KEM-768 next to X25519 or P-256, the wrap key derived from both shared secrets |
| `RevealAdminPQ`, `RevealDevicePQ` / `…Classical` | one half of every key of that admin or device leaking: a break of ML-DSA and ML-KEM, or a quantum computer breaking the classical half |

Proved for any number of sessions, against storage that drops, replays and
forges anything it can build, with any device's or admin's keys leaking,
each half on its own:

- `approval_authentic`: an admin approves only the signing key and recipient
  a device asked for, unless both halves of that device's signing key
  leaked.
- `secret`: what an admin writes for an approved device stays secret, unless
  both halves of the admin's or of that device's keys leak.
- `read_authentic`: a device reads only what an admin of the workspace its
  invite named wrote for it, unless both halves of that workspace's admin
  keys leak.
- `classical_broken_executable`: with every classical half out, a device
  still reads what was written for it.
- `secret_after_removal`: what is written after a device's removal stays
  secret even when every key of that device leaks, unless both halves of
  the admin's keys leak. The new key is wrapped for the remaining readers and
  its bundle carries the old key sealed with the new one; sealing the new key
  with the old one instead falsifies it.

Each check matters: approving without the fingerprint, or without the join
request's signature (so the recipient is not bound to the signing key),
falsifies `approval_authentic` and `secret`; a device that does not check the
genesis against the digest falsifies `read_authentic`; a device that checks
only the classical half of each signature falsifies `read_authentic` once
classical keys leak, and a wrap key derived from the X25519 secret alone
falsifies `secret`. Assumed: the invite
reaches the device unaltered and the fingerprint reaches the admin unaltered
(a wrong invite is a wrong repository), and hashes resist collisions (the
fingerprint is the first 128 bits of the DeviceID; the model keeps it whole).

## Founding again (`succession.spthy`)

| Model | Go |
| --- | --- |
| `Found`, `NewAdmin`, `AddAdmin` | the genesis, and admins a signed Control adds; a genesis founded again lists the head's admins, so an admin is one in every genesis of the workspace |
| `Join` | a device approved where its invite points (`join.spthy`), trusting the founder of the genesis it checked against the digest |
| `VouchAdmin` | the device learning an admin from a Control signed by an admin it trusts |
| `Refound` | `wsp.NewGenesisFrom` (a genesis signed by its founder, listing the members) and the Control that names it (`Control.Successor`), signed by an admin of the old DAG |
| `Succeed` | `followSuccessor` and `Trust.Succeed`: the naming carries the signature of an admin the device trusts there, the genesis has the named digest, the same workspace (`VerifyGenesis`) and lists the device; the device then trusts its founder |
| `Write`, `Read` | a key bundle and a revision signed by an admin, read under a genesis the device trusts |

Proved for any number of foundings and admins, against storage that drops,
replays and forges anything it can build, with any device's or admin's keys
leaking (lemmas in about 10 seconds):

- `trusted_admin`: every key a device trusts as an admin of any genesis,
  however many foundings it followed, is an admin's, unless an admin's key
  leaked (by induction over the chain).
- `follow_authentic`: a device moves its trust only to a genesis that an
  admin of the one it trusted named, unless an admin's key leaked (whoever
  holds one may name any genesis, as an admin may); otherwise storage cannot
  hand the workspace to a genesis of its own.
- `read_authentic` and `secret`: what a device reads under any genesis an
  admin wrote for it there, and it stays secret unless an admin's or that
  device's keys leak.
- `executable`, `chain_executable`: a device follows a founding and reads
  there, and follows two foundings in a row.

Following a naming without its signature falsifies `follow_authentic` and
`trusted_admin`; trusting the founder of a genesis that does not have the
named digest, or learning an admin from an unsigned Control, falsifies
`trusted_admin`. Left out: the two steps of naming and the carrying of
content (`refound.qnt`, `founders.qnt`), removals and forks (`control.qnt`),
the policy check of the new genesis (`CheckSuccessorGenesis`; the founder
lists the head's members), and the halves of composite keys (`join.spthy`).
Which genesis an admin writes under or founds again from is left to storage,
a superset of what an admin does.

## Checked against the simulation

Every world of the deterministic simulation (`test/simulation`) ends by
checking each Control DAG it left in storage against `safety` of
`control.qnt`, written again in Go from the model
(`test/simulation/spec_conformance.go`): `governed`, `membersApproved`,
`readersGranted`, `joinNoWider`, and for a join that keeps no discarded
branch `removalWins` and `revokedChangesNothing` (`control_choice.qnt` leaves
those out once a resolver keeps one). The simulation reaches histories far
longer than the bounded checks, with storage faults, storage moves, foundings
again and Byzantine devices, on more devices and environments. A join that
counts a removed admin's branch (`join-counts-discarded-branch` in
`mutation_test.go`, `TestByzantineSpecWalk`) is caught only there.

## Next

1. A reader added by an extension in Tamarin (`keys.qnt` checks which key
   a write reuses; Tamarin would add the attacker's own extensions).
