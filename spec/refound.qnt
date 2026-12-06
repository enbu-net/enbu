// -*- mode: Bluespec; -*-
//
// Founding a workspace again (app/refound*.go, app/write_successor.go): an
// admin names a successor in the old Control DAG, carries the content there,
// and every device follows, while writes race it. A state machine for
// bounded model checking with Apalache.
//
// Modelled:
//   - The old workspace's Control heads, each naming no successor, the
//     successor still pending (Successor.Pending), or carried. Another admin
//     may publish a change on any earlier Control, which forks the DAG
//     (LoadControl accepts a child of any Control); an admin's next
//     operation joins the heads, keeping the furthest naming
//     (namedSuccessor: a carried naming sorts before the same one pending).
//   - The founder: names the successor pending, carries the old content in
//     rounds until a round reads what the one before it read
//     (carryWhileFounding, sameCarry), names it carried, and carries once
//     more what changed since its last read (completeFounding,
//     moveToSuccessor's bases). It may stop at any point and finish later
//     (finishFounding); a founding that never converges stays pending.
//   - Writes by any device, in the steps app/write.go takes: open a session
//     (refuseWhileFounding; a device whose head names the carried successor
//     follows first), check the Control just before publishing
//     (controlUnchanged), publish, check again after publishing; a change
//     found then makes it start over (controlMoved): in the successor when
//     the carried naming moved this device there (moveWrite, carriedIn), and
//     refused while it is still pending. Only a write that returns is
//     acknowledged.
//   - Following (followSuccessor, moveToSuccessor): a device copies the old
//     content only into a successor that holds nothing of it yet.
//
// Content is the set of writes it holds: merges and carries are unions, so
// the model asks only whether a write arrives, not which value wins (the
// simulation, test/simulation, checks that).
//
// Left out: two admins founding at once (a documented limit), signatures,
// keys and access (control.qnt, keys.qnt, takeover.qnt), Control changes
// carried over (wsp.CarryChanges) and join requests.
module refound {
  // ---------------------------------------------------------------- types

  type Dev = str

  // What a Control head of the old workspace names.
  pure val NONE: int = 0
  pure val PENDING: int = 1
  pure val CARRIED: int = 2

  pure val PREV: int = 0
  pure val SUCC: int = 1

  // ------------------------------------------------------------ constants

  // f founds the workspace again; a is another admin; m a member.
  pure val DEVICES: Set[Dev] = Set("f", "a", "m")
  pure val ADMINS: Set[Dev] = Set("f", "a")
  pure val WRITERS: Set[Dev] = Set("a", "m")

  pure val MAX_WRITES: int = 2
  pure val MAX_ROUNDS: int = 3
  // How often another admin may fork the old DAG.
  pure val MAX_FORKS: int = 1

  // ---------------------------------------------------------------- state

  // The namings of the old Control heads: one, or two while forked.
  var heads: List[int]
  // The namings of every Control so far: another admin may fork from any.
  var history: Set[int]
  var forks: int
  // What each workspace holds.
  var content: int -> Set[int]
  // Where each device works (its pinned genesis and enbu.toml).
  var home: Dev -> int

  // The founder: "idle", "carrying" (named pending), "read" (a round read
  // carry), "named" (named carried), "final" (read what to carry last),
  // "done".
  var fphase: str
  var round: int
  var carry: Set[int]
  var lastRead: Set[int]
  var hasLast: bool

  // Each device's write: "idle", "open" (session opened where it works),
  // "checked" (controlUnchanged passed), "published", or "move" (starting
  // over in the successor). wid is the write, ws where it publishes.
  var wphase: Dev -> str
  var wid: Dev -> int
  var ws: Dev -> int
  var nextWrite: int
  // Ghost: the writes that returned success.
  var acked: Set[int]
  // Writes that published and then failed with storage_moved: the caller
  // was told the change did not happen (movedInFork).
  var refused: Set[int]
  // Ghost: the writes published in the old workspace once the founder had
  // read it for the last time (completeFounding): nothing carries them.
  var late: Set[int]
  var lastAction: str

  // ------------------------------------------------------------ helpers

  pure def furthest(hs: List[int]): int = hs.foldl(NONE, (m, h) => if (h > m) h else m)
  val named: int = furthest(heads)
  val forked: bool = heads.length() > 1
  // Any head names a successor (unfollowedSuccessor, namesSuccessor).
  val anyNamed: bool = named != NONE

  // ---------------------------------------------------------------- init

  action init = all {
    heads' = [NONE],
    history' = Set(NONE),
    forks' = 0,
    content' = Map(PREV -> Set(), SUCC -> Set()),
    home' = DEVICES.mapBy(_ => PREV),
    fphase' = "idle",
    round' = 0,
    carry' = Set(),
    lastRead' = Set(),
    hasLast' = false,
    wphase' = DEVICES.mapBy(_ => "idle"),
    wid' = DEVICES.mapBy(_ => 0),
    ws' = DEVICES.mapBy(_ => PREV),
    nextWrite' = 1,
    acked' = Set(), refused' = Set(), late' = Set(),
    lastAction' = "init",
  }

  // ----------------------------------------------------- the old Control

  // Publishes a Control naming n on the joined head.
  action nameOld(n: int): bool = all {
    heads' = [n],
    history' = history.union(Set(n)),
  }

  // Another admin's change on any earlier Control forks the DAG.
  action fork = all {
    forks < MAX_FORKS,
    nondet n = history.oneOf()
    all {
      heads' = heads.append(n),
      history' = history,
      forks' = forks + 1,
    },
  }

  // An admin's next operation joins the heads.
  action join = all {
    forked,
    heads' = [named],
    history' = history.union(Set(named)),
    forks' = forks,
  }

  // ------------------------------------------------------- the founder

  action founderUnchanged = all {
    fphase' = fphase, round' = round, carry' = carry, lastRead' = lastRead, hasLast' = hasLast,
  }

  action writesUnchanged = all {
    wphase' = wphase, wid' = wid, ws' = ws, nextWrite' = nextWrite, acked' = acked, refused' = refused, late' = late,
  }

  // The founder opens the old workspace: as an admin, it joins a fork first.
  action founderJoins = if (forked) nameOld(named) else all { heads' = heads, history' = history }

  action namePending = all {
    fphase == "idle",
    not(forked),
    named == NONE,
    nameOld(PENDING),
    forks' = forks,
    fphase' = "carrying", round' = 0, carry' = Set(), lastRead' = Set(), hasLast' = false,
    content' = content, home' = home, writesUnchanged,
    lastAction' = "namePending",
  }

  // A round reads what to carry; the founding stops when the head no
  // longer names the same pending successor.
  action carryRead = all {
    fphase == "carrying",
    named == PENDING,
    round < MAX_ROUNDS,
    founderJoins,
    forks' = forks,
    if (hasLast and content.get(PREV) == lastRead)
      all { fphase' = "converged", carry' = carry, round' = round, lastRead' = lastRead, hasLast' = hasLast }
    else
      all { fphase' = "read", carry' = content.get(PREV), round' = round, lastRead' = lastRead, hasLast' = hasLast },
    content' = content, home' = home, writesUnchanged,
    lastAction' = "carryRead",
  }

  action carryWrite = all {
    fphase == "read",
    content' = content.set(SUCC, content.get(SUCC).union(carry)),
    fphase' = "carrying", round' = round + 1, lastRead' = carry, hasLast' = true, carry' = carry,
    heads' = heads, history' = history, forks' = forks, home' = home, writesUnchanged,
    lastAction' = "carryWrite",
  }

  action nameCarried = all {
    fphase == "converged",
    named == PENDING,
    nameOld(CARRIED),
    forks' = forks,
    fphase' = "named", round' = round, carry' = carry, lastRead' = lastRead, hasLast' = hasLast,
    content' = content, home' = home, writesUnchanged,
    lastAction' = "nameCarried",
  }

  // completeFounding: the head must name the carried successor; then
  // moveToSuccessor reads the old content and carries what changed.
  action finalRead = all {
    fphase == "named",
    named == CARRIED,
    founderJoins,
    forks' = forks,
    fphase' = "final", carry' = content.get(PREV), round' = round, lastRead' = lastRead, hasLast' = hasLast,
    content' = content, home' = home, writesUnchanged,
    lastAction' = "finalRead",
  }

  action finalWrite = all {
    fphase == "final",
    content' = content.set(SUCC, content.get(SUCC).union(carry)),
    home' = home.set("f", SUCC),
    fphase' = "done", round' = round, carry' = carry, lastRead' = lastRead, hasLast' = hasLast,
    heads' = heads, history' = history, forks' = forks, writesUnchanged,
    lastAction' = "finalWrite",
  }

  // The founder stops (a lost connection, a round limit) and finishes on
  // its next operation, carrying again from what the successor holds.
  action founderStops = all {
    Set("carrying", "read", "converged").contains(fphase),
    fphase' = "carrying", round' = 0, carry' = Set(), lastRead' = Set(), hasLast' = false,
    heads' = heads, history' = history, forks' = forks, content' = content, home' = home, writesUnchanged,
    lastAction' = "founderStops",
  }

  // -------------------------------------------------------- following

  // followSuccessor: copies the old content only into a successor that
  // holds none of it yet.
  pure def followed(c: int -> Set[int]): int -> Set[int] =
    if (c.get(SUCC) == Set()) c.set(SUCC, c.get(PREV)) else c

  action follow(d: Dev): bool = all {
    d != "f",
    home.get(d) == PREV,
    wphase.get(d) == "idle",
    named == CARRIED,
    // A member stops on a fork until an admin joins it.
    not(forked) or ADMINS.contains(d),
    if (forked) join else all { heads' = heads, history' = history, forks' = forks },
    content' = followed(content),
    home' = home.set(d, SUCC),
    founderUnchanged, writesUnchanged,
    lastAction' = "follow",
  }

  // ----------------------------------------------------------- writes

  action wset(d: Dev, phase: str, w: int, where: int): bool = all {
    wphase' = wphase.set(d, phase),
    wid' = wid.set(d, w),
    ws' = ws.set(d, where),
  }

  // Opening a session where d works. In the old workspace: an admin joins
  // a fork, a member stops on one; a pending naming refuses the write
  // (refuseWhileFounding); a carried one makes d follow first (follow).
  action writeOpen(d: Dev): bool = all {
    WRITERS.contains(d),
    wphase.get(d) == "idle",
    nextWrite <= MAX_WRITES,
    if (home.get(d) == PREV)
      all {
        not(forked) or ADMINS.contains(d),
        named == NONE,
        if (forked) join else all { heads' = heads, history' = history, forks' = forks },
      }
    else all { heads' = heads, history' = history, forks' = forks },
    wset(d, "open", nextWrite, home.get(d)),
    nextWrite' = nextWrite + 1,
    acked' = acked, refused' = refused, late' = late,
    content' = content, home' = home, founderUnchanged,
    lastAction' = "writeOpen",
  }

  // controlUnchanged before publishing: a successor named since makes the
  // write start over without publishing (moveWrite with no revision).
  action writeCheck(d: Dev): bool = all {
    wphase.get(d) == "open",
    if (ws.get(d) == PREV and anyNamed)
      wset(d, "retry", wid.get(d), ws.get(d))
    else
      wset(d, "checked", wid.get(d), ws.get(d)),
    nextWrite' = nextWrite, acked' = acked, refused' = refused, late' = late,
    heads' = heads, history' = history, forks' = forks, content' = content, home' = home, founderUnchanged,
    lastAction' = "writeCheck",
  }

  action writePublish(d: Dev): bool = all {
    wphase.get(d) == "checked",
    content' = content.set(ws.get(d), content.get(ws.get(d)).union(Set(wid.get(d)))),
    wset(d, "published", wid.get(d), ws.get(d)),
    nextWrite' = nextWrite, acked' = acked, refused' = refused,
    late' = if (ws.get(d) == PREV and Set("final", "done").contains(fphase)) late.union(Set(wid.get(d))) else late,
    heads' = heads, history' = history, forks' = forks, home' = home, founderUnchanged,
    lastAction' = "writePublish",
  }

  // controlUnchanged after publishing, and the reopen (controlMoved): an
  // admin joins a fork. A carried naming moves d there (the reopen follows)
  // and the write starts over there; a pending one refuses it, and so does
  // any naming on a fork a member cannot join (foundingInFork): its revision
  // stays in the old workspace, where the founder's next read finds it.
  action writeConfirm(d: Dev): bool = all {
    wphase.get(d) == "published",
    if (ws.get(d) == SUCC or not(anyNamed))
      all {
        wset(d, "idle", 0, home.get(d)),
        acked' = acked.union(Set(wid.get(d))), refused' = refused, late' = late,
        content' = content, home' = home,
        heads' = heads, history' = history, forks' = forks,
      }
    else if (named == CARRIED and (not(forked) or ADMINS.contains(d)))
      all {
        wset(d, "move", wid.get(d), SUCC),
        acked' = acked, refused' = refused, late' = late,
        content' = followed(content), home' = home.set(d, SUCC),
        if (forked) join else all { heads' = heads, history' = history, forks' = forks },
      }
    else
      all {
        wset(d, "idle", 0, home.get(d)),
        acked' = acked, refused' = refused.union(Set(wid.get(d))), late' = late,
        content' = content, home' = home,
        if (forked and ADMINS.contains(d)) join else all { heads' = heads, history' = history, forks' = forks },
      },
    nextWrite' = nextWrite,
    founderUnchanged,
    lastAction' = "writeConfirm",
  }

  // Starting over: in the successor the write returns once its change is
  // there (carriedIn), else publishes it again; in the old workspace it
  // opens a session again, which a pending naming refuses.
  action writeAgain(d: Dev): bool = all {
    Set("move", "retry").contains(wphase.get(d)),
    if (wphase.get(d) == "move")
      all {
        content' = content.set(SUCC, content.get(SUCC).union(Set(wid.get(d)))),
        home' = home,
        wset(d, "idle", 0, SUCC),
        acked' = acked.union(Set(wid.get(d))), refused' = refused, late' = late,
        heads' = heads, history' = history, forks' = forks,
      }
    else if (home.get(d) == PREV and named == CARRIED and (not(forked) or ADMINS.contains(d)))
      // The reopen follows the carried naming (followSuccessor) and the
      // write starts over in the successor.
      all {
        content' = followed(content),
        home' = home.set(d, SUCC),
        wset(d, "open", wid.get(d), SUCC),
        acked' = acked, refused' = refused, late' = late,
        if (forked) join else all { heads' = heads, history' = history, forks' = forks },
      }
    else if (home.get(d) == PREV and named != NONE)
      // A pending naming refuses it (refuseWhileFounding), and so does a
      // fork a member cannot join.
      all {
        content' = content, home' = home,
        wset(d, "idle", 0, home.get(d)),
        acked' = acked, refused' = refused, late' = late,
        heads' = heads, history' = history, forks' = forks,
      }
    else
      all {
        content' = content, home' = home,
        wset(d, "open", wid.get(d), home.get(d)),
        acked' = acked, refused' = refused, late' = late,
        heads' = heads, history' = history, forks' = forks,
      },
    nextWrite' = nextWrite, founderUnchanged,
    lastAction' = "writeAgain",
  }

  // --------------------------------------------------------------- step

  action step = any {
    all { fork, content' = content, home' = home, founderUnchanged, writesUnchanged, lastAction' = "fork" },
    namePending,
    carryRead,
    carryWrite,
    nameCarried,
    finalRead,
    finalWrite,
    founderStops,
    nondet d = DEVICES.oneOf()
    any {
      follow(d),
      writeOpen(d),
      writeCheck(d),
      writePublish(d),
      writeConfirm(d),
      writeAgain(d),
    },
  }

  // ------------------------------------------------------- properties

  // Nothing is in the successor that was not written in the old workspace
  // before the carried naming: nobody works there earlier.
  val nothingEarly: bool = named != CARRIED implies content.get(SUCC).subseteq(content.get(PREV))

  // A device that works in the successor finds every acknowledged write.
  val followersSeeAcked: bool = DEVICES.forall(d => home.get(d) == SUCC implies acked.subseteq(content.get(SUCC)))

  // Once the founding is done, every acknowledged write is there.
  val noLostWrite: bool = fphase == "done" implies acked.subseteq(content.get(SUCC))

  // Once the founding is done and no write is under way, nothing written
  // in the old workspace stayed behind, not even a write that was refused
  // after it published (devices that have not followed yet may have read
  // it), unless it landed after the founder's last read: such a write
  // returns only once it wrote again in the successor (moveWrite), and no
  // device reads the old workspace once the fork it met is joined.
  val nothingLeft: bool =
    (fphase == "done" and DEVICES.forall(d => wphase.get(d) == "idle")) implies content.get(PREV).subseteq(content.get(SUCC).union(late))

  val safety: bool = nothingEarly and followersSeeAcked and noLostWrite and nothingLeft

  // Witnesses that the bounded runs reach the interesting states.
  val wDone: bool = fphase != "done"
  val wMoved: bool = not(WRITERS.exists(d => wphase.get(d) == "move"))
  val wAckedDone: bool = not(fphase == "done" and acked.size() == 2)
  val wForkNamed: bool = not(forked and anyNamed)
}
