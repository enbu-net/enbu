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
//     (listTakeovers loads the environment fresh), or, made by a device that
//     does not follow the rules, any revisions at all: nothing refuses a
//     Control for the takeovers it lists.
//   - Revisions signed by any principal of any Control it names, with any
//     parents in storage: an honest writer, a stale one, a viewer, or a
//     device removed since. Storage takes whatever is signed.
//   - trustedHeads: a revision counts when its author is still a member and
//     could write under every Control since the one it names (AuthorIsCurrent,
//     authorMayWrite), or when the Control that took its author's right away
//     vouched for it (vouched, tookOver); a head that does not count is set
//     aside and its parents stand in for it.
//
//   - Compactions: any principal of the newest Control (a policy may give
//     history.compact to anyone; the default gives it to admins who write)
//     publishes a Control listing a record: a floor and the revisions it
//     removes, which storage deletes at some later step. An honest one
//     floors a revision that counts and removes what lies beneath it; any
//     other floors and removes whatever it likes. A removed revision never
//     counts, even while storage still shows it (Compacted.Mergeable), and a
//     floor counts when it counted under the Control before the first one
//     that listed it (keptByCompaction).
//
// Abstracted away: signatures and digests, forks of the Control DAG,
// contents and keys (keys.qnt), and the stranded revisions of a write that
// crosses a compaction.
module takeover {
  // ---------------------------------------------------------------- types

  type Dev = str

  type Control = {
    author: Dev,
    members: Set[Dev],
    writers: Set[Dev],    // the devices the policy lets env.write
    takeovers: Set[int],  // Control.Takeovers for the environment
    // The compaction records the Control lists, inherited: their floors and
    // the revisions they remove.
    floors: Set[int],
    removed: Set[int],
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

  pure val NO_CONTROL: Control = { author: "", members: Set(), writers: Set(), takeovers: Set(), floors: Set(), removed: Set() }
  pure val NO_REV: Rev = { author: "", control: -1, parents: Set(), anc: Set(), at: 0 }

  // ---------------------------------------------------------------- state

  var controls: int -> Control
  var nControls: int
  var revs: int -> Rev
  var nRevs: int
  // The revisions storage deleted for a compaction.
  var deleted: Set[int]
  // Ghost: the heads that counted when each Control was made.
  var counted: int -> Set[int]
  // Ghost: whether each Control lists the takeovers listTakeovers computes.
  var honest: int -> bool
  // Ghost: the revisions that did not count after some step.
  var setAside: Set[int]
  // Ghost: the heads that counted before the last step, for ITF traces.
  var prevHeads: Set[int]
  // The last step, for counterexamples and ITF traces.
  var lastAction: str
  var lastActor: Dev

  // The newest Control.
  val top: int = nControls - 1
  val live: Set[int] = RIDS.filter(i => i < nRevs and not(deleted.contains(i)))

  // The revisions storage still holds that i is built on, itself included:
  // Graph.Ancestors, which cannot cross a revision storage deleted.
  def liveAnc(i: int): Set[int] =
    RIDS.fold(Set(i), (acc, _round) => acc.union(acc.fold(Set(), (ps, x) => ps.union(revs.get(x).parents.intersect(live)))))

  // --------------------------------------------------------- what counts

  // The Controls from the one r names up to t.
  pure def span(r: Rev, t: int): Set[int] = CIDS.filter(j => r.control <= j and j <= t)

  // AuthorIsCurrent and authorMayWrite (mayWriteSince): a member that could
  // write under every Control from the one it names to t.
  def current(i: int, t: int): bool = {
    val r = revs.get(i)
    span(r, t).forall(j => mayWrite(j, r.author))
  }

  // Whether Control j lets d write: a principal with env.write.
  def mayWrite(j: int, d: Dev): bool = controls.get(j).members.contains(d) and controls.get(j).writers.contains(d)

  // vouched and tookOver: a Control since the one it names listed it, or a
  // revision storage holds built on it, and is the one that took the right
  // away: every Control from the one it names to the one before let its
  // author write, and that Control does not. Any principal may list any
  // revision in a change it is allowed to make, so a listing counts only
  // where it says what the history shows.
  def vouched(i: int, t: int): bool = {
    val r = revs.get(i)
    CIDS.exists(j => and {
      r.control < j,
      j <= t,
      controls.get(j).takeovers.exists(l => l == i or (live.contains(l) and liveAnc(l).contains(i))),
      CIDS.forall(k => (r.control <= k and k < j) implies mayWrite(k, r.author)),
      not(mayWrite(j, r.author)),
    })
  }

  // keptByCompaction: a floor of a record Control t lists, shown in storage,
  // that counted (earned) under the Control before the first one from the
  // one it names to t that listed it. A record is believed only for a
  // revision that counted then, whoever computed it.
  def kept(i: int, t: int): bool = {
    val r = revs.get(i)
    val listers = span(r, t).filter(j => controls.get(j).floors.contains(i))
    val first = listers.fold(MAX_CONTROLS, (m, j) => if (j < m) j else m)
    and {
      controls.get(t).floors.contains(i),
      not(deleted.contains(i)),
      listers != Set(),
      r.control < first,
      earned(i, first - 1),
    }
  }

  // Whether revision i counts under Control t, apart from compactions.
  def earned(i: int, t: int): bool = current(i, t) or vouched(i, t)

  // A revision a record removes is history even while storage shows it.
  def trusted(i: int, t: int): bool = not(controls.get(t).removed.contains(i)) and (earned(i, t) or kept(i, t))

  pure def headsIn(rs: int -> Rev, s: Set[int]): Set[int] =
    s.filter(x => s.forall(y => not(rs.get(y).parents.contains(x))))

  // trustedHeads over the revisions s under Control t: walk down from the
  // heads, stopping at revisions that count; keep those no other one covers.
  // A parent is an earlier revision, so MAX_REVS rounds reach every one.
  def trustedHeads(s: Set[int], t: int): Set[int] = {
    val reached = RIDS.fold(headsIn(revs, s), (acc, _round) =>
      acc.union(acc.filter(x => not(trusted(x, t))).fold(Set(), (ps, x) => ps.union(revs.get(x).parents.intersect(s)))))
    val kept = reached.filter(x => trusted(x, t))
    kept.filter(x => kept.forall(y => y == x or not(liveAnc(y).contains(x))))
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
      controls' = CIDS.mapBy(j => if (j == 0) { ...NO_CONTROL, members: gm, writers: gw } else NO_CONTROL),
      nControls' = 1,
      revs' = RIDS.mapBy(_i => NO_REV),
      nRevs' = 0,
      deleted' = Set(),
      counted' = CIDS.mapBy(_j => Set()),
      honest' = CIDS.mapBy(_j => true),
      setAside' = Set(),
      prevHeads' = Set(),
      lastAction' = "init",
      lastActor' = "",
    }
  }

  // A principal of the newest Control changes it. An honest device lists the
  // heads whose author the change takes env.write from (listTakeovers); any
  // other lists whatever revisions it likes, since no Control change is
  // refused for the takeovers it lists.
  action change(d: Dev): bool = {
    nondet m = DEVICES.powerset().oneOf()
    nondet w = DEVICES.powerset().oneOf()
    nondet listed = live.powerset().oneOf()
    nondet isHonest = Set(true, false).oneOf()
    val now = trustedHeads(live, top)
    val taken = if (isHonest) takeoversFor(m, w) else listed
    all {
      nControls < MAX_CONTROLS,
      controls.get(top).members.contains(d),
      m != Set(),
      w.subseteq(m),
      controls' = controls.set(nControls, { ...controls.get(top), author: d, members: m, writers: w, takeovers: taken }),
      nControls' = nControls + 1,
      counted' = counted.set(nControls, now),
      honest' = honest.set(nControls, isHonest),
      revs' = revs, nRevs' = nRevs, deleted' = deleted,
      setAside' = setAside.union(nowSetAside),
      prevHeads' = now,
      lastAction' = if (isHonest) "change" else "change: forged takeovers",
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
      controls' = controls, nControls' = nControls, counted' = counted, honest' = honest, deleted' = deleted,
      setAside' = setAside.union(nowSetAside),
      prevHeads' = heads,
      lastAction' = "write",
      lastActor' = d,
    }
  }

  // A principal of the newest Control compacts the history (enbu history
  // compact): a Control listing a record; storage deletes what it removes
  // later (drop), so a removed revision may still be shown. An honest one
  // floors a revision that counts and removes the history beneath it; any
  // other floors and removes any revisions.
  action compact(d: Dev): bool = {
    nondet f = live.oneOf()
    nondet forged = live.powerset().oneOf()
    nondet isHonest = Set(true, false).oneOf()
    val now = trustedHeads(live, top)
    val below = liveAnc(f).exclude(Set(f))
    val rem = if (isHonest) below else forged.exclude(Set(f))
    all {
      nControls < MAX_CONTROLS,
      live != Set(),
      controls.get(top).members.contains(d),
      isHonest implies trusted(f, top),
      controls' = controls.set(nControls, {
        ...controls.get(top), author: d, takeovers: Set(),
        floors: controls.get(top).floors.union(Set(f)), removed: controls.get(top).removed.union(rem),
      }),
      nControls' = nControls + 1,
      counted' = counted.set(nControls, now),
      honest' = honest.set(nControls, isHonest),
      revs' = revs, nRevs' = nRevs,
      deleted' = deleted,
      setAside' = setAside.union(nowSetAside),
      prevHeads' = now,
      lastAction' = if (isHonest) "compact" else "compact: forged record",
      lastActor' = d,
    }
  }

  // Storage deletes a revision a record the newest Control lists removes.
  action drop = {
    nondet i = live.intersect(controls.get(top).removed).oneOf()
    all {
      live.intersect(controls.get(top).removed) != Set(),
      deleted' = deleted.union(Set(i)),
      controls' = controls, nControls' = nControls, revs' = revs, nRevs' = nRevs,
      counted' = counted, honest' = honest,
      setAside' = setAside.union(nowSetAside),
      prevHeads' = heads,
      lastAction' = "drop",
      lastActor' = "",
    }
  }

  action step = {
    nondet d = DEVICES.oneOf()
    any { change(d), write(d), compact(d), drop }
  }

  // ----------------------------------------------------------- properties

  // Every head that counts was written by a device the policy let write it
  // under the Control it names: a viewer's signature adds nothing.
  val wroteWithRight: bool = heads.forall(h => controls.get(revs.get(h).control).writers.contains(revs.get(h).author))

  // A revision published after a Control took its author's right to write
  // (a write that landed after the admin looked) never counts, whatever
  // Control it names, whatever compaction records list it.
  val lateWriteSetAside: bool = live.forall(i => {
    val r = revs.get(i)
    CIDS.exists(j => r.control < j and j < r.at and not(controls.get(j).writers.contains(r.author) and controls.get(j).members.contains(r.author)))
      implies not(trusted(i, top))
  })

  // A revision that stopped counting never counts again, even when its
  // author may write again: devices that dropped it agree with those that
  // never saw it, and no compaction record brings it back.
  val noResurrection: bool = setAside.forall(i => not(trusted(i, top)))

  // A Control change drops nothing that counted when it was made, as long
  // as it and every change since listed its takeovers honestly: every head
  // that counted then is, or is below, a head that counts now. (A device
  // allowed to take a right away may always leave the head out.)
  val countedSurvives: bool = CIDS.forall(j =>
    (1 <= j and j <= top and CIDS.forall(k => (j <= k and k <= top) implies honest.get(k))) implies
      counted.get(j).forall(r => heads.exists(h => revs.get(h).anc.contains(r))))

  val takeoverSafety: bool = and { wroteWithRight, lateWriteSetAside, noResurrection, countedSurvives }
}
