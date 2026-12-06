// -*- mode: Bluespec; -*-
//
// Two admins founding the workspace again at once (Control.Successor,
// wsp.namedSuccessor): which successor the old Control DAG ends up naming,
// and whether a device that followed one can be left in a workspace the DAG
// no longer names. refound.qnt models one founder racing writes; this module
// leaves content out and keeps only the namings.
//
// Modelled:
//   - The old Control DAG: each Control names no successor, one still
//     pending, or one carried, and a child inherits its parent's naming.
//   - Publishing races loading: a device publishes on a Control that was the
//     only head when it loaded (wasHead), which by then may have children,
//     so the DAG forks (LoadControl accepts a child of any Control).
//   - Founder x names genesis 1 and founder y genesis 2: each names its
//     successor pending on a Control naming none, then carried on a Control
//     naming its own pending one (completeFounding). Any admin may publish
//     an unrelated change, and an admin joins heads it loaded, which by then
//     may be heads no more, with the merge rule below (namedSuccessor).
//   - A device follows when the only head names a carried successor
//     (followSuccessor): it leaves the old DAG for good.
//
// The rule this checks: a successor some head's own history named and that
// head no longer names lost a join already and loses again; then a carried
// naming beats a pending one, since a device may have followed it; then the
// smaller genesis wins. Comparing against the merge base instead strands a
// follower: a resolution published late leaves two bases. Ordering by
// genesis alone strands one when a pending naming arrives late.
//
// Left out: content and writes (refound.qnt), signatures and access
// (control.qnt), and discarded branches.
module founders {
  type Dev = str
  // g: the genesis named (0 none), carried: named carried, not pending.
  type Naming = { g: int, carried: bool }
  type Node = { parents: Set[int], anc: Set[int], height: int, naming: Naming }

  pure val NONE: Naming = { g: 0, carried: false }
  pure val DEVICES: Set[Dev] = Set("x", "y", "m")
  pure val FOUNDS: Dev -> int = Map("x" -> 1, "y" -> 2)
  pure val MAX_NODES: int = 10

  var nodes: int -> Node
  var count: int
  var heads: Set[int]
  // Controls that were once the only head: what a device may have loaded.
  var wasHead: Set[int]
  // Every set of heads so far: what a resolver may have loaded.
  var wasHeads: Set[Set[int]]
  // Where each device works: 0 the old workspace, else the genesis it followed.
  var home: Dev -> int
  var lastAction: str

  // ----------------------------------------------------------- the merge

  // lessNaming is lessSuccessor: a carried naming before any pending one
  // (a device may have followed it), then by genesis.
  pure def lessNaming(a: Naming, b: Naming): bool =
    if (a.carried != b.carried) a.carried else a.g < b.g

  // A genesis is superseded when a head descends from a Control naming it
  // but names another: some join there already chose against it.
  def superseded(hs: Set[int], g: int): bool =
    hs.exists(h => nodes.get(h).naming.g != g and nodes.get(h).anc.exists(a => nodes.get(a).naming.g == g))

  def before(hs: Set[int], a: Naming, b: Naming): bool =
    if (superseded(hs, a.g) != superseded(hs, b.g)) not(superseded(hs, a.g)) else lessNaming(a, b)

  // namedSuccessor: the first naming of any head in the order before, none
  // last: a successor is never named away, so the base adds nothing.
  def mergedNaming(hs: Set[int]): Naming =
    hs.fold(NONE, (out, h) => {
      val n = nodes.get(h).naming
      if (n.g != 0 and (out.g == 0 or before(hs, n, out))) n else out
    })

  // ------------------------------------------------------------- actions

  action publish(parents: Set[int], naming: Naming, what: str): bool = all {
    count < MAX_NODES,
    val anc = parents.fold(Set(count), (acc, p) => acc.union(nodes.get(p).anc))
    val height = parents.fold(0, (m, p) => if (nodes.get(p).height > m) nodes.get(p).height else m) + 1
    val hs = heads.exclude(parents).union(Set(count))
    all {
      nodes' = nodes.put(count, { parents: parents, anc: anc, height: height, naming: naming }),
      count' = count + 1,
      heads' = hs,
      wasHead' = if (hs.size() == 1) wasHead.union(hs) else wasHead,
      wasHeads' = wasHeads.union(Set(hs)),
      home' = home,
      lastAction' = what,
    },
  }

  action init = all {
    nodes' = Map(0 -> { parents: Set(), anc: Set(0), height: 0, naming: NONE }),
    count' = 1,
    heads' = Set(0),
    wasHead' = Set(0),
    wasHeads' = Set(Set(0)),
    home' = DEVICES.mapBy(_ => 0),
    lastAction' = "init",
  }

  action namePending(f: Dev): bool =
    nondet p = wasHead.oneOf()
    all {
      nodes.get(p).naming == NONE,
      publish(Set(p), { g: FOUNDS.get(f), carried: false }, "namePending"),
    }

  action nameCarried(f: Dev): bool =
    nondet p = wasHead.oneOf()
    all {
      nodes.get(p).naming == { g: FOUNDS.get(f), carried: false },
      publish(Set(p), { g: FOUNDS.get(f), carried: true }, "nameCarried"),
    }

  // An admin's unrelated change, inheriting its parent's naming.
  action change: bool =
    nondet p = wasHead.oneOf()
    publish(Set(p), nodes.get(p).naming, "change")

  action join: bool =
    nondet hs = wasHeads.oneOf()
    all {
      hs.size() > 1,
      publish(hs, mergedNaming(hs), "join"),
    }

  action follow(d: Dev): bool = all {
    home.get(d) == 0,
    heads.size() == 1,
    nondet h = heads.oneOf()
    val n = nodes.get(h).naming
    all {
      n.carried,
      home' = home.set(d, n.g),
      nodes' = nodes, count' = count, heads' = heads, wasHead' = wasHead, wasHeads' = wasHeads,
      lastAction' = "follow",
    },
  }

  action step = any {
    nondet f = FOUNDS.keys().oneOf()
    any { namePending(f), nameCarried(f) },
    change,
    join,
    nondet d = DEVICES.oneOf()
    follow(d),
  }

  // ---------------------------------------------------------- invariants

  // A device that followed a successor is never left behind: whatever the
  // heads are, their merge names the successor it followed, carried.
  val noneLeftBehind: bool = DEVICES.forall(d =>
    home.get(d) != 0 implies mergedNaming(heads) == { g: home.get(d), carried: true })

  // Devices never end up in two workspaces.
  val oneSuccessor: bool = DEVICES.forall(d => DEVICES.forall(e =>
    (home.get(d) != 0 and home.get(e) != 0) implies home.get(d) == home.get(e)))

  val safety: bool = noneLeftBehind and oneSuccessor
}
