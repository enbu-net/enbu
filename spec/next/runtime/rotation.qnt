// One representative old file. Time is in abstract ticks (two per batch).
// A durable snapshot change is atomic. A failed publication or crash stutters.
// The owner's clock can pass the deadline offline. A checkpoint or service
// tick must then raise the minimum, without relaxing an earlier obligation.
module rotation {
  type State = {
    gen: int, floor: int, file: int, clock: int, due: int,
    oldest: int, required: int, partial: bool, writes: int, live: bool
  }
  var s: State
  pure val window = 2
  action init = s' = {
    gen: 0, floor: 0, file: 0, clock: 1, due: 0, oldest: 0,
    required: 0, partial: false, writes: 0, live: true
  }
  val late = s.due > 0 and (s.clock >= s.due or s.clock < s.due - window)
  pure def activate(x: State): State =
    x.with("floor",x.gen).with("due",0).with("oldest",0).with("required",x.gen)
  action planned = all {
    s.live,
    val newer = s.with("gen",s.gen + 1)
    val first = if (s.oldest == 0) s.clock else s.oldest
    val limit = if (s.due == 0) s.clock + window else s.due
    s' = if (late) activate(newer) else newer.with("oldest",first).with("due",limit)
  }
  action urgent = all {
    s.live,
    s' = activate(s.with("gen",s.gen + 1))
  }
  action tick = s' = s.with("clock",s.clock + 1)
  action rewind = all { s.clock > 1, s' = s.with("clock",s.clock - 1) }
  action service = all { s.live, s' = if (late) activate(s) else s }
  action escalate = all { s.live, s.due > 0, s' = activate(s) }
  action begin = all { s.live, s.file < s.floor, s' = s.with("partial",true) }
  // The destination is private until fully verified and published.
  action finish = all {
    s.live, s.partial,
    s' = activate(s).with("file",s.gen).with("partial",false).with("writes",s.writes+1)
  }
  action replace = all {
    s.live, s' = activate(s).with("file",s.gen).with("partial",false)
  }
  action crash = s' = s.with("live", false)
  action restart = s' = s.with("live", true)
  action step = any {
    planned, urgent, tick, rewind, service, escalate, begin, finish, replace, crash, restart
  }
  val safety = and {
    s.gen >= s.floor, s.floor >= s.required, s.gen >= s.file,
    (s.due == 0) == (s.gen == s.floor),
    if (s.due == 0) s.oldest == 0 else s.due == s.oldest + window,
    not(s.partial) or s.file < s.floor, s.writes <= s.file
  }
  run churnTest = init.then(planned).then(tick).then(planned).then(crash)
    .then(tick).then(restart).then(service).expect(safety and s.floor == 2 and s.due == 0)
  run urgentTest = init.then(urgent).then(begin).then(planned).then(finish)
    .expect(safety and s.file == 2 and s.writes == 1)
  run naturalTest = init.then(planned).then(replace).then(tick).then(tick)
    .then(service).expect(safety and s.file == 1 and s.writes == 0 and s.due == 0)
  run rollbackTest = init.then(tick).then(planned).then(rewind).then(service)
    .expect(safety and s.floor == 1)
  run earlyTest = init.then(planned).then(escalate).then(begin).then(finish)
    .expect(safety and s.file == 1)
  run noPrematureRewriteTest = init.then(planned).then(begin).fail()
}
