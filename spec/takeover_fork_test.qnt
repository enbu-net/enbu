// -*- mode: Bluespec; -*-
//
// Examples of takeover_fork.qnt: histories with a fork of the Control DAG
// whose outcome is known.
module takeover_fork_test {
  import takeover_fork.* from "./takeover_fork"

  pure def ctl(parents: Set[int], anc: Set[int], m: Set[str], w: Set[str], t: Set[int]): Control =
    { parents: parents, anc: anc, members: m, writers: w, takeovers: t }

  pure def rev(author: str, control: int, parents: Set[int], anc: Set[int], seen: Set[int]): Rev =
    { author: author, control: control, parents: parents, anc: anc, seen: seen }

  // A state with the given Controls and revisions.
  action setup(cs: List[Control], rs: List[Rev]): bool = all {
    controls' = CIDS.mapBy(j => if (j < cs.length()) cs[j] else NO_CONTROL),
    nControls' = cs.length(),
    revs' = RIDS.mapBy(i => if (i < rs.length()) rs[i] else NO_REV),
    nRevs' = rs.length(),
    counted' = CIDS.mapBy(_j => Set()),
    honest' = CIDS.mapBy(_j => true),
    setAside' = Set(),
    lastAction' = "setup",
    lastActor' = "",
  }

  pure val abc: Set[str] = Set("a", "b", "c")
  pure val ab: Set[str] = Set("a", "b")
  pure val ac: Set[str] = Set("a", "c")

  // Two admins take b's right to write at once. The first lists b's head,
  // the second does not: the join keeps the revocation, and since both took
  // the right, both must vouch. b's head is set aside.
  run concurrentTakersMustBothVouchTest =
    setup(
      [
        ctl(Set(), Set(0), abc, ab, Set()),
        ctl(Set(0), Set(0, 1), abc, Set("a"), Set(0)),
        ctl(Set(0), Set(0, 2), abc, Set("a"), Set()),
        ctl(Set(1, 2), Set(0, 1, 2, 3), abc, Set("a"), Set()),
      ],
      [rev("b", 0, Set(), Set(0), Set(0))],
    )
      .expect(and { single, top == 3, not(vouched(0, 3)), heads == Set(), takeoverSafety })

  // The first admin takes b's right; b then writes naming the genesis; the
  // second admin, working from the genesis, takes the right too and lists
  // b's new revision, which counts there. One taker vouching would let it
  // count after the join, though it landed after the first admin looked.
  run lateWriteListedByOneTakerTest =
    setup(
      [
        ctl(Set(), Set(0), abc, ab, Set()),
        ctl(Set(0), Set(0, 1), abc, Set("a"), Set()),
        ctl(Set(0), Set(0, 2), abc, Set("a"), Set(0)),
        ctl(Set(1, 2), Set(0, 1, 2, 3), abc, Set("a"), Set()),
      ],
      [rev("b", 0, Set(), Set(0), Set(0, 1))],
    )
      .expect(and { not(vouched(0, 3)), heads == Set(), lateWriteSetAside })

  // Both list it: it counts.
  run concurrentTakersBothVouchTest =
    setup(
      [
        ctl(Set(), Set(0), abc, ab, Set()),
        ctl(Set(0), Set(0, 1), abc, Set("a"), Set(0)),
        ctl(Set(0), Set(0, 2), abc, Set("a"), Set(0)),
        ctl(Set(1, 2), Set(0, 1, 2, 3), abc, Set("a"), Set()),
      ],
      [rev("b", 0, Set(), Set(0), Set(0))],
    )
      .expect(and { vouched(0, 3), heads == Set(0), takeoverSafety })

  // One branch gives c the right to write, and c writes under it; the other
  // removes c. The removal wins at the join, so c's revision stops counting.
  run removalOnTheOtherBranchWinsTest =
    setup(
      [
        ctl(Set(), Set(0), abc, Set("a"), Set()),
        ctl(Set(0), Set(0, 1), abc, ac, Set()),
        ctl(Set(0), Set(0, 2), ab, Set("a"), Set()),
        ctl(Set(1, 2), Set(0, 1, 2, 3), Set("a", "b"), Set("a"), Set()),
      ],
      [rev("c", 1, Set(), Set(0), Set(0, 1, 2))],
    )
      .expect(and { not(current(0, 3)), heads == Set(), takeoverSafety })

  // The other branch changes nothing about c and never gave c the right: a
  // Control beside the one c's revision names takes nothing, so it counts
  // after the join.
  run besideKeepsTheRightTest =
    setup(
      [
        ctl(Set(), Set(0), abc, Set("a"), Set()),
        ctl(Set(0), Set(0, 1), abc, ac, Set()),
        ctl(Set(0), Set(0, 2), abc, Set("a"), Set()),
        ctl(Set(1, 2), Set(0, 1, 2, 3), abc, ac, Set()),
      ],
      [rev("c", 1, Set(), Set(0), Set(0, 1, 2))],
    )
      .expect(and { current(0, 3), heads == Set(0), takeoverSafety })

  // b writes naming the genesis after one branch took its right away; that
  // branch listed nothing of it. Set aside after the join, whichever branch
  // b had seen.
  run lateWriteOnAForkIsSetAsideTest =
    setup(
      [
        ctl(Set(), Set(0), abc, ab, Set()),
        ctl(Set(0), Set(0, 1), abc, Set("a"), Set()),
        ctl(Set(0), Set(0, 2), abc, ab, Set()),
        ctl(Set(1, 2), Set(0, 1, 2, 3), abc, Set("a"), Set()),
      ],
      [rev("b", 0, Set(), Set(0), Set(0, 1, 2))],
    )
      .expect(and { not(trusted(0, 3)), heads == Set(), lateWriteSetAside })

  // While the DAG is forked nothing is read, so the properties hold
  // vacuously; they are checked again at the join.
  run forkedReadsNothingTest =
    setup(
      [ctl(Set(), Set(0), abc, ab, Set()), ctl(Set(0), Set(0, 1), abc, Set("a"), Set()), ctl(Set(0), Set(0, 2), abc, ab, Set())],
      [rev("b", 0, Set(), Set(0), Set(0))],
    )
      .expect(and { not(single), heads == Set(), takeoverSafety })

  // b writes, then a writes on top: a change that takes only b's right lists
  // b's revision beneath a's head, which still counts (takeoverHeads walks
  // down from each trusted head to the first revision it must list).
  run walkBelowATrustedHeadTest =
    setup(
      [ctl(Set(), Set(0), abc, ab, Set())],
      [rev("b", 0, Set(), Set(0), Set(0)), rev("a", 0, Set(0), Set(0, 1), Set(0))],
    )
      .expect(and { trustedHeads(0) == Set(1), takeoversFor(0, abc, Set("a")) == Set(0) })

  // c writes under Control 1; Control 2, beside it, takes c's right; the
  // join keeps the removal. Since(1, 3) holds Control 2, which ends c's
  // right, so c's revision no longer counts at the join.
  run besideTakesTheRightTest =
    setup(
      [
        ctl(Set(), Set(0), abc, ac, Set()),
        ctl(Set(0), Set(0, 1), abc, ac, Set()),
        ctl(Set(0), Set(0, 2), abc, Set("a"), Set()),
        ctl(Set(1, 2), Set(0, 1, 2, 3), abc, Set("a"), Set()),
      ],
      [rev("c", 1, Set(), Set(0), Set(0, 1))],
    )
      .expect(and { since(1, 3) == Set(1, 2, 3), not(current(0, 3)), heads == Set() })
}
