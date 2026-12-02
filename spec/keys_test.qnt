// -*- mode: Bluespec; -*-
//
// Examples of keys.qnt: concrete histories whose outcome is known, so a later
// edit of the model that drops a rule shows here even when the bounded check
// is cut back.
module keys_test {
  import keys.* from "./keys"

  pure def ctl(m: Set[str], r: Set[str]): Control = { members: m, readers: r }

  pure def own(readers: Set[str], author: str, control: int, id: int): Bundle =
    { base: NONE, parents: Set(), readers: readers, author: author, control: control, key: id }

  pure def controlsOf(cs: List[Control]): int -> Control =
    CIDS.mapBy(j => if (j < cs.length()) cs[j] else NO_CONTROL)

  pure def bundlesOf(bs: List[Bundle]): int -> Bundle =
    BIDS.mapBy(i => if (i < bs.length()) bs[i] else NO_BUNDLE)

  // A state with the given Controls and bundles and no revisions.
  action setup(cs: List[Control], bs: List[Bundle]): bool = all {
    controls' = controlsOf(cs),
    nControls' = cs.length(),
    bundles' = bundlesOf(bs),
    nBundles' = bs.length(),
    data' = DIDS.mapBy(_i => NO_DATA),
    nData' = 0,
    corrupt' = Set(),
    lastAction' = "setup",
    lastActor' = "",
    planned' = NO_PLAN,
  }

  // Keys.validate is what keeps a non-reader's key out: a key of its own
  // that bob, who may not read, wrapped for exactly alice would be current,
  // and alice's write would seal with it, so bob reads it. The bundle
  // validate lets bob sign must list bob, so it is not current and alice
  // rotates.
  run keyFromANonReaderWouldBeReusedTest =
    setup([ctl(Set("a", "b"), Set("a"))], [own(Set("a"), "b", 0, 0)])
      .then(write("a"))
      .expect(and { lastAction == "write: reuse", holders(0).contains("b"), not(confidential) })

  run validatedKeyFromANonReaderIsRotatedTest =
    setup([ctl(Set("a", "b"), Set("a"))], [own(Set("a", "b"), "b", 0, 0)])
      .then(write("a"))
      .expect(and {
        lastAction == "write: rotate",
        not(holders(0).contains("b")),
        readable,
      })

  // Removing a reader replaces the key: the new revision is out of the
  // removed reader's reach.
  run removalRotatesTest =
    setup([ctl(Set("a", "b"), Set("a", "b")), ctl(Set("a", "b"), Set("a"))], [own(Set("a", "b"), "a", 0, 0)])
      .then(write("a"))
      .expect(and { lastAction == "write: rotate", holders(0) == Set("a"), keySafety })

  // Adding a reader extends the key instead of replacing it.
  run additionExtendsTest =
    setup([ctl(Set("a", "b"), Set("a")), ctl(Set("a", "b"), Set("a", "b"))], [own(Set("a"), "a", 0, 0)])
      .then(write("a"))
      .expect(and { lastAction == "write: extend", holders(0) == Set("a", "b"), keySafety })

  // Nothing changed: the key is reused.
  run sameReadersReuseTest =
    setup([ctl(Set("a", "b"), Set("a", "b"))], [own(Set("a", "b"), "a", 0, 0)])
      .then(write("b"))
      .expect(and { lastAction == "write: reuse", keySafety })
}
