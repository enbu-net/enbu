// Two devices can observe a cut in different orders. A third actor is the
// administrator. Its frozen snapshot can omit both old-epoch publications.
// Parent and child are whole atomic Commits. Imports get fresh IDs 2 and 3.
module artifact_replica {
  pure val devices = Set(0, 1)
  pure val originals = Set(0, 1)

  type State = {
    frozen: bool, active: bool, cut: Set[int], visible: Set[int],
    newEpoch: Set[int], listed: int -> Set[int], pinned: int -> Set[int],
    queued: Set[int], replacements: Set[int], completed: Set[int],
  }
  var s: State

  action init = s' = {
    frozen: false, active: false, cut: Set(), visible: Set(),
    newEpoch: Set(), listed: Map(0 -> Set(), 1 -> Set()),
    pinned: Map(0 -> Set(), 1 -> Set()), queued: Set(),
    replacements: Set(), completed: Set(),
  }

  action freeze = all {
    not(s.frozen),
    s' = s.with("cut", s.visible).with("frozen", true),
  }
  action activate = all {
    s.frozen, not(s.active), s' = s.with("active", true),
  }
  action refresh(d: int): bool = all {
    s.active, s' = s.with("newEpoch", s.newEpoch.union(Set(d))),
  }
  action stage(i: int): bool = all {
    not(s.newEpoch.contains(0)), not(s.completed.contains(i)),
    i == 0 or s.pinned.get(0).contains(0),
    s' = s.with("queued", s.queued.union(Set(i))),
  }
  // No implicit update to a pin. An acknowledgement can be lost.
  action publish(i: int): bool = all {
    s.queued.contains(i), not(s.newEpoch.contains(0)),
    s' = s.with("visible", s.visible.union(Set(i))),
  }
  action discover(d: int, i: int): bool = all {
    s.visible.contains(i),
    s' = s.with("listed", s.listed.set(d, s.listed.get(d).union(Set(i)))),
  }
  action acceptOld(d: int, i: int): bool = all {
    not(s.newEpoch.contains(d)), s.listed.get(d).contains(i),
    i == 0 or s.pinned.get(d).contains(0),
    s' = s.with("pinned", s.pinned.set(d, s.pinned.get(d).union(Set(i)))),
  }

  def recovery(d: int): Set[int] =
    if (s.newEpoch.contains(d))
      s.listed.get(d).union(s.pinned.get(d)).exclude(s.cut)
        .filter(i => not(s.replacements.contains(i + 2)))
    else Set()

  action recover(d: int, i: int): bool = all {
    recovery(d).contains(i),
    i == 0 or s.cut.contains(0) or s.replacements.contains(2),
    s' = s.with("replacements", s.replacements.union(Set(i + 2))),
  }
  action retry(i: int): bool = all {
    s.queued.contains(i), s.newEpoch.contains(0),
    s.cut.contains(i) or s.replacements.contains(i + 2),
    s' = s.with("queued", s.queued.exclude(Set(i)))
      .with("completed", s.completed.union(Set(i))),
  }
  action step = {
    nondet d = devices.oneOf()
    nondet i = originals.oneOf()
    any {
      freeze, activate, refresh(d), stage(i), publish(i), discover(d, i),
      acceptOld(d, i), recover(d, i), retry(i),
    }
  }

  val safety = and {
    s.cut.subseteq(s.visible),
    s.completed.intersect(s.queued) == Set(),
    s.completed.forall(i => s.cut.contains(i) or s.replacements.contains(i + 2)),
    s.replacements.contains(3) implies (s.replacements.contains(2) or s.cut.contains(0)),
    s.newEpoch.forall(d => s.listed.get(d).forall(i =>
      s.cut.contains(i) or s.replacements.contains(i + 2) or recovery(d).contains(i))),
  }

  run unobservedLostReplyTest =
    init.then(freeze).then(stage(0)).then(publish(0)).then(activate)
      .then(refresh(1)).then(discover(1, 0))
      .expect(safety and recovery(1) == Set(0) and s.queued == Set(0))
      .then(recover(1, 0)).then(refresh(0)).then(retry(0))
      .expect(safety and s.queued == Set() and recovery(1) == Set())

  run causalImportTest =
    init.then(freeze).then(stage(0)).then(publish(0)).then(discover(0, 0))
      .then(acceptOld(0, 0)).then(stage(1)).then(activate).then(publish(1))
      .then(refresh(1)).then(discover(1, 1)).then(discover(1, 0))
      .then(recover(1, 0)).then(recover(1, 1))
      .expect(safety and s.replacements == Set(2, 3))
}
