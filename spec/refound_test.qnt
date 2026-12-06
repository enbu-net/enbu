// -*- mode: Bluespec; -*-
//
// Examples of refound.qnt: concrete histories whose outcome is known, so a
// later edit of the model that drops a rule shows here even when the random
// runs miss the interleaving.
module refound_test {
  import refound.* from "./refound"

  // Another admin's change, made on Control n before it saw the newer ones.
  action forkAt(n: int): bool = all {
    heads' = heads.append(n), history' = history, forks' = forks + 1,
    content' = content, home' = home, founderUnchanged, writesUnchanged, lastAction' = "fork",
  }

  // The whole founding with nothing to carry.
  action found = namePending.then(carryRead).then(carryWrite).then(carryRead)
    .then(nameCarried).then(finalRead).then(finalWrite)

  // A write acknowledged before the founding is carried, and a member that
  // follows afterwards finds it.
  run ackedBeforeIsCarriedTest =
    init
      .then(writeOpen("m")).then(writeCheck("m")).then(writePublish("m")).then(writeConfirm("m"))
      .then(found)
      .then(follow("a"))
      .expect(all { acked == Set(1), content.get(SUCC) == Set(1), home.get("a") == SUCC, safety })

  // While the successor is pending, a write in the old workspace is
  // refused before it opens (refuseWhileFounding).
  run pendingRefusesWritesTest =
    init
      .then(namePending)
      .then(writeOpen("m").fail())

  // A write that passed its check before the pending naming and published
  // after the founder's carry rounds converged is refused, yet the founder's
  // final read carries its revision (completeFounding), so devices that
  // read the old workspace meanwhile find it in the successor too.
  run refusedWhilePendingIsCarriedTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(namePending).then(carryRead).then(carryWrite).then(carryRead)
      .then(writePublish("m")).then(writeConfirm("m"))
      .expect(all { refused == Set(1), acked == Set() })
      .then(nameCarried).then(finalRead).then(finalWrite)
      .expect(all { content.get(SUCC) == Set(1), safety })

  // A write whose check before publishing finds the carried naming follows
  // it and starts over in the successor.
  run retryFollowsCarriedTest =
    init
      .then(writeOpen("m"))
      .then(found)
      .then(writeCheck("m"))
      .expect(wphase.get("m") == "retry")
      .then(writeAgain("m"))
      .expect(all { home.get("m") == SUCC, ws.get("m") == SUCC, wphase.get("m") == "open" })
      .then(writeCheck("m")).then(writePublish("m")).then(writeConfirm("m"))
      .expect(all { acked == Set(1), content.get(SUCC) == Set(1), safety })

  // The same check under a pending naming refuses the write.
  run retryRefusedWhilePendingTest =
    init
      .then(writeOpen("m"))
      .then(namePending)
      .then(writeCheck("m")).then(writeAgain("m"))
      .expect(all { wphase.get("m") == "idle", acked == Set(), home.get("m") == PREV })

  // A write that passed its check before the pending naming and published
  // after the carried one moves to the successor and is written again
  // there (controlMoved, moveWrite).
  run lateWriteMovesTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(found)
      .then(writePublish("m")).then(writeConfirm("m"))
      .expect(wphase.get("m") == "move")
      .then(writeAgain("m"))
      .expect(all { acked == Set(1), Set(1).subseteq(content.get(SUCC)), home.get("m") == SUCC, safety })

  // The same write, when a stale admin change forks the old Control first:
  // a member cannot join the fork, so it is told storage_moved
  // (foundingInFork) and its revision stays in the old workspace only. The
  // successor never holds it; nobody reads the old workspace once an admin
  // joins the fork, but a read whose session opened before the founding
  // may have seen it (README.md, Limits).
  run refusedWriteStaysBehindTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(found)
      .then(writePublish("m")).then(forkAt(PENDING)).then(writeConfirm("m"))
      .expect(all {
        refused == Set(1), acked == Set(),
        content.get(PREV) == Set(1), content.get(SUCC) == Set(),
        safety,
      })

  // An admin writing joins that fork, follows and writes again there.
  run adminJoinsAndMovesTest =
    init
      .then(writeOpen("a")).then(writeCheck("a"))
      .then(found)
      .then(writePublish("a")).then(forkAt(PENDING)).then(writeConfirm("a"))
      .expect(all { wphase.get("a") == "move", not(forked) })
      .then(writeAgain("a"))
      .expect(all { acked == Set(1), content.get(SUCC) == Set(1), safety })
}
