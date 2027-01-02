// Prefix acknowledgement is durable. Remote PUT and its local receipt
// are distinct actions. The last piece may exist after a lost response.
// Verified plaintext is published to its final path only at the very end.
//
// The source file, the audience and the destination are state of their own.
// What was sent and to whom is recorded, not whether a guard held.
//
// MUTANT selects a broken variant that `safety` must catch:
//   1 a resumed upload does not compare its source with the acknowledged part
//   2 a retry is sent whatever the audience is by then
//   3 the final name replaces a file which appeared there meanwhile
module transfer_core {
  const MUTANT: int

  type State = {
    ack: int, remote: int, cancelled: bool, due: int, source: int, audience: int,
    sent: bool, paused: bool, retry: bool, temp: int, clean: bool, complete: bool,
    // Source contents behind the stored parts, the audience which got them,
    // and who owns the destination name: nobody 0, another program 1, us 2.
    used: Set[int], sentTo: int, destination: int, foreign: bool
  }
  var s: State
  pure val parts = 3
  action init = s' = {
    ack: 0, remote: 0, cancelled: false, due: 0, source: 0, audience: 0,
    sent: false, paused: false, retry: false, temp: 0, clean: true, complete: false,
    used: Set(), sentTo: -1, destination: 0, foreign: false
  }
  val matches = s.source == 0 or MUTANT == 1
  val current = s.audience == 0
  action storePart = all {
    not(s.cancelled), matches, s.ack < parts, current,
    s' = s.with("remote",s.ack + 1).with("used",s.used.union(Set(s.source)))
  }
  action receipt = all {
    not(s.cancelled), matches, s.ack < s.remote, current,
    s' = s.with("ack", s.ack + 1)
  }
  // Final publication and durable queue state. An explicit stop before
  // publication is held across restarts. Network failure alone permits
  // automatic retry. Once accepted, a late stop cannot undo delivery.
  val ready = not(s.cancelled) and current and not(s.sent) and s.ack == parts
  pure def deliver(a: State): State = a.with("sent", true).with("sentTo", a.audience)
  action publish = all {
    ready, not(s.paused), not(s.retry),
    s' = deliver(s)
  }
  action pause = all {
    ready, s' = s.with("paused",true).with("retry",false)
  }
  action transient = all {
    ready, not(s.paused), s' = s.with("retry",true)
  }
  action retrySend = all {
    s.retry, ready or MUTANT == 2,
    s' = deliver(s.with("retry",false))
  }
  action manualSend = all {
    s.paused, ready, s' = deliver(s.with("paused",false))
  }
  // Persist the intent first. Crash between deletion and the local
  // cursor update leaves a conservative high-water mark.
  action cancel = all {
    not(s.sent), not(s.cancelled), not(s.paused), not(s.retry),
    s' = s.with("cancelled",true).with("due",s.ack+1)
  }
  action erase = all {
    s.cancelled, s.due > 0, s.due == s.remote,
    s' = s.with("remote",s.remote-1)
  }
  action advance = all {
    s.cancelled, s.due > s.remote,
    s' = s.with("due",s.due-1)
  }
  action readPart = all {
    s.sent, s.temp < parts, not(s.complete),
    s' = s.with("temp", s.temp + 1)
  }
  action corrupt = all {
    s.sent, not(s.complete), s' = s.with("clean",false)
  }
  action interrupt = all {
    not(s.complete), s' = s.with("clean",true).with("temp",0)
  }
  action link = all {
    s.destination == 0 or MUTANT == 3, s.temp == parts, s.clean, not(s.complete),
    s' = s.with("complete",true).with("destination",2)
  }
  action step = any {
    storePart, receipt, publish, pause, transient, retrySend, manualSend,
    cancel, erase, advance, readPart, corrupt, interrupt, link,
    s' = s.with("source",1 - s.source),
    s' = s.with("audience",1),
    all { s.destination == 0, s' = s.with("destination",1).with("foreign",true) },
    s' = s
  }
  val safety = and {
    if (s.cancelled) s.remote <= s.due and not(s.sent) else s.ack <= s.remote,
    s.remote >= 0, s.remote <= s.ack+1, s.remote <= parts,
    not(s.paused) or (not(s.retry) and not(s.sent) and not(s.cancelled)),
    not(s.retry) or (not(s.sent) and not(s.cancelled)),
    not(s.sent) or s.ack == parts and s.used == Set(0) and s.sentTo == 0,
    not(s.foreign) or s.destination == 1,
    not(s.complete) or (s.clean and s.temp == parts and s.destination == 2 and s.sent)
  }

  // ---- Reachability probes (must be violated) ----
  val noResumedSend = not(s.sent and s.source == 1)
  val noRevokedRetry = not(s.retry and s.audience == 1)
  val noForeignName = not(s.temp == parts and s.foreign)
}

module transfer {
  import transfer_core(MUTANT = 0).*

  run staged = init.then(storePart).then(receipt).then(storePart).then(receipt)
    .then(storePart).then(receipt)
  run stoppedTest = staged.then(pause).then(interrupt).then(retrySend).fail()
  run retryStoppedTest = staged.then(transient).then(pause).then(interrupt)
    .then(manualSend).expect(s.sent and safety)
  run transientTest = staged.then(transient).then(interrupt).then(retrySend)
    .expect(s.sent and safety)
  run acceptedStopTest = staged.then(publish).then(pause).fail()
  run cancelledTest = init.then(storePart).then(receipt).then(storePart)
    .then(cancel).then(erase).then(interrupt).then(advance).then(erase).then(advance)
    .expect(safety and s.remote == 0 and s.due == 0)
  run neverPublishedTest = init.then(cancel).then(storePart).fail()
  run lostAckTest = init.then(storePart).then(interrupt).then(storePart).then(receipt)
    .expect(safety and s.remote == 1 and s.ack == 1)
  run completeTest = init.then(storePart).then(receipt).then(storePart).then(receipt)
    .then(storePart).then(receipt).then(publish).then(readPart).then(readPart).then(readPart)
    .then(link).expect(safety and s.complete)
  run badDigestTest = init.then(storePart).then(receipt).then(storePart).then(receipt)
    .then(storePart).then(receipt).then(publish).then(readPart).then(readPart).then(readPart)
    .then(corrupt).then(link).fail()
  run changedSourceTest = init.then(storePart).then(receipt).then(s' = s.with("source",1))
    .then(storePart).fail()
  run revokedRetryTest = staged.then(transient).then(s' = s.with("audience",1)).then(retrySend).fail()
}
module transfer_anySource { import transfer_core(MUTANT = 1).* }
module transfer_anyAudience { import transfer_core(MUTANT = 2).* }
module transfer_overwrite { import transfer_core(MUTANT = 3).* }
