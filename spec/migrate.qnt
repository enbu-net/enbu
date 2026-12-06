// -*- mode: Bluespec; -*-
//
// Moving a workspace to other storage (ChangeStorage, app/storage_migration*.go,
// followStorage): an admin copies the content to the new storage, records the
// move in the signed Control (Control.Storage), and copies once more what
// landed since; every device follows, while writes race it. A state machine
// for bounded model checking with Apalache, beside refound.qnt.
//
// Modelled:
//   - The Control heads in the old storage, each naming the move or not.
//     Another admin may publish a change on any earlier Control, which forks
//     the DAG; an admin's next operation joins the heads and keeps the move
//     (Merge keeps an addition). The fork lives in the storage its author
//     works in: the old one.
//   - The mover: copies the old content (copyRefs), looks again and gives up
//     when the source changed meanwhile (errSourceChanged), records the move
//     on the head it looked at, and copies whatever landed since
//     (recordMove).
//   - Writes, in the steps app/write.go takes: open a session (a device whose
//     head names the move follows first), check the Control just before
//     publishing (controlUnchanged), publish, check again after publishing; a
//     move found then makes the write reopen, which follows (movesStorage).
//     A fork found then, which only an admin joins, returns what the write
//     published (controlMoved: CodeControlForked with a kept revision),
//     unless a head of the fork records the move: then the write fails with
//     storage_moved (movedInFork), although its revision stays in the old
//     storage and a later copy may carry it, so the failure does not mean
//     it had no effect.
//   - Following (moveTo): a device copies whatever the new storage lacks.
//
// Content is the set of writes it holds, as in refound.qnt. Left out: two
// moves at once (merged to the smallest URL; carryResolution), compactions
// (compactedIn), signatures, keys and access.
module migrate {
  type Dev = str

  pure val PREV: int = 0
  pure val SUCC: int = 1

  pure val DEVICES: Set[Dev] = Set("f", "a", "m")
  pure val ADMINS: Set[Dev] = Set("f", "a")
  pure val WRITERS: Set[Dev] = Set("a", "m")
  pure val MAX_WRITES: int = 2
  pure val MAX_FORKS: int = 1

  // Each Control head: whether it records the move.
  var heads: List[bool]
  var forks: int
  // What each storage holds.
  var content: int -> Set[int]
  // The storage each device's enbu.toml names.
  var home: Dev -> int
  // The mover: "idle", "copied", "checked", "recorded", "done", "gave up".
  var mphase: str
  var copied: Set[int]
  var wphase: Dev -> str
  var wid: Dev -> int
  var ws: Dev -> int
  var nextWrite: int
  // Ghost: the writes that returned success.
  var acked: Set[int]
  var lastAction: str

  val moved: bool = heads.foldl(false, (m, h) => m or h)
  val forked: bool = heads.length() > 1

  action init = all {
    heads' = [false],
    forks' = 0,
    content' = Map(PREV -> Set(), SUCC -> Set()),
    home' = DEVICES.mapBy(_ => PREV),
    mphase' = "idle",
    copied' = Set(),
    wphase' = DEVICES.mapBy(_ => "idle"),
    wid' = DEVICES.mapBy(_ => 0),
    ws' = DEVICES.mapBy(_ => PREV),
    nextWrite' = 1,
    acked' = Set(),
    lastAction' = "init",
  }

  action controlUnchanged = all { heads' = heads, forks' = forks }
  action moverUnchanged = all { mphase' = mphase, copied' = copied }
  action writesUnchanged = all {
    wphase' = wphase, wid' = wid, ws' = ws, nextWrite' = nextWrite, acked' = acked,
  }

  // Another admin's change on the genesis, before it saw the move: an admin
  // that still works in the old storage, which joins the fork when it
  // follows.
  action fork = all {
    forks < MAX_FORKS,
    ADMINS.exists(a => home.get(a) == PREV and a != "f"),
    heads' = heads.append(false),
    forks' = forks + 1,
    content' = content, home' = home, moverUnchanged, writesUnchanged,
    lastAction' = "fork",
  }

  // An admin's next operation joins the heads; the move stays.
  action join = all { forked, heads' = [moved], forks' = forks }

  // moveTo: copy whatever the new storage lacks.
  pure def followed(c: int -> Set[int]): int -> Set[int] =
    c.set(SUCC, c.get(SUCC).union(c.get(PREV)))

  // ----------------------------------------------------------- the mover

  action copyAll = all {
    mphase == "idle",
    not(moved),
    not(forked),
    content' = content.set(SUCC, content.get(SUCC).union(content.get(PREV))),
    copied' = content.get(PREV),
    mphase' = "copied",
    controlUnchanged, home' = home, writesUnchanged,
    lastAction' = "copyAll",
  }

  // The fresh look: the source unchanged, then the move is recorded.
  // The fresh look (migrateStorage reopens the source; as an admin the
  // mover joins a fork): the source unchanged since the copy, or the mover
  // gives up (errSourceChanged).
  action recheck = all {
    mphase == "copied",
    if (forked) join else controlUnchanged,
    if (content.get(PREV) == copied and not(moved))
      mphase' = "checked"
    else
      mphase' = "gave up",
    copied' = copied, content' = content, home' = home, writesUnchanged,
    lastAction' = "recheck",
  }

  // recordMove publishes the move on the head the fresh look joined; a
  // change another admin published since stays beside it, a fork. A write
  // may land between the fresh look and the record: copyLate carries it.
  action record = all {
    mphase == "checked",
    heads' = heads.replaceAt(0, true),
    forks' = forks,
    mphase' = "recorded", copied' = copied, content' = content, home' = home, writesUnchanged,
    lastAction' = "record",
  }

  // recordMove's late copy; then the mover saves the new URL.
  action copyLate = all {
    mphase == "recorded",
    content' = followed(content),
    home' = home.set("f", SUCC),
    mphase' = "done", copied' = copied,
    controlUnchanged, writesUnchanged,
    lastAction' = "copyLate",
  }

  // ------------------------------------------------------- following

  action follow(d: Dev): bool = all {
    home.get(d) == PREV,
    wphase.get(d) == "idle",
    moved,
    not(forked) or ADMINS.contains(d),
    if (forked) join else controlUnchanged,
    content' = followed(content),
    home' = home.set(d, SUCC),
    moverUnchanged, writesUnchanged,
    lastAction' = "follow",
  }

  // ---------------------------------------------------------- writes

  action wset(d: Dev, phase: str, w: int, where: int): bool = all {
    wphase' = wphase.set(d, phase),
    wid' = wid.set(d, w),
    ws' = ws.set(d, where),
  }

  // A write in the old storage opens only while the head names no move
  // (a device that finds one follows first) and, for a member, no fork.
  action writeOpen(d: Dev): bool = all {
    WRITERS.contains(d),
    wphase.get(d) == "idle",
    nextWrite <= MAX_WRITES,
    if (home.get(d) == PREV)
      all {
        not(moved),
        not(forked) or ADMINS.contains(d),
        if (forked) join else controlUnchanged,
      }
    else controlUnchanged,
    wset(d, "open", nextWrite, home.get(d)),
    nextWrite' = nextWrite + 1,
    acked' = acked,
    content' = content, home' = home, moverUnchanged,
    lastAction' = "writeOpen",
  }

  // controlUnchanged before publishing: a Control change makes the write
  // start over without publishing.
  action writeCheck(d: Dev): bool = all {
    wphase.get(d) == "open",
    if (ws.get(d) == PREV and (moved or forked))
      wset(d, "idle", 0, ws.get(d))
    else
      wset(d, "checked", wid.get(d), ws.get(d)),
    nextWrite' = nextWrite, acked' = acked,
    controlUnchanged, content' = content, home' = home, moverUnchanged,
    lastAction' = "writeCheck",
  }

  action writePublish(d: Dev): bool = all {
    wphase.get(d) == "checked",
    content' = content.set(ws.get(d), content.get(ws.get(d)).union(Set(wid.get(d)))),
    wset(d, "published", wid.get(d), ws.get(d)),
    nextWrite' = nextWrite, acked' = acked,
    controlUnchanged, home' = home, moverUnchanged,
    lastAction' = "writePublish",
  }

  // controlUnchanged after publishing. A move found then makes the write
  // reopen, which follows and so copies the revision. A fork only an admin
  // joins: a member's reopen stops with control_forked, and controlMoved
  // returns what it published, which readers in the old storage merge,
  // unless a head of the fork moved the workspace (movedInFork): devices
  // there do not see the revision until an admin joins the fork and
  // follows, so the write fails with storage_moved.
  pure def follows(d: Dev, w: int, m: bool, f: bool): bool = w == PREV and m and (not(f) or ADMINS.contains(d))

  action writeConfirm(d: Dev): bool = all {
    wphase.get(d) == "published",
    val goes = follows(d, ws.get(d), moved, forked)
    val refused = ws.get(d) == PREV and moved and not(goes)
    all {
      wset(d, "idle", 0, if (goes) SUCC else home.get(d)),
      acked' = if (refused) acked else acked.union(Set(wid.get(d))),
      if (goes)
        all {
          content' = followed(content),
          home' = home.set(d, SUCC),
          if (forked) join else controlUnchanged,
        }
      else
        all { content' = content, home' = home, controlUnchanged },
    },
    nextWrite' = nextWrite, moverUnchanged,
    lastAction' = "writeConfirm",
  }

  action step = any {
    fork,
    copyAll,
    recheck,
    record,
    copyLate,
    nondet d = DEVICES.oneOf()
    any { follow(d), writeOpen(d), writeCheck(d), writePublish(d), writeConfirm(d) },
  }

  // ------------------------------------------------------- properties

  // Nothing is in the new storage that was not written in the old one
  // before the move: nobody works there earlier.
  val nothingEarly: bool = not(moved) implies content.get(SUCC).subseteq(content.get(PREV))

  // A device that works in the new storage finds every acknowledged write.
  val followersSeeAcked: bool =
    DEVICES.forall(d => home.get(d) == SUCC implies acked.subseteq(content.get(SUCC)))

  // Once every device has followed, nothing stayed behind.
  val nothingLeft: bool =
    DEVICES.forall(d => home.get(d) == SUCC) implies content.get(PREV).subseteq(content.get(SUCC))

  // Once the mover is done, every write that returned is in the new
  // storage.
  val noLostWrite: bool = mphase == "done" implies acked.subseteq(content.get(SUCC))

  val safety: bool = nothingEarly and followersSeeAcked and noLostWrite and nothingLeft

  // Witnesses that the bounded runs reach the interesting states.
  val wDone: bool = mphase != "done"
  val wAllMoved: bool = not(DEVICES.forall(d => home.get(d) == SUCC) and acked.size() == 2)
  val wForkMoved: bool = not(forked and moved)
}
