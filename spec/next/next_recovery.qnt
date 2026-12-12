// Replacing the Recovery Code across scopes (spec/next/README.md, Recovery
// Code). Moving the Root to the new code and moving each scope's keyset to
// it are separate steps; the process may stop at any point and resume from
// the Root's `recovery` list, and scopes may be created meanwhile.
//
// Keys: 9 is the old code, 7 the new one. A scope is readable through a
// kit when its keyset wraps to a code key that the person holds and that
// is still in the Root.
module next_recovery {
  type State = {
    scopes: Set[int],
    recipients: int -> Set[int],
    signers: Set[int],
    progress: Set[int],
    recovering: bool,
    kits: Set[int],
    nextScope: int,
  }

  pure val OLD = 9
  pure val NEW = 7
  pure val MAX_SCOPE = 4

  var s: State

  action init = s' = {
    scopes: Set(1, 2), recipients: Map(1 -> Set(OLD), 2 -> Set(OLD)),
    signers: Set(OLD), progress: Set(), recovering: false, kits: Set(OLD), nextScope: 3,
  }

  // Step 1: the person saves the new kit before anything is published.
  action prepare = all { not(s.kits.contains(NEW)), s' = s.with("kits", s.kits.union(Set(NEW))) }

  // Step 2: Root update A adds the new code, keeps the old one and lists
  // every scope of the directory as still to move.
  action rootA = all {
    s.kits.contains(NEW), not(s.recovering), not(s.signers.contains(NEW)),
    s' = s.with("signers", s.signers.union(Set(NEW))).with("progress", s.scopes).with("recovering", true),
  }

  // Step 3: one scope gets a new data key (generation + 1) wrapped to the
  // new code and not to the old one, and leaves the list. Its later data
  // is closed to the old code from here on.
  action move(sc: int): bool = all {
    s.recovering, s.progress.contains(sc),
    s' = s.with("recipients", s.recipients.setBy(sc, r => r.exclude(Set(OLD)).union(Set(NEW))))
          .with("progress", s.progress.exclude(Set(sc))),
  }

  // A scope created meanwhile wraps to the code keys the Root lists, only
  // to the new one once recovery started.
  action create = all {
    s.nextScope <= MAX_SCOPE,
    val sc = s.nextScope
    s' = s.with("scopes", s.scopes.union(Set(sc)))
          .with("recipients", s.recipients.put(sc, if (s.recovering) s.signers.exclude(Set(OLD)) else s.signers))
          .with("nextScope", sc + 1),
  }

  // Step 4: Root update B removes the old code once the list is empty and
  // no scope in the directory wraps its current data key to the old code.
  action rootB = all {
    s.recovering, s.progress == Set(),
    s.scopes.forall(sc => s.recipients.get(sc).contains(NEW) and not(s.recipients.get(sc).contains(OLD))),
    s' = s.with("signers", s.signers.exclude(Set(OLD))).with("recovering", false),
  }

  // The old kit is destroyed only after the Root no longer lists it.
  action destroyOld = all {
    not(s.signers.contains(OLD)), s.kits.contains(OLD),
    s' = s.with("kits", s.kits.exclude(Set(OLD))),
  }

  action idle = s' = s

  action step = {
    nondet sc = s.scopes.oneOf()
    any { idle, prepare, rootA, move(sc), create, rootB, destroyOld }
  }

  // At every point (including a stop or a crash between any two steps)
  // the person can read every scope with a kit they hold whose key the
  // Root still lists, and sign as that key.
  val recoverable = s.scopes.forall(sc =>
    s.recipients.get(sc).intersect(s.kits).intersect(s.signers) != Set())
  // Once the Root no longer lists the old code ("recovery complete"), no
  // scope's current data key is wrapped to it.
  val oldClosed = s.signers.contains(OLD) or s.scopes.forall(sc => not(s.recipients.get(sc).contains(OLD)))
  val safety = recoverable and oldClosed

  // Probe: recovery completes.
  val neverDone = not(s.kits == Set(NEW) and s.scopes.forall(sc => s.recipients.get(sc) == Set(NEW)))

  run fullRecoveryTest =
    init.then(prepare).then(rootA).then(move(1)).then(create).then(move(2)).then(rootB)
      .then(destroyOld)
      .expect(safety and not(neverDone))

  // A scope created during recovery already wraps to the new code.
  run scopeCreatedMidwayTest =
    init.then(prepare).then(rootA).then(create).expect(s.recipients.get(3) == Set(NEW))

  // Moving a scope closes its new data key to the old code at once.
  run moveRotatesTest =
    init.then(prepare).then(rootA).then(move(1)).expect(safety and s.recipients.get(1) == Set(NEW))

  // Root update B before every scope moved is refused.
  run earlyFinishRefusedTest =
    init.then(prepare).then(rootA).then(move(1)).then(rootB).fail()
}
