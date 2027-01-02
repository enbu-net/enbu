// Saved text has two lines (0,0). Device and server change one each.
// Versions denote distinct reviewed byte strings.
module offline {
  type State = {
    local: int, remote: int, generation: int, writer: bool, related: bool,
    proposed: bool, left: int, right: int, scope: int, approved: bool,
    separate: bool, original: int
  }
  var s: State
  action init = s' = {
    local: 1, remote: 1, generation: 1, writer: true, related: true,
    proposed: false, left: 0, right: 0, scope: 0, approved: false,
    separate: false, original: 0
  }
  action inspect = all {
    s.writer, s.related,
    s' = s.with("proposed",true).with("left",s.local)
          .with("right",s.remote).with("scope",s.generation)
  }
  action edit = s' = s.with("local",s.local + 1)
  action publish = s' = s.with("remote",s.remote + 1)
  action rotate = s' = s.with("writer",not(s.writer)).with("generation",s.generation+1)
  // Eviction, name reuse, deletion or unverified ancestry.
  action forget = s' = s.with("related",false)
  action copy = all {
    s.writer, s' = s.with("original",s.remote).with("separate",true)
  }
  action commit = all {
    s.writer, s.related, s.proposed,
    s.scope == s.generation, s.left == s.local, s.right == s.remote,
    s' = s.with("approved",true)
  }
  action step = any {
    s'=s,
    all {
      not(s.approved or s.separate),
      any {inspect, edit, publish, rotate, forget, copy, commit}
    }
  }
  val safety = and {
    not(s.approved and s.separate),
    not(s.approved) or and {
      s.writer, s.related, s.proposed, s.left==s.local,
      s.right==s.remote, s.scope==s.generation
    },
    not(s.separate) or s.remote == s.original
  }
  run okTest = init.then(inspect).then(commit).expect(s.approved and safety)
  run lateTest = init.then(inspect).then(publish).then(commit).fail()
  run changedTest = init.then(inspect).then(edit).then(commit).fail()
  run revokedTest = init.then(inspect).then(rotate).then(rotate).then(commit).fail()
  run lostTest = init.then(inspect).then(forget).then(commit).fail()
  run separateTest = init.then(forget).then(copy).expect(safety and s.separate)
}
