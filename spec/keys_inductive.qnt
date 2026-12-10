// -*- mode: Bluespec; -*-
//
// An inductive invariant of keys.qnt: keySafety holds in every reachable
// state within the model's bounds, at any depth, not only to the depth a
// bounded check reaches.
//
// Apalache checks two things (task spec/inductive; CI job `inductive`):
//   - init establishes keyInductive (INIT=init NEXT=step
//     INVARIANT=keyInductive LENGTH=0), and
//   - from ANY state where keyInductive holds, one step keeps each of its
//     conjuncts (INIT=anyKeyState, NEXT one of inductiveChange,
//     inductiveWrite, inductivePlant, INVARIANT one of the kept* values,
//     LENGTH=1), one check per action and conjunct so each fits in memory.
// keyInductive implies keySafety, so keySafety holds wherever keyInductive
// does. Every step adds a Control, a bundle or a revision, so the bounds
// (MAX_CONTROLS, MAX_BUNDLES, MAX_DATA) end every history, yet the longest
// one (seven steps: two Control changes, three bundles, two revisions) is
// past what bounded checks reach in reasonable time.
module keys_inductive {
  import keys.* from "./keys"

  // ------------------------------------------------------------- shapes

  // Every value a field of a bundle may take.
  pure val ANY_BUNDLE: Set[Bundle] = tuples(
    BIDS.union(Set(NONE)), BIDS.powerset(), DEVICES.powerset(), DEVICES.union(Set("")), CIDS.union(Set(NONE)), BIDS.union(Set(NONE))
  ).map(t => { base: t._1, parents: t._2, readers: t._3, author: t._4, control: t._5, key: t._6 })

  pure val ANY_CONTROL: Set[Control] = tuples(DEVICES.powerset(), DEVICES.powerset()).map(t => { members: t._1, readers: t._2 })

  pure val ANY_DATA: Set[Data] = tuples(BIDS.union(Set(NONE)), CIDS.union(Set(NONE))).map(t => { bundle: t._1, control: t._2 })

  // Any state, of the right shape, with no constraint beyond the bounds.
  action anyKeyState = {
    nondet cs = CIDS.setOfMaps(ANY_CONTROL).oneOf()
    nondet nc = 1.to(MAX_CONTROLS).oneOf()
    nondet bs = BIDS.setOfMaps(ANY_BUNDLE).oneOf()
    nondet nb = 0.to(MAX_BUNDLES).oneOf()
    nondet ds = DIDS.setOfMaps(ANY_DATA).oneOf()
    nondet nd = 0.to(MAX_DATA).oneOf()
    nondet bad = DEVICES.powerset().oneOf()
    all {
      controls' = cs, nControls' = nc,
      bundles' = bs, nBundles' = nb,
      data' = ds, nData' = nd,
      corrupt' = bad,
      lastAction' = "any", lastActor' = "", planned' = NO_PLAN,
    }
  }

  // ---------------------------------------------------------- structure

  // The keys d holds through the first n bundles (holds, as it stood when
  // bundle n was signed).
  def holdsBefore(d: Dev, n: int): Set[int] = {
    val older = liveBundles.filter(i => i < n)
    val direct = older.filter(i => bundles.get(i).author == d or bundles.get(i).readers.contains(d)).map(i => bundles.get(i).key)
    BIDS.fold(direct, (known, _round) => known.union(
      older.filter(i => known.contains(bundles.get(i).key))
        .fold(Set(), (acc, i) => acc.union(bundles.get(i).parents.map(p => bundles.get(p).key)))))
  }

  // A history the actions could have built, as far as safety needs it:
  // Controls list readers among their principals, and a bundle names only
  // earlier bundles and Controls that exist. A key of its own is the
  // bundle's id wrapped for its author too, an extension carries its base's
  // key, and its author held every key it chains or extends. A revision
  // names a bundle and a Control that exist.
  val wellFormed: bool = and {
    CIDS.forall(j => j < nControls implies controls.get(j).readers.subseteq(controls.get(j).members)),
    liveBundles.forall(i => {
      val b = bundles.get(i)
      and {
        b.author != "",
        0 <= b.control, b.control < nControls,
        b.parents.forall(p => p < i),
        // Keys.validate: a key of its own lists its author among its readers.
        if (b.base == NONE) and { b.key == i, b.readers.contains(b.author) }
        else and { 0 <= b.base, b.base < i, b.parents == Set(b.base), b.key == bundles.get(b.base).key },
      }
    }),
    // A bundle chains or extends only keys its author held when it signed
    // it: nobody wraps or chains a key it does not have.
    liveBundles.forall(i => {
      val b = bundles.get(i)
      val known = holdsBefore(b.author, i)
      b.parents.forall(p => known.contains(bundles.get(p).key))
    }),
    liveData.forall(x => {
      val v = data.get(x)
      and { 0 <= v.bundle, v.bundle < nBundles, 0 <= v.control, v.control < nControls }
    }),
  }

  // The devices that hold key k.
  def keyHolders(k: int): Set[Dev] = DEVICES.filter(d => holds(d).contains(k))

  // Whoever a bundle's key counts for holds it: a write that reuses a
  // current head, or extends one, locks none of its readers out.
  val effectiveHold: bool = liveBundles.forall(i => effective.get(i).subseteq(keyHolders(bundles.get(i).key)))

  // Whoever signed a bundle could read at the Control it names and wrapped
  // its key only for readers there, or is counted as having signed one while
  // locked out (plant). A write's author reads at the newest Control, which
  // the bundle names, and wraps for its readers.
  val signersRead: bool = liveBundles.forall(i => {
    val b = bundles.get(i)
    val r = controls.get(b.control).readers
    corrupt.contains(b.author) or and { r.contains(b.author), b.readers.subseteq(r) }
  })

  // An honest bundle names the newest Control when it is signed, and
  // Controls only grow: honest bundles name Controls in the order they were
  // signed, and a revision names a Control no older than an honest bundle
  // it is sealed with.
  val honestInOrder: bool = and {
    liveBundles.forall(i => liveBundles.forall(j => and {
      i < j,
      not(corrupt.contains(bundles.get(i).author)),
      not(corrupt.contains(bundles.get(j).author)),
    } implies bundles.get(i).control <= bundles.get(j).control)),
    liveData.forall(x => {
      val b = bundles.get(data.get(x).bundle)
      not(corrupt.contains(b.author)) implies b.control <= data.get(x).control
    }),
  }

  // An honest bundle is shaped as a write makes it, given the bundles signed
  // before it: an extension extends the one head for readers it adds, and a
  // key of its own chains exactly the newest bundles its author opened
  // (openableHeads).
  def headBefore(j: int, i: int): bool = liveBundles.forall(k => k < i implies not(bundles.get(k).parents.contains(j)))
  val honestShapes: bool = liveBundles.forall(i => {
    val b = bundles.get(i)
    val heads = liveBundles.filter(j => j < i and headBefore(j, i))
    val known = holdsBefore(b.author, i)
    // openableHeads as its author saw them: the newest bundles it opened.
    val openBefore = liveBundles.filter(j => j < i and known.contains(bundles.get(j).key))
    corrupt.contains(b.author) or (
      if (b.base == NONE) b.parents == openBefore.filter(j => openBefore.forall(k => not(bundles.get(k).parents.contains(j))))
      else and { b.readers != Set(), heads == Set(b.base) }
    )
  })

  // The strengthening: with these facts, keySafety is kept by every step. A
  // bundle hands a key on only when its author holds it, so a planter that
  // holds the key of a revision it was not let read would already break
  // confidential; signersRead rules out a reuse of a bundle its author
  // signed while locked out without being counted as corrupt.
  val keyInductive: bool = and { wellFormed, signersRead, honestInOrder, honestShapes, effectiveHold, keySafety }

  // A step from a state where keyInductive holds. With anyKeyState as init,
  // a check of keptInductive to length 1 shows every step keeps it. The
  // check runs once per kind of step and conjunct, which the solver finishes
  // far sooner than all at once.
  action inductiveStep = all { keyInductive, step }
  action inductiveChange = all { keyInductive, change }
  action inductiveWrite = all { keyInductive, nondet d = DEVICES.oneOf() write(d) }
  action inductivePlant = all { keyInductive, nondet d = DEVICES.oneOf() plant(d) }

  // Each conjunct after the step; anyKeyState itself is not checked.
  val keptWellFormed: bool = lastAction == "any" or wellFormed
  val keptSignersRead: bool = lastAction == "any" or signersRead
  val keptHonestInOrder: bool = lastAction == "any" or honestInOrder
  val keptHonestShapes: bool = lastAction == "any" or honestShapes
  val keptEffectiveHold: bool = lastAction == "any" or effectiveHold
  val keptConfidential: bool = lastAction == "any" or confidential
  val keptReadable: bool = lastAction == "any" or readable
  val keptInductive: bool = lastAction == "any" or keyInductive
}
