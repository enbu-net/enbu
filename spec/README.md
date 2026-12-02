# Protocol model

`control.qnt` is a [Quint](https://quint-lang.org) model of the workspace
Control DAG (`pkg/wsp`). Apalache checks it by bounded model checking: every
history of up to N steps, from every valid genesis, with every change the
policy accepts. `control_test.qnt` runs the examples of
`pkg/wsp/control_merge_test.go` on the model, so the model and the Go code
agree on the same histories. `control_choice.qnt` adds resolutions that keep
discarded branches (`Control.Kept`, `wsp.MergeKeeping`).

```bash
task spec/test                       # typecheck, run the examples
task spec/bmc                        # every history of 3 steps, safety
task spec/bmc INVARIANT=forkResolvable
task spec/bmc MODULE=control_choice NEXT=stepChoice INVARIANT=choiceSafety
task spec/simulate STEPS=12 SAMPLES=20000   # deeper histories, sampled
```

Both need `quint` (`npm install -g @informalsystems/quint`) and
`apalache-mc` (a release of apalache-mc/apalache, Java 17 or later) on `PATH`.
A violation leaves the trace in `.tmp/spec/INVARIANT/_apalache-out/`, as TLA+
and as ITF JSON. Without network access to GitHub, where Quint fetches its Rust
evaluator, pass `BACKEND=typescript` to `spec/simulate`.

CI (`.github/workflows/spec.yaml`) runs the examples and bounded checking on
pull requests that change the model or the files below, both bounded checks at
once (each on its own Apalache server, `SERVER=`), in about 3 minutes, and every
night adds the simulation. `spec/bmc` checks a copy of the model bounded at one
Control per step, which halves the time without losing a history. Four steps of bounded checking need more than
the 16 GB of a runner.

## What the model covers

| Model | Go |
| --- | --- |
| `Content` | `wsp.Control`: principals, bindings, one environment and its `restricted` label |
| `reads`, `writes`, `isAdmin` | `pkg/policy/default.rego` |
| `decides` | `Control.Validate`, `validateRoster`, `decideControl` |
| `authorized` | `authorizeChild`: `requiredActions`, `allow_change`, `policy.CheckWidening` |
| `change` | `UpdateControl`, and any Control a principal signs: `LoadControl` accepts a child of any verified Control, so a stale or removed device publishes the same way |
| `resolve`, `mayResolve` | `ResolveFork`, `ControlView.CanResolve` |
| `merge`, `mergeBase`, `branchStands`, `unionJoin`, `intersectJoin`, `joinOK` | `Merge`, `mergeBase`, `branchStands`, `union`, `intersection`, `checkJoin` |
| `resolveKeeping`, `mergeKeeping`, `discarded` (`control_choice.qnt`) | `ResolveFork` with `KeepAccepted`, `MergeKeeping`, `Control.Kept` |

Left out: signatures and digests (ids stand for digests; the merge base breaks
height ties by the smaller id), recipients (no operation changes a principal's
key), device names, policy changes, more than one environment, environment
creation and purge, compactions, and SignedStates and key bundles. They come
next (see Next).

## Properties

`safety` holds for every history checked:

- `governed`: every Control has an admin, so someone may change the policy.
- `membersApproved`: every principal was approved by an admin on some path
  from genesis; a join brings nobody in.
- `readersGranted`: every reader was let in by a device that already read.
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
stay valid.

## Next

1. SignedStates, key bundles and compactions in the model, replayed against
   the Go code from ITF traces (the pure `pkg/protocol` key plan and write
   decision).
2. A Tamarin model of join requests, approval by fingerprint, key wrapping and
   the genesis trust root against an attacker who controls storage.
3. Checking the histories of the deterministic simulation (`test/simulation`)
   against the model.
