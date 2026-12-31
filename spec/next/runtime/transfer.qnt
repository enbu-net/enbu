// Prefix acknowledgement is durable. Remote PUT and its local receipt
// are distinct actions. The last piece may exist after a lost response.
// Verified plaintext is published to its final path only at the very end.
module transfer {
  type State = {
    ack: int, remote: int, cancelled: bool, due: int, matches: bool, current: bool,
    sent: bool, paused: bool, retry: bool, temp: int, clean: bool, complete: bool,
    occupied: bool, overwritten: bool, stale: bool
  }
  var s: State
  pure val parts = 3
  action init = s' = {
    ack: 0, remote: 0, cancelled: false, due: 0, matches: true, current: true,
    sent: false, paused: false, retry: false, temp: 0, clean: true, complete: false,
    occupied: false, overwritten: false, stale: false
  }
  action storePart = all {
    not(s.cancelled), s.matches, s.ack < parts, s.current,
    s' = s.with("remote",s.ack + 1)
  }
  action receipt = all {
    not(s.cancelled), s.matches, s.ack < s.remote, s.current,
    s' = s.with("ack", s.ack + 1)
  }
  // Final publication and durable queue state. An explicit stop before
  // publication is held across restarts. Network failure alone permits
  // automatic retry. Once accepted, a late stop cannot undo delivery.
  val ready = not(s.cancelled) and s.current and s.matches and not(s.sent) and s.ack == parts
  action publish = all {
    ready, not(s.paused), not(s.retry),
    s' = s.with("sent", true).with("stale", not(s.current) or not(s.matches))
  }
  action pause = all {
    ready, s' = s.with("paused",true).with("retry",false)
  }
  action transient = all {
    ready, not(s.paused), s' = s.with("retry",true)
  }
  action retrySend = all {
    s.retry, ready,
    s' = s.with("retry",false).with("sent",true)
  }
  action manualSend = all {
    s.paused, ready, s' = s.with("paused",false).with("sent",true)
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
    not(s.occupied), s.temp == parts, s.clean,
    s' = s.with("complete",true).with("occupied",true).with("overwritten",s.occupied)
  }
  action step = any {
    storePart, receipt, publish, pause, transient, retrySend, manualSend,
    cancel, erase, advance, readPart, corrupt, interrupt, link,
    s' = s.with("matches",not(s.matches)),
    s' = s.with("current",false),
    s' = s.with("occupied",true),
    s' = s
  }
  val safety = and {
    if (s.cancelled) s.remote <= s.due and not(s.sent) else s.ack <= s.remote,
    s.remote >= 0, s.remote <= s.ack+1, s.remote <= parts,
    not(s.paused) or (not(s.retry) and not(s.sent) and not(s.cancelled)),
    not(s.retry) or (not(s.sent) and not(s.cancelled)),
    not(s.sent) or s.ack == parts, not(s.stale), not(s.overwritten),
    not(s.complete) or (s.clean and s.temp == parts and s.occupied and s.sent)
  }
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
}
