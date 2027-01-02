// Abstraction of the Go single-authority runtime. Two readers, two blobs
// and two scopes. A prepared recovery is invisible until its single signed
// publication, which is one step here: delivery.qnt separates listing,
// sending and publication, and landing.qnt a control which lands late.
module engine {
  type State = {
    epoch: int, readers: Set[int], writer: bool,
    target: int, x: int, y: int, cursor: int,
    scopes: Set[int], prepared: Set[int], owner: int, sealed: Set[int],
    current: int, retired: Set[int], gone: Set[int]
  }
  var s: State

  action init = s' = {
    epoch: 0, readers: Set(1,2), writer: true,
    target: 0, x: 0, y: 0, cursor: 2,
    scopes: Set(1), prepared: Set(), owner: 0, sealed: Set(1),
    current: 0, retired: Set(), gone: Set()
  }

  // Publication closes an inbox and installs a fresh snapshot before
  // the old one becomes eligible for retirement. Crashes stutter.
  pure def publish(a: State): State =
    a.with("current", a.current + 1)
     .with("retired", a.retired.union(Set(a.current)))
     .with("epoch", a.epoch + 1).with("prepared", Set())

  action downgrade = all {
    s.writer, s' = publish(s).with("writer", false)
  }
  action grant = all {
    not(s.writer), s.readers.contains(1), s' = publish(s).with("writer", true)
  }
  action remove(r: int): bool = all {
    s.readers.contains(r),
    s' = publish(s).with("readers", s.readers.exclude(Set(r)))
         .with("target", s.target+1).with("cursor", 0)
         .with("writer", s.writer and r != 1)
  }
  action rewrite = all {
    s.cursor < 2,
    if (s.cursor == 0) s' = publish(s).with("cursor",1).with("x",s.target)
    else s' = publish(s).with("cursor",2).with("y",s.target)
  }
  action createScope = all {
    s.scopes == Set(1),
    s' = s.with("scopes",Set(1,2)).with("sealed",Set(1,2)).with("prepared",Set())
  }
  action prepare(k: int): bool = all {
    s.owner == 0, s.scopes.contains(k),
    s' = s.with("prepared", s.prepared.union(Set(k)))
  }
  action recover = all {
    s.owner == 0, s.prepared == s.scopes,
    s' = publish(s).with("owner", 1).with("sealed", s.prepared)
      .with("target",s.target+1).with("cursor",0)
  }
  action prune(k: int): bool = all {
    s.retired.contains(k),
    s' = s.with("gone",s.gone.union(Set(k)))
  }
  action step = {
    nondet r = Set(1,2).oneOf()
    nondet k = Set(0,1,2,3,4,5,6,7,8,9,10,11,12).oneOf()
    any {
      downgrade, grant, remove(r), rewrite, createScope,
      prepare(r), recover, prune(k), s' = publish(s), s' = s
    }
  }
  val safety = and {
    not(s.writer) or s.readers.contains(1),
    s.sealed == s.scopes,
    s.cursor < 1 or s.x == s.target,
    s.cursor < 2 or s.y == s.target,
    not(s.gone.contains(s.current)), s.gone.subseteq(s.retired)
  }

  run secondRemovalTest =
    init.then(remove(1)).then(rewrite).then(remove(2))
      .expect(safety and s.cursor == 0).then(rewrite).then(rewrite)
      .expect(safety and s.x == 2 and s.y == 2)
  run missedScopeTest =
    init.then(prepare(1)).then(createScope).then(prepare(1)).then(recover).fail()
  run recoverAndPruneTest =
    init.then(createScope).then(prepare(1)).then(prepare(2)).then(recover)
      .then(prune(0)).expect(safety and s.owner == 1)
}
