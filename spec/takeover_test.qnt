// -*- mode: Bluespec; -*-
//
// Examples of takeover.qnt: concrete histories whose outcome is known, so a
// later edit of the model that drops a rule shows here even when the bounded
// check is cut back.
module takeover_test {
  import takeover.* from "./takeover"

  pure def ctl(m: Set[str], w: Set[str], t: Set[int]): Control = { members: m, writers: w, takeovers: t }

  pure def rev(author: str, control: int, parents: Set[int], anc: Set[int], at: int): Rev =
    { author: author, control: control, parents: parents, anc: anc, at: at }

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

  pure val ab: Set[str] = Set("a", "b")

  // A Control that takes bob's write right lists bob's head, which keeps
  // counting.
  run takeoverListsTheHeadTest =
    setup([ctl(ab, ab, Set())], [rev("b", 0, Set(), Set(0), 1)])
      .expect(takeoversFor(ab, Set("a")) == Set(0) and takeoversFor(ab, ab) == Set())

  run vouchedHeadCountsTest =
    setup([ctl(ab, ab, Set()), ctl(ab, Set("a"), Set(0))], [rev("b", 0, Set(), Set(0), 1)])
      .expect(heads == Set(0) and takeoverSafety)

  // bob writes naming the old Control after the change landed: no Control
  // vouched for it, so it is set aside and its parent stands in.
  run lateWriteIsSetAsideTest =
    setup([ctl(ab, ab, Set()), ctl(ab, Set("a"), Set())],
          [rev("a", 0, Set(), Set(0), 1), rev("b", 0, Set(0), Set(0, 1), 2)])
      .expect(heads == Set(0) and not(trusted(1, top)) and lateWriteSetAside)

  // A revision set aside while bob could not write stays aside when bob may
  // write again.
  run noResurrectionTest =
    setup([ctl(ab, ab, Set()), ctl(ab, Set("a"), Set()), ctl(ab, ab, Set())], [rev("b", 0, Set(), Set(0), 2)])
      .expect(not(trusted(0, top)) and heads == Set())

  // bob lost the right to write, writes naming the old Control, and lists
  // the revision himself in a later change he may still make: that Control
  // took nothing from him, so it vouches for nothing.
  run forgedTakeoverIsIgnoredTest =
    setup([ctl(ab, ab, Set()), ctl(ab, Set("a"), Set()), ctl(ab, Set("a"), Set(1))],
          [rev("a", 0, Set(), Set(0), 1), rev("b", 0, Set(0), Set(0, 1), 2)])
      .expect(heads == Set(0) and not(trusted(1, top)) and lateWriteSetAside)

  // A viewer's revision never counts.
  run viewerWriteNeverCountsTest =
    setup([ctl(ab, Set("a"), Set())], [rev("b", 0, Set(), Set(0), 1)])
      .expect(heads == Set() and wroteWithRight)
}
