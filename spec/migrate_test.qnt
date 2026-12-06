// -*- mode: Bluespec; -*-
//
// Examples of migrate.qnt: concrete histories whose outcome is known.
module migrate_test {
  import migrate.* from "./migrate"

  action move = copyAll.then(recheck).then(record).then(copyLate)

  // A write acknowledged before the move is copied with it.
  run ackedBeforeIsCopiedTest =
    init
      .then(writeOpen("m")).then(writeCheck("m")).then(writePublish("m")).then(writeConfirm("m"))
      .then(move)
      .expect(all { acked == Set(1), content.get(SUCC) == Set(1), safety })

  // A write that lands while the mover copies changes the source, so the
  // mover gives up instead of recording a move without it
  // (errSourceChanged).
  run sourceChangedGivesUpTest =
    init
      .then(copyAll)
      .then(writeOpen("m")).then(writeCheck("m")).then(writePublish("m")).then(writeConfirm("m"))
      .then(recheck)
      .expect(all { mphase == "gave up", not(moved) })

  // A write that lands after the mover's fresh look and before the move is
  // recorded finds no move when it checks, and returns; recordMove's late
  // copy carries it.
  run lateCopyCarriesTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(copyAll).then(recheck)
      .then(writePublish("m")).then(writeConfirm("m"))
      .expect(all { acked == Set(1), not(Set(1).subseteq(content.get(SUCC))) })
      .then(record).then(copyLate)
      .expect(all { content.get(SUCC) == Set(1), home.get("m") == PREV, safety })

  // A write that checked before the move was recorded and lands just after
  // it: recordMove's late copy carries it before the writer follows.
  run recordedThenLandsTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(copyAll).then(recheck).then(record)
      .then(writePublish("m")).then(copyLate)
      .expect(Set(1).subseteq(content.get(SUCC)))
      .then(writeConfirm("m"))
      .expect(all { acked == Set(1), home.get("m") == SUCC, safety })

  // A stale admin change and the move race: the mover records the move
  // beside it, a fork that the stale admin joins when it follows.
  run recordForksTest =
    init
      .then(copyAll).then(recheck).then(fork).then(record).then(copyLate)
      .expect(all { forked, moved, safety })
      .then(follow("a"))
      .expect(all { not(forked), home.get("a") == SUCC, safety })

  // A write that publishes after the move was recorded and copied finds the
  // move after publishing and follows, carrying itself.
  run writerCarriesItselfTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(move)
      .then(writePublish("m"))
      .expect(not(Set(1).subseteq(content.get(SUCC))))
      .then(writeConfirm("m"))
      .expect(all { acked == Set(1), content.get(SUCC) == Set(1), safety })

  // The same write when a stale admin change forks the old Control first: a
  // member cannot join the fork and follow, so the write fails with
  // storage_moved (movedInFork) instead of returning a revision the devices
  // in the new storage do not see; an admin that joins the fork and follows
  // brings it along.
  run staleForkRefusesTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(move)
      .then(writePublish("m")).then(fork).then(writeConfirm("m"))
      .expect(all { acked == Set(), content.get(SUCC) == Set(), safety })
      .then(follow("a"))
      .expect(all { not(forked), content.get(SUCC) == Set(1), safety })
}
