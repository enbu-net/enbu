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

  pure def ext(base: int, readers: Set[str], author: str, control: int, key: int): Bundle =
    { base: base, parents: Set(base), readers: readers, author: author, control: control, key: key }

  // c was added by an extension and later lost env.read but stayed a
  // member. It still holds the key, and extends the bundle before its own
  // (which it is not counted a reader of) for nobody. Its extension adds
  // nobody to whom the key counts for, so it is wrapped for exactly a, the
  // reader, by a current member: a's write would reuse it and c would read
  // what a wrote after c lost access (found while proving keySafety
  // inductive: six steps, past the bounded check). The author of an
  // extension counts among the devices that may hold its key (KeyHolders),
  // and a head is current only when they all read, so a rotates.
  run removedReaderExtensionIsNotReusedTest =
    setup(
      [ctl(Set("a", "c"), Set("a")), ctl(Set("a", "c"), Set("a", "c")), ctl(Set("a", "c"), Set("a"))],
      [own(Set("a"), "a", 0, 0), ext(0, Set("c"), "a", 1, 0), ext(0, Set(), "c", 2, 0)],
    )
      .expect(and { keyHeads == Set(1, 2), effective.get(2) == Set("a"), mayHold.get(2) == Set("a", "c"), not(current(1)), not(current(2)) })

  // Nothing changed: the key is reused.
  run sameReadersReuseTest =
    setup([ctl(Set("a", "b"), Set("a", "b"))], [own(Set("a", "b"), "a", 0, 0)])
      .then(write("b"))
      .expect(and { lastAction == "write: reuse", keySafety })
}
