// -*- mode: Bluespec; -*-
//
// Write authority and takeovers (app/access.go) over a Control DAG that
// forks: takeover.qnt with concurrent Control changes and their join.
//
// Modelled:
//   - A Control DAG: a change makes a child of a head, so two changes of one
//     head fork it, and a join makes a child of two heads that keeps
//     additions from both branches and lets a removal win (wsp.Merge, with
//     every branch standing; control.qnt checks discarded branches).
//   - Revisions signed by any principal of any Control, naming it, with any
//     parents in storage.
//   - What counts, decided at a head t as the Go code does it:
//     mayWriteBetween walks every Control from the one a revision names to
//     t, and a Control ends the right (lostWrite) when it does not give it
//     and it is an end of the walk or one of its parents gave it, so a
//     Control beside the one a revision names, on a branch that never gave
//     the right, takes nothing. tookOver: a single-parent Control that does
//     not give the right while every Control from the one the revision names
//     to its parent did. vouched: every Control since that took the right
//     lists the revision or one built on it, and at least one did.
//   - A change made at a head lists the heads that count there whose author
//     it takes the right from (listTakeovers), or, made by a device that
//     does not follow the rules, any revisions at all. A join lists none.
//
// The properties are those of takeover.qnt, checked whenever the DAG has one
// head: a device reads only then (control_forked otherwise).
//
// Abstracted away: discarded branches and Control.Kept (control.qnt,
// control_choice.qnt), the policy (a Control lists who may write), contents,
// keys and compactions.
module takeover_fork {
  // ---------------------------------------------------------------- types

  type Dev = str

  type Control = {
    parents: Set[int],
    anc: Set[int],        // its ancestors, itself included
    members: Set[Dev],
    writers: Set[Dev],    // the devices the policy lets env.write
    takeovers: Set[int],  // Control.Takeovers for the environment
  }

  type Rev = {
    author: Dev,
    control: int,         // the Control it names
    parents: Set[int],
    anc: Set[int],        // its ancestors, itself included
    seen: Set[int],       // ghost: the Controls that existed when it was published
  }

  // ------------------------------------------------------------ constants

  pure val DEVICES: Set[Dev] = Set("a", "b", "c")
  pure val NONE: int = -1

  // The bound, genesis included: Controls (a fork and its join) and
  // revisions (one before the fork and one after; a third costs the solver
  // more memory than a runner has).
  pure val MAX_CONTROLS: int = 4
  pure val MAX_REVS: int = 2

  pure val CIDS: Set[int] = 0.to(MAX_CONTROLS - 1)
  pure val RIDS: Set[int] = 0.to(MAX_REVS - 1)

  pure val NO_CONTROL: Control = { parents: Set(), anc: Set(), members: Set(), writers: Set(), takeovers: Set() }
  pure val NO_REV: Rev = { author: "", control: NONE, parents: Set(), anc: Set(), seen: Set() }

  // ---------------------------------------------------------------- state

  var controls: int -> Control
  var nControls: int
  var revs: int -> Rev
  var nRevs: int
  // Ghost: the heads that counted at the head each change was made on.
  var counted: int -> Set[int]
  // Ghost: whether each Control lists the takeovers listTakeovers computes.
  var honest: int -> bool
  // Ghost: the revisions that did not count at a moment with one head.
  var setAside: Set[int]
  // The last step, for counterexamples.
  var lastAction: str
  var lastActor: Dev

  val liveControls: Set[int] = CIDS.filter(j => j < nControls)
  val live: Set[int] = RIDS.filter(i => i < nRevs)

  // The heads of the Control DAG.
  val controlHeads: Set[int] = liveControls.filter(j => liveControls.forall(k => not(controls.get(k).parents.contains(j))))
  val single: bool = controlHeads.size() == 1
  val top: int = controlHeads.fold(NONE, (acc, j) => if (j > acc) j else acc)

  // --------------------------------------------------------- what counts

  // Whether Control j lets d write: a principal with env.write.
  def mayWrite(j: int, d: Dev): bool = controls.get(j).members.contains(d) and controls.get(j).writers.contains(d)

  // ControlView.Since: from and every Control of t's history that from does
  // not precede, so a Control on a branch beside from that t joined counts
  // too; empty when t does not descend from from.
  def since(from: int, t: int): Set[int] =
    if (controls.get(t).anc.contains(from))
      controls.get(t).anc.filter(x => x == from or not(controls.get(from).anc.contains(x)))
    else Set()

  // lostWrite: c does not let d write, and c is an end of the walk or a
  // parent of c did.
  def lost(c: int, from: int, t: int, d: Dev): bool = and {
    not(mayWrite(c, d)),
    c == from or c == t or controls.get(c).parents.exists(p => mayWrite(p, d)),
  }

  // mayWriteBetween: d could write from `from` to t.
  def mayWriteBetween(from: int, t: int, d: Dev): bool = {
    val s = since(from, t)
    s != Set() and s.forall(c => not(lost(c, from, t, d)))
  }

  // AuthorIsCurrent and authorMayWrite (headCurrent): its author could write
  // under every Control from the one it names to t.
  def current(i: int, t: int): bool = mayWriteBetween(revs.get(i).control, t, revs.get(i).author)

  // tookOver: c has one parent, does not let the author write, and every
  // Control from the one the revision names to that parent did.
  def tookOver(c: int, i: int): bool = {
    val r = revs.get(i)
    and {
      controls.get(c).parents.size() == 1,
      not(mayWrite(c, r.author)),
      controls.get(c).parents.forall(p => mayWriteBetween(r.control, p, r.author)),
    }
  }

  // vouched: every Control since the one it names that took the right lists
  // it or a revision built on it, and one did.
  def vouched(i: int, t: int): bool = {
    val r = revs.get(i)
    val takers = since(r.control, t).exclude(Set(r.control)).filter(c => tookOver(c, i))
    takers != Set() and takers.forall(c => controls.get(c).takeovers.exists(l => revs.get(l).anc.contains(i)))
  }

  def trusted(i: int, t: int): bool = current(i, t) or vouched(i, t)

  pure def headsIn(rs: int -> Rev, s: Set[int]): Set[int] =
    s.filter(x => s.forall(y => not(rs.get(y).parents.contains(x))))

  // trustedHeads at Control t: walk down from the heads, stopping at
  // revisions that count; keep those no other one covers.
  def trustedHeads(t: int): Set[int] = {
    val reached = RIDS.fold(headsIn(revs, live), (acc, _round) =>
      acc.union(acc.filter(x => not(trusted(x, t))).fold(Set(), (ps, x) => ps.union(revs.get(x).parents.intersect(live)))))
    val kept = reached.filter(x => trusted(x, t))
    kept.filter(x => kept.forall(y => y == x or not(revs.get(y).anc.contains(x))))
  }

  val heads: Set[int] = if (single) trustedHeads(top) else Set()
  val nowSetAside: Set[int] = if (single) live.filter(i => not(trusted(i, top))) else Set()

  // takeoverHeads at head p: on each path down from a head that counts
  // there, the first revision whose author a Control with principals m and
  // writers w takes the right from, while that author still may write.
  def takeoversFor(p: int, m: Set[Dev], w: Set[Dev]): Set[int] = {
    def listed(x: int): bool = current(x, p) and not(m.contains(revs.get(x).author) and w.contains(revs.get(x).author))
    val reached = RIDS.fold(trustedHeads(p), (acc, _round) =>
      acc.union(acc.filter(x => not(listed(x))).fold(Set(), (ps, x) => ps.union(revs.get(x).parents.intersect(live)))))
    reached.filter(listed)
  }

  // ------------------------------------------------------------- actions

  action init = {
    nondet gm = DEVICES.powerset().oneOf()
    nondet gw = DEVICES.powerset().oneOf()
    all {
      gm != Set(),
      gw.subseteq(gm),
      controls' = CIDS.mapBy(j => if (j == 0) { parents: Set(), anc: Set(0), members: gm, writers: gw, takeovers: Set() } else NO_CONTROL),
      nControls' = 1,
      revs' = RIDS.mapBy(_i => NO_REV),
      nRevs' = 0,
      counted' = CIDS.mapBy(_j => Set()),
      honest' = CIDS.mapBy(_j => true),
      setAside' = Set(),
      lastAction' = "init",
      lastActor' = "",
    }
  }

  // A fork from the start, for bounded checks to reach joins in few steps:
  // the genesis, optionally a revision naming it, and two changes of the
  // genesis, each listing its takeovers honestly or not. The revision comes
  // before both changes, or after the first and before the second (a write
  // that landed after one admin looked, which the other admin then lists).
  action initFork = {
    nondet gm = DEVICES.powerset().oneOf()
    nondet gw = DEVICES.powerset().oneOf()
    nondet ra = DEVICES.oneOf()
    nondet wrote = Set(true, false).oneOf()
    nondet late = Set(true, false).oneOf()
    nondet m1 = DEVICES.powerset().oneOf()
    nondet w1 = DEVICES.powerset().oneOf()
    nondet m2 = DEVICES.powerset().oneOf()
    nondet w2 = DEVICES.powerset().oneOf()
    nondet h1 = Set(true, false).oneOf()
    nondet h2 = Set(true, false).oneOf()
    nondet l1 = Set(Set(), Set(0)).oneOf()
    nondet l2 = Set(Set(), Set(0)).oneOf()
    // The revision counts at the genesis when its author may write there.
    val counts = wrote and gm.contains(ra) and gw.contains(ra)
    pure def honestly(m: Set[Dev], w: Set[Dev], c: bool, a: Dev): Set[int] =
      if (c and not(m.contains(a) and w.contains(a))) Set(0) else Set()
    val t1 = if (late) Set() else if (h1) honestly(m1, w1, counts, ra) else if (wrote) l1 else Set()
    val t2 = if (h2) honestly(m2, w2, counts, ra) else if (wrote) l2 else Set()
    val g = { parents: Set(), anc: Set(0), members: gm, writers: gw, takeovers: Set() }
    all {
      gm != Set(), gw.subseteq(gm),
      m1 != Set(), w1.subseteq(m1),
      m2 != Set(), w2.subseteq(m2),
      wrote implies gm.contains(ra),
      controls' = CIDS.mapBy(j =>
        if (j == 0) g
        else if (j == 1) { parents: Set(0), anc: Set(0, 1), members: m1, writers: w1, takeovers: t1 }
        else if (j == 2) { parents: Set(0), anc: Set(0, 2), members: m2, writers: w2, takeovers: t2 }
        else NO_CONTROL),
      nControls' = 3,
      late implies wrote,
      revs' = RIDS.mapBy(i =>
        if (i == 0 and wrote) { author: ra, control: 0, parents: Set(), anc: Set(0), seen: if (late) Set(0, 1) else Set(0) }
        else NO_REV),
      nRevs' = if (wrote) 1 else 0,
      counted' = CIDS.mapBy(j => if (((j == 1 and not(late)) or j == 2) and counts) Set(0) else Set()),
      honest' = CIDS.mapBy(j => if (j == 1) h1 else if (j == 2) h2 else true),
      setAside' = if (wrote and not(counts)) Set(0) else Set(),
      lastAction' = "initFork",
      lastActor' = "",
    }
  }

  // A principal of Control p changes it: p is the head the device last
  // accepted, which need not be a head any more (a late fork). Two changes
  // of one Control fork the DAG.
  action change(d: Dev, p: int): bool = {
    nondet m = DEVICES.powerset().oneOf()
    nondet w = DEVICES.powerset().oneOf()
    nondet listed = live.powerset().oneOf()
    nondet isHonest = Set(true, false).oneOf()
    all {
      nControls < MAX_CONTROLS,
      liveControls.contains(p),
      controls.get(p).members.contains(d),
      m != Set(),
      w.subseteq(m),
      controls' = controls.set(nControls, {
        parents: Set(p), anc: controls.get(p).anc.union(Set(nControls)),
        members: m, writers: w, takeovers: if (isHonest) takeoversFor(p, m, w) else listed,
      }),
      nControls' = nControls + 1,
      counted' = counted.set(nControls, trustedHeads(p)),
      honest' = honest.set(nControls, isHonest),
      revs' = revs, nRevs' = nRevs,
      setAside' = setAside.union(nowSetAside),
      lastAction' = if (isHonest) "change" else "change: forged takeovers",
      lastActor' = d,
    }
  }

  // wsp.Merge with every branch standing: additions from either branch are
  // kept and a removal wins, against the newest common ancestor.
  pure def merged(base: Set[Dev], x: Set[Dev], y: Set[Dev]): Set[Dev] =
    base.union(x).union(y).exclude(base.exclude(x)).exclude(base.exclude(y))

  // A principal of both heads joins them. A join lists no takeovers: it
  // takes a right only as its branches did.
  action join(d: Dev, x: int, y: int): bool = {
    val cx = controls.get(x)
    val cy = controls.get(y)
    val base = cx.anc.intersect(cy.anc).fold(NONE, (acc, j) => if (j > acc) j else acc)
    val cb = controls.get(base)
    val m = merged(cb.members, cx.members, cy.members)
    all {
      nControls < MAX_CONTROLS,
      x < y,
      controlHeads.contains(x),
      controlHeads.contains(y),
      cx.members.contains(d),
      cy.members.contains(d),
      m != Set(),
      controls' = controls.set(nControls, {
        parents: Set(x, y), anc: cx.anc.union(cy.anc).union(Set(nControls)),
        members: m, writers: merged(cb.writers, cx.writers, cy.writers).intersect(m), takeovers: Set(),
      }),
      nControls' = nControls + 1,
      counted' = counted.set(nControls, Set()),
      honest' = honest.set(nControls, true),
      revs' = revs, nRevs' = nRevs,
      setAside' = setAside.union(nowSetAside),
      lastAction' = "join",
      lastActor' = d,
    }
  }

  // A principal of any Control signs a revision naming it, with any parents
  // in storage.
  action write(d: Dev): bool = {
    nondet c = liveControls.filter(j => controls.get(j).members.contains(d)).oneOf()
    nondet ps = live.powerset().oneOf()
    all {
      nRevs < MAX_REVS,
      liveControls.exists(j => controls.get(j).members.contains(d)),
      revs' = revs.set(nRevs, {
        author: d, control: c, parents: ps,
        anc: ps.fold(Set(nRevs), (acc, p) => acc.union(revs.get(p).anc)),
        seen: liveControls,
      }),
      nRevs' = nRevs + 1,
      controls' = controls, nControls' = nControls, counted' = counted, honest' = honest,
      setAside' = setAside.union(nowSetAside),
      lastAction' = "write",
      lastActor' = d,
    }
  }

  action step = {
    nondet d = DEVICES.oneOf()
    nondet x = CIDS.oneOf()
    nondet y = CIDS.oneOf()
    any { change(d, x), join(d, x, y), write(d) }
  }

  // ----------------------------------------------------------- properties

  // Every head that counts was written by a device the policy let write it
  // under the Control it names.
  val wroteWithRight: bool = heads.forall(h => mayWrite(revs.get(h).control, revs.get(h).author))

  // Revision i was published after a Control in the history of the head,
  // descending from the one i names, took its author's right away.
  def late(i: int): bool = {
    val r = revs.get(i)
    r.seen.exists(j => and {
      j != r.control,
      controls.get(j).anc.contains(r.control),
      controls.get(top).anc.contains(j),
      not(mayWrite(j, r.author)),
    })
  }

  // A late revision never counts, whichever branch the Control that took
  // the right was on.
  val lateWriteSetAside: bool = single implies live.forall(i => late(i) implies not(trusted(i, top)))

  // A revision that stopped counting never counts again.
  val noResurrection: bool = single implies setAside.forall(i => not(trusted(i, top)))

  // A change drops nothing that counted at the head it was made on, as long
  // as it and every change since or beside it listed its takeovers honestly:
  // a concurrent change that takes the same right and leaves the head out
  // drops it, as any change allowed to take a right may. A revision that
  // landed after a change on the other branch took the right is late, and
  // lateWriteSetAside drops it whatever this branch saw.
  val countedSurvives: bool = single implies liveControls.forall(j =>
    (j >= 1 and liveControls.forall(k => (k == j or not(controls.get(j).anc.contains(k))) implies honest.get(k))) implies
      counted.get(j).forall(r => late(r) or heads.exists(h => revs.get(h).anc.contains(r))))

  val takeoverSafety: bool = and { wroteWithRight, lateWriteSetAside, noResurrection, countedSurvives }
}
