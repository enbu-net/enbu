// -*- mode: Bluespec; -*-
//
// The key bundles of one environment (pkg/protocol/keys.go, app/keys*.go), as
// a state machine for bounded model checking with Apalache.
//
// Modelled:
//   - A linear history of Controls, each with its principals and the devices
//     its policy lets read the environment. control.qnt checks who may change
//     them; here any change happens.
//   - Key bundles: a key of its own wrapped for some readers, chaining the
//     keys of its parents (rotateKeys), or an extension wrapping the key of
//     the bundle it extends for more readers (extendKeys). The author of a key
//     holds it; a wrap gives it to a reader; a key gives every key its bundle
//     chains.
//   - Writes by a reader, sealed with the key protocol.PlanKeys picks: reuse
//     a current head it opens, extend the one head for added readers, or
//     rotate, chaining the heads it opens (openableHeads).
//   - Any device that may not read the environment now, signing as a
//     principal of any Control any bundle storage accepts: a key of its own
//     for anyone, or an extension of a key it holds. Storage takes whatever is
//     signed, so a non-reader, a stale device or a removed one publishes
//     alike. A current reader can always hand on what it reads, so the
//     readers are honest.
//
// Abstracted away: signatures and digests (an id stands for a digest; PlanKeys
// takes the first current head by digest, the model any), the policy (a
// Control lists its readers), the content of revisions, compactions and
// purges, and more than one environment.
module keys {
  // ---------------------------------------------------------------- types

  type Dev = str

  type Control = {
    members: Set[Dev],
    readers: Set[Dev],  // the devices the policy lets env.read
  }

  type Bundle = {
    base: int,          // the bundle it extends, NONE for a key of its own
    parents: Set[int],  // the bundles whose keys it chains (its base, for an extension)
    readers: Set[Dev],  // the devices it wraps its key for
    author: Dev,
    control: int,       // the Control it names
    key: int,           // ghost: which key it carries (its own id, or its base's key)
  }

  // A revision, by what decides who opens it.
  type Data = { bundle: int, control: int }

  // What PlanKeys was given for a write: the heads, those the device opens,
  // and those whose author is current.
  type Planned = { heads: Set[int], opens: Set[int], current: Set[int] }

  // ------------------------------------------------------------ constants

  pure val DEVICES: Set[Dev] = Set("a", "b", "c")
  pure val NONE: int = -1

  // The bound, apart from genesis: Controls, bundles and revisions. Each step
  // publishes at most one of each kind.
  pure val MAX_CONTROLS: int = 3
  pure val MAX_BUNDLES: int = 3
  pure val MAX_DATA: int = 2

  pure val CIDS: Set[int] = 0.to(MAX_CONTROLS - 1)
  pure val BIDS: Set[int] = 0.to(MAX_BUNDLES - 1)
  pure val DIDS: Set[int] = 0.to(MAX_DATA - 1)

  pure val NO_CONTROL: Control = { members: Set(), readers: Set() }
  pure val NO_BUNDLE: Bundle = { base: NONE, parents: Set(), readers: Set(), author: "", control: NONE, key: NONE }
  pure val NO_DATA: Data = { bundle: NONE, control: NONE }
  pure val NO_PLAN: Planned = { heads: Set(), opens: Set(), current: Set() }

  // ---------------------------------------------------------------- state

  var controls: int -> Control
  var nControls: int
  var bundles: int -> Bundle
  var nBundles: int
  var data: int -> Data
  var nData: int
  // Ghost: the devices that ever signed a bundle while they could not read.
  var corrupt: Set[Dev]
  // The last step, for counterexamples and ITF traces.
  var lastAction: str
  var lastActor: Dev
  // Ghost, for replaying a trace against protocol.PlanKeys: what a write's
  // device knew of the heads before it (keys_itf_test.go in pkg/protocol).
  var planned: Planned

  // The newest Control.
  val top: int = nControls - 1
  val now: Control = controls.get(top)
  val liveBundles: Set[int] = BIDS.filter(i => i < nBundles)
  val liveData: Set[int] = DIDS.filter(i => i < nData)

  // ------------------------------------------------------------- bundles

  // KeyHeads: the bundles no other bundle names as a parent.
  val keyHeads: Set[int] = liveBundles.filter(i => liveBundles.forall(j => not(bundles.get(j).parents.contains(i))))

  // KeysAuthorIsCurrent: a principal of the newest Control whose membership has not
  // broken since the Control the bundle names.
  def authorCurrent(i: int): bool = {
    val b = bundles.get(i)
    CIDS.forall(j => (b.control <= j and j <= top) implies controls.get(j).members.contains(b.author))
  }

  // EffectiveReaders for every bundle: its own readers and, for an extension
  // whose author reads the base key, those of the base. An extension names
  // an earlier bundle, so MAX_BUNDLES rounds reach every chain.
  def effOf(eff: int -> Set[Dev], i: int): Set[Dev] = {
    val b = bundles.get(i)
    if (b.base == NONE) b.readers
    else if (eff.get(b.base).contains(b.author)) eff.get(b.base).union(b.readers)
    else eff.get(b.base)
  }

  val effective: int -> Set[Dev] =
    BIDS.fold(BIDS.mapBy(_i => Set()), (eff, _round) => BIDS.mapBy(i => if (i < nBundles) effOf(eff, i) else Set()))

  // KeyHolders: the effective readers and the author of every extension
  // along the chain, who may hold the key some other way even when it does
  // not read the base key.
  def holdersOf(hs: int -> Set[Dev], i: int): Set[Dev] = {
    val b = bundles.get(i)
    if (b.base == NONE) b.readers
    else if (effective.get(b.base).contains(b.author)) hs.get(b.base).union(b.readers)
    else hs.get(b.base).union(Set(b.author))
  }

  val mayHold: int -> Set[Dev] =
    BIDS.fold(BIDS.mapBy(_i => Set()), (hs, _round) => BIDS.mapBy(i => if (i < nBundles) holdersOf(hs, i) else Set()))

  // KeyInput.current: wrapped for exactly the readers by a current member,
  // and nobody else may hold the key.
  def current(i: int): bool = and {
    authorCurrent(i),
    effective.get(i) == now.readers,
    mayHold.get(i).subseteq(now.readers),
  }

  // ---------------------------------------------------------- who holds what

  // The keys d holds: those it made or was wrapped, and every key a key it
  // holds chains. A chain names earlier bundles, so MAX_BUNDLES rounds close it.
  def holds(d: Dev): Set[int] = {
    val direct = liveBundles.filter(i => bundles.get(i).author == d or bundles.get(i).readers.contains(d)).map(i => bundles.get(i).key)
    BIDS.fold(direct, (known, _round) => known.union(
      liveBundles.filter(i => known.contains(bundles.get(i).key))
        .fold(Set(), (acc, i) => acc.union(bundles.get(i).parents.map(p => bundles.get(p).key)))))
  }

  def opens(d: Dev, i: int): bool = holds(d).contains(bundles.get(i).key)

  // openableHeads: the newest bundles d opens.
  def openableHeads(d: Dev): Set[int] = {
    val open = liveBundles.filter(i => opens(d, i))
    open.filter(i => open.forall(j => not(bundles.get(j).parents.contains(i))))
  }

  // ------------------------------------------------------------- actions

  action init = {
    nondet gm = DEVICES.powerset().oneOf()
    nondet gr = DEVICES.powerset().oneOf()
    all {
      gm != Set(),
      gr.subseteq(gm),
      controls' = CIDS.mapBy(j => if (j == 0) { members: gm, readers: gr } else NO_CONTROL),
      nControls' = 1,
      bundles' = BIDS.mapBy(_i => NO_BUNDLE),
      nBundles' = 0,
      data' = DIDS.mapBy(_i => NO_DATA),
      nData' = 0,
      corrupt' = Set(),
      lastAction' = "init",
      lastActor' = "",
      planned' = NO_PLAN,
    }
  }

  // A Control change: any principals and readers (control.qnt checks who may
  // make it).
  action change = {
    nondet m = DEVICES.powerset().oneOf()
    nondet r = DEVICES.powerset().oneOf()
    all {
      nControls < MAX_CONTROLS,
      m != Set(),
      r.subseteq(m),
      controls' = controls.set(nControls, { members: m, readers: r }),
      nControls' = nControls + 1,
      bundles' = bundles, nBundles' = nBundles, data' = data, nData' = nData, corrupt' = corrupt,
      lastAction' = "change",
      lastActor' = "",
      planned' = NO_PLAN,
    }
  }

  pure def withBundle(bs: int -> Bundle, n: int, b: Bundle): int -> Bundle = bs.set(n, b)

  // A reader writes a revision, sealed as PlanKeys decides.
  action write(d: Dev): bool = {
    val reusable = keyHeads.filter(h => current(h) and opens(d, h))
    val single = keyHeads.size() == 1
    val h1 = keyHeads.fold(NONE, (_acc, h) => h)
    val canExtend = and {
      single,
      authorCurrent(h1),
      opens(d, h1),
      mayHold.get(h1).subseteq(now.readers),
      now.readers.exclude(effective.get(h1)) != Set(),
    }
    all {
      now.readers.contains(d),
      nData < MAX_DATA,
      if (reusable != Set()) {
        nondet h = reusable.oneOf()
        all {
          data' = data.set(nData, { bundle: h, control: top }),
          bundles' = bundles, nBundles' = nBundles,
          lastAction' = "write: reuse",
        }
      } else if (canExtend) all {
        nBundles < MAX_BUNDLES,
        bundles' = withBundle(bundles, nBundles, {
          base: h1, parents: Set(h1), readers: now.readers.exclude(effective.get(h1)),
          author: d, control: top, key: bundles.get(h1).key,
        }),
        nBundles' = nBundles + 1,
        data' = data.set(nData, { bundle: nBundles, control: top }),
        lastAction' = "write: extend",
      } else all {
        nBundles < MAX_BUNDLES,
        bundles' = withBundle(bundles, nBundles, {
          base: NONE, parents: openableHeads(d), readers: now.readers,
          author: d, control: top, key: nBundles,
        }),
        nBundles' = nBundles + 1,
        data' = data.set(nData, { bundle: nBundles, control: top }),
        lastAction' = "write: rotate",
      },
      nData' = nData + 1,
      controls' = controls, nControls' = nControls, corrupt' = corrupt,
      lastActor' = d,
      planned' = { heads: keyHeads, opens: keyHeads.filter(h => opens(d, h)), current: keyHeads.filter(h => authorCurrent(h)) },
    }
  }

  // A device that may not read now signs, as a principal of any Control, a
  // bundle: a key of its own for anyone, chaining keys it holds, or an
  // extension of a key it holds for anyone.
  action plant(d: Dev): bool = {
    nondet c = CIDS.filter(j => j < nControls and controls.get(j).members.contains(d)).oneOf()
    nondet r = DEVICES.powerset().oneOf()
    nondet base = liveBundles.union(Set(NONE)).oneOf()
    nondet ps = liveBundles.powerset().oneOf()
    val own = base == NONE
    all {
      nBundles < MAX_BUNDLES,
      not(now.readers.contains(d)),
      CIDS.exists(j => j < nControls and controls.get(j).members.contains(d)),
      if (own) ps.forall(p => opens(d, p)) else opens(d, base),
      // Keys.validate: a key of its own lists its author among its readers,
      // since its author made it and holds it. Without this rule a member
      // that may not read wraps a key of its own for exactly the readers,
      // and their next write reuses it (spec/README.md).
      own implies r.contains(d),
      bundles' = withBundle(bundles, nBundles, {
        base: base,
        parents: if (own) ps else Set(base),
        readers: r,
        author: d,
        control: c,
        key: if (own) nBundles else bundles.get(base).key,
      }),
      nBundles' = nBundles + 1,
      controls' = controls, nControls' = nControls, data' = data, nData' = nData,
      corrupt' = corrupt.union(Set(d)),
      lastAction' = "plant",
      lastActor' = d,
      planned' = NO_PLAN,
    }
  }

  action step = {
    nondet d = DEVICES.oneOf()
    any { change, write(d), plant(d) }
  }

  // ----------------------------------------------------------- properties

  // The devices that hold the key of revision x.
  def holders(x: int): Set[Dev] = DEVICES.filter(d => holds(d).contains(bundles.get(data.get(x).bundle).key))

  // Whoever the policy lets read at the revision's Control or since.
  def readersSince(c: int): Set[Dev] =
    CIDS.filter(j => c <= j and j <= top).fold(Set(), (acc, j) => acc.union(controls.get(j).readers))

  // Nobody opens a revision unless the policy let them read the environment
  // when it was written or since: a device that never had access, or lost it
  // before the write, opens nothing whatever bundles it signs. This holds as
  // long as none of the devices that could read it ever signed a bundle
  // while locked out, since one that read it can always hand on what it read.
  val confidential: bool = liveData.forall(x => {
    val since = readersSince(data.get(x).control)
    since.intersect(corrupt) == Set() implies holders(x).subseteq(since)
  })

  // Every reader at a revision's Control holds its key: a write locks out
  // none of the devices it is for.
  val readable: bool = liveData.forall(x => controls.get(data.get(x).control).readers.subseteq(holders(x)))

  val keySafety: bool = and { confidential, readable }
}
