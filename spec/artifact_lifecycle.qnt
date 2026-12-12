// Publication and recovery contract. IDs 0 and 1 identify separately queued
// atomic edits; each needs a distinct data object and a signed record.
module artifact_lifecycle {
  pure val commits = Set(0, 1)
  pure val epochs = Set(0, 1, 2)
  type State = {
    epoch: int, authorized: bool, fork: bool,
    staged: int -> int, uploaded: Set[int], visible: Set[int],
    accepted: Set[int], acked: Set[int], baselined: Set[int],
    recovery: Set[int], imported: Set[int], retained: Set[int], prepared: bool,
    oldKeys: Set[int], grants: Set[int], online: bool,
  }
  var s: State

  action init = s' = {
    epoch: 0, authorized: true, fork: false,
    staged: Map(0 -> -1, 1 -> -1), uploaded: Set(), visible: Set(),
    accepted: Set(), acked: Set(), baselined: Set(),
    recovery: Set(), imported: Set(), retained: Set(), prepared: false,
    oldKeys: Set(), grants: Set(), online: true,
  }

  action stage(i: int): bool = all {
    s.authorized, not(s.fork), s.online, s.staged.get(i) == -1,
    s' = s.with("staged", s.staged.set(i, s.epoch)),
  }
  action upload(i: int): bool = all {
    s.online, s.staged.get(i) == s.epoch,
    s' = s.with("uploaded", s.uploaded.union(Set(i))),
  }
  action publish(i: int): bool = all {
    s.online, s.authorized, not(s.fork),
    s.staged.get(i) == s.epoch, s.uploaded.contains(i),
    s' = s.with("visible", s.visible.union(Set(i))),
  }
  action accept(i: int): bool = all {
    s.online, s.visible.contains(i), s.uploaded.contains(i),
    s.staged.get(i) == s.epoch,
    s' = s.with("accepted", s.accepted.union(Set(i))),
  }
  action acknowledge(i: int): bool = all {
    s.online, s.visible.contains(i) or s.baselined.contains(i),
    s' = s.with("acked", s.acked.union(Set(i))),
  }
  action disconnect = s' = s.with("online", false)
  action reconnect = s' = s.with("online", true)
  action fork = s' = s.with("fork", true)
  action resolve = s' = s.with("fork", false)

  action prepare = all {
    s.online, s.authorized, not(s.fork), not(s.prepared),
    s' = s.with("retained", s.accepted).with("prepared", true),
  }
  action rotate(revoke: bool): bool = all {
    s.online, s.authorized, not(s.fork), s.prepared, s.epoch < 2,
    s' = s.with("baselined", s.baselined.union(s.retained))
      .with("recovery", s.recovery.union(s.accepted.exclude(s.retained)))
      .with("accepted", Set()).with("prepared", false)
      .with("epoch", s.epoch + 1).with("authorized", not(revoke)),
  }
  action prune(i: int): bool = all {
    s.online, s.baselined.contains(i),
    s' = s.with("visible", s.visible.exclude(Set(i))).with("uploaded", s.uploaded.exclude(Set(i))),
  }
  action importRecovered(i: int): bool = all {
    s.online, s.authorized, not(s.fork), s.recovery.contains(i),
    s' = s.with("imported", s.imported.union(Set(i))),
  }
  action grant(e: int): bool = all {
    s.online, s.authorized, not(s.fork), e < s.epoch,
    s' = s.with("grants", s.grants.union(Set(e))).with("oldKeys", s.oldKeys.union(Set(e))),
  }

  action step = {
    nondet i = commits.oneOf()
    nondet e = epochs.oneOf()
    any {
      stage(i), upload(i), publish(i), accept(i), acknowledge(i),
      disconnect, reconnect, fork, resolve, prepare,
      rotate(false), rotate(true), prune(i), grant(e), importRecovered(i),
    }
  }

  val safety = and {
    s.visible.subseteq(s.uploaded),
    s.acked.subseteq(s.visible.union(s.baselined)),
    s.accepted.subseteq(s.visible),
    s.accepted.forall(i => s.staged.get(i) == s.epoch),
    s.baselined.intersect(s.recovery) == Set(),
    s.recovery.subseteq(s.visible),
    s.imported.subseteq(s.recovery),
    s.oldKeys == s.grants,
    s.grants.forall(e => e < s.epoch),
  }

  run lostReplyAndCutTest =
    init.then(stage(0)).then(upload(0)).then(publish(0)).then(disconnect)
      .then(reconnect).then(publish(0)).then(acknowledge(0)).then(accept(0))
      .then(prepare).then(stage(1)).then(upload(1)).then(publish(1)).then(accept(1))
      .then(rotate(false)).expect(safety and s.recovery == Set(1))
      .then(prune(0)).then(importRecovered(1)).then(grant(0)).expect(safety and s.oldKeys == Set(0))
      .then(prepare).then(rotate(true)).expect(safety and not(s.authorized))
}
