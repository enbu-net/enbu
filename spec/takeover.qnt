// -*- mode: Bluespec; -*-
//
// Which revisions of one environment count (app/access.go, app/resource.go):
// write authority over a history of Controls, and the takeovers a Control
// lists (Control.Takeovers), as a state machine for bounded model checking
// with Apalache.
//
// Modelled:
//   - A linear history of Controls, each with its principals, the devices its
//     policy lets write the environment, and its takeovers. control.qnt
//     checks who may change them; here any principal makes any change.
//   - A Control change lists the heads that count, in storage as it is then,
//     whose author it makes a non-member or takes env.write from
//     (listTakeovers loads the environment fresh).
//   - Revisions signed by any principal of any Control it names, with any
//     parents in storage: an honest writer, a stale one, a viewer, or a
//     device removed since. Storage takes whatever is signed.
//   - trustedHeads: a revision counts when its author is still a member and
//     could write under every Control since the one it names (AuthorIsCurrent,
//     authorMayWrite), or when a Control since vouched for it (vouched); a
//     head that does not count is set aside and its parents stand in for it.
//
// Abstracted away: signatures and digests, forks of the Control DAG,
// contents and keys (keys.qnt), compactions (keptByCompaction) and the
// stranded revisions of a write that crosses one.
module takeover {
  // ---------------------------------------------------------------- types

  type Dev = str

  type Control = {
    members: Set[Dev],
    writers: Set[Dev],    // the devices the policy lets env.write
    takeovers: Set[int],  // Control.Takeovers for the environment
  }

  type Rev = {
    author: Dev,
    control: int,      // the Control it names
    parents: Set[int],
    anc: Set[int],     // its ancestors, itself included
    at: int,           // ghost: how many Controls existed when it was published
  }

  // ------------------------------------------------------------ constants

  pure val DEVICES: Set[Dev] = Set("a", "b", "c")

  // The bound, genesis included: Controls and revisions.
  pure val MAX_CONTROLS: int = 3
  pure val MAX_REVS: int = 3

  pure val CIDS: Set[int] = 0.to(MAX_CONTROLS - 1)
  pure val RIDS: Set[int] = 0.to(MAX_REVS - 1)

  pure val NO_CONTROL: Control = { members: Set(), writers: Set(), takeovers: Set() }
  pure val NO_REV: Rev = { author: "", control: -1, parents: Set(), anc: Set(), at: 0 }

  // ---------------------------------------------------------------- state

  var controls: int -> Control
  var nControls: int
  var revs: int -> Rev
  var nRevs: int
  // Ghost: the heads that counted when each Control was made.
  var counted: int -> Set[int]
  // Ghost: the revisions that did not count after some step.
  var setAside: Set[int]
  // The last step, for counterexamples and ITF traces.
  var lastAction: str
  var lastActor: Dev

  // The newest Control.
  val top: int = nControls - 1
  val live: Set[int] = RIDS.filter(i => i < nRevs)

  // --------------------------------------------------------- what counts

  // The Controls from the one r names up to t.
  pure def span(r: Rev, t: int): Set[int] = CIDS.filter(j => r.control <= j and j <= t)

  // AuthorIsCurrent and authorMayWrite (mayWriteSince): a member that could
  // write under every Control from the one it names to t.
  def current(i: int, t: int): bool = {
    val r = revs.get(i)
    span(r, t).forall(j => controls.get(j).members.contains(r.author) and controls.get(j).writers.contains(r.author))
  }

  // vouched: its author could write under the Control it names, and a
  // Control since listed it.
  def vouched(i: int, t: int): bool = {
    val r = revs.get(i)
    and {
      controls.get(r.control).writers.contains(r.author),
      span(r, t).exists(j => j > r.control and controls.get(j).takeovers.contains(i)),
    }
  }

  def trusted(i: int, t: int): bool = current(i, t) or vouched(i, t)

  pure def headsIn(rs: int -> Rev, s: Set[int]): Set[int] =
    s.filter(x => s.forall(y => not(rs.get(y).parents.contains(x))))

  // trustedHeads over the revisions s under Control t: walk down from the
  // heads, stopping at revisions that count; keep those no other one covers.
  // A parent is an earlier revision, so MAX_REVS rounds reach every one.
  def trustedHeads(s: Set[int], t: int): Set[int] = {
    val reached = RIDS.fold(headsIn(revs, s), (acc, _round) =>
      acc.union(acc.filter(x => not(trusted(x, t))).fold(Set(), (ps, x) => ps.union(revs.get(x).parents.intersect(s)))))
    val kept = reached.filter(x => trusted(x, t))
    kept.filter(x => kept.forall(y => y == x or not(revs.get(y).anc.contains(x))))
  }

  val heads: Set[int] = trustedHeads(live, top)
  val nowSetAside: Set[int] = live.filter(i => not(trusted(i, top)))

  // listTakeovers: the heads that count now whose author a Control with
  // principals m and writers w makes a non-member or takes env.write from.
  def takeoversFor(m: Set[Dev], w: Set[Dev]): Set[int] =
    heads.filter(h => current(h, top) and not(m.contains(revs.get(h).author) and w.contains(revs.get(h).author)))

  // ------------------------------------------------------------- actions

  action init = {
    nondet gm = DEVICES.powerset().oneOf()
    nondet gw = DEVICES.powerset().oneOf()
    all {
      gm != Set(),
      gw.subseteq(gm),
      controls' = CIDS.mapBy(j => if (j == 0) { members: gm, writers: gw, takeovers: Set() } else NO_CONTROL),
      nControls' = 1,
      revs' = RIDS.mapBy(_i => NO_REV),
      nRevs' = 0,
      counted' = CIDS.mapBy(_j => Set()),
      setAside' = Set(),
      lastAction' = "init",
      lastActor' = "",
    }
  }

  // A principal of the newest Control changes it, listing the heads whose
  // author the change takes env.write from (listTakeovers).
  action change(d: Dev): bool = {
    nondet m = DEVICES.powerset().oneOf()
    nondet w = DEVICES.powerset().oneOf()
    val now = trustedHeads(live, top)
    val taken = takeoversFor(m, w)
    all {
      nControls < MAX_CONTROLS,
      controls.get(top).members.contains(d),
      m != Set(),
      w.subseteq(m),
      controls' = controls.set(nControls, { members: m, writers: w, takeovers: taken }),
      nControls' = nControls + 1,
      counted' = counted.set(nControls, now),
      revs' = revs, nRevs' = nRevs,
      setAside' = setAside.union(nowSetAside),
      lastAction' = "change",
      lastActor' = d,
    }
  }

  // A principal of any Control signs a revision naming it, with any parents
  // in storage.
  action write(d: Dev): bool = {
    nondet c = CIDS.filter(j => j < nControls and controls.get(j).members.contains(d)).oneOf()
    nondet ps = live.powerset().oneOf()
    all {
      nRevs < MAX_REVS,
      CIDS.exists(j => j < nControls and controls.get(j).members.contains(d)),
      revs' = revs.set(nRevs, {
        author: d, control: c, parents: ps,
        anc: ps.fold(Set(nRevs), (acc, p) => acc.union(revs.get(p).anc)),
        at: nControls,
      }),
      nRevs' = nRevs + 1,
      controls' = controls, nControls' = nControls, counted' = counted,
      setAside' = setAside.union(nowSetAside),
      lastAction' = "write",
      lastActor' = d,
    }
  }

  action step = {
    nondet d = DEVICES.oneOf()
    any { change(d), write(d) }
  }

  // ----------------------------------------------------------- properties

  // Every head that counts was written by a device the policy let write it
  // under the Control it names: a viewer's signature adds nothing.
  val wroteWithRight: bool = heads.forall(h => controls.get(revs.get(h).control).writers.contains(revs.get(h).author))

  // A revision published after a Control took its author's right to write
  // (a write that landed after the admin looked) never counts, whatever
  // Control it names.
  val lateWriteSetAside: bool = live.forall(i => {
    val r = revs.get(i)
    CIDS.exists(j => r.control < j and j < r.at and not(controls.get(j).writers.contains(r.author) and controls.get(j).members.contains(r.author)))
      implies not(trusted(i, top))
  })

  // A revision that stopped counting never counts again, even when its
  // author may write again: devices that dropped it agree with those that
  // never saw it.
  val noResurrection: bool = setAside.forall(i => not(trusted(i, top)))

  // A Control change drops nothing that counted when it was made: every
  // head that counted then is, or is below, a head that counts now.
  val countedSurvives: bool = CIDS.forall(j => (1 <= j and j <= top) implies
    counted.get(j).forall(r => heads.exists(h => revs.get(h).anc.contains(r))))

  val takeoverSafety: bool = and { wroteWithRight, lateWriteSetAside, noResurrection, countedSurvives }
}
