// -*- mode: Bluespec; -*-
//
// Examples of migrate.qnt: concrete histories whose outcome is known.
module migrate_test {
  import migrate.* from "./migrate"

  action move = copyAll.then(record).then(copyLate)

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
      .then(record)
      .expect(mphase == "gave up")

  // A write that checked before the move was recorded and lands just after
  // it: recordMove's late copy carries it, and the write follows.
  run lateCopyCarriesTest =
    init
      .then(writeOpen("m")).then(writeCheck("m"))
      .then(copyAll).then(record)
      .then(writePublish("m")).then(copyLate)
      .then(writeConfirm("m"))
      .expect(all { acked == Set(1), home.get("m") == SUCC, Set(1).subseteq(content.get(SUCC)), safety })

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
