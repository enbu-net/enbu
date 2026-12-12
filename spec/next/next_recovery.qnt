// Replacing the Recovery Code across scopes (spec/next/README.md, Recovery
// Code). Moving the Root to the new code and moving each scope's keyset to
// it are separate steps; the process may stop at any point and resume from
// the Root's `recovery` list, and scopes may be created meanwhile.
//
// A scope's directory entry names the Root it was registered under. A Root
// update carries the scopes it saw (its `grants`), so Root update A fixes
// the set to move and Root update B certifies that set moved. A device that
// had not yet seen the newest Root registers under an older one: its entry
// is held (no Grant is active, nobody writes into it, it counts for no
// gate) until a Root update after recovery approves it, which gives the
// scope a new data key wrapped to the current codes.
//
// Keys: 9 is the old code, 7 the new one. A scope is readable through a
// kit when its keyset wraps to a code key that the person holds and that
// is still in the Root. The codes read only the scopes in `reads` (the
// Root entry's `scopes`); a replacement keeps that set.
module next_recovery {
  type State = {
    scopes: Set[int],
    reads: Set[int],
    recipients: int -> Set[int],
    signers: Set[int],
    progress: Set[int],
    recovering: bool,
    kits: Set[int],
    nextScope: int,
    rootVer: int,
    codesAt: int -> Set[int],
    held: Set[int],
    heldReads: Set[int],
    approved: Set[int],
  }

  pure val OLD = 9
  pure val NEW = 7
  pure val MAX_SCOPE = 5

  var s: State

  action init = s' = {
    scopes: Set(1, 2, 3), reads: Set(1, 2), recipients: Map(1 -> Set(OLD), 2 -> Set(OLD), 3 -> Set()),
    signers: Set(OLD), progress: Set(), recovering: false, kits: Set(OLD), nextScope: 4,
    rootVer: 0, codesAt: Map(0 -> Set(OLD)), held: Set(), heldReads: Set(), approved: Set(),
  }

  // A new Root version; `codes` are the code keys a scope registered under
  // it wraps to (only the new one once recovery started).
  pure def bump(st: State, codes: Set[int]): State =
    st.with("rootVer", st.rootVer + 1).with("codesAt", st.codesAt.put(st.rootVer + 1, codes))

  // Step 1: the person saves the new kit before anything is published.
  action prepare = all { not(s.kits.contains(NEW)), s' = s.with("kits", s.kits.union(Set(NEW))) }

  // Step 2: Root update A adds the new code, keeps the old one and lists
  // every scope the codes read as still to move.
  action rootA = all {
    s.kits.contains(NEW), not(s.recovering), not(s.signers.contains(NEW)),
    s' = bump(s, Set(NEW)).with("signers", s.signers.union(Set(NEW))).with("progress", s.reads).with("recovering", true),
  }

  // Step 3: one scope gets a new data key (generation + 1) wrapped to the
  // new code and not to the old one, and leaves the list. Its later data
  // is closed to the old code from here on.
  action move(sc: int): bool = all {
    s.recovering, s.progress.contains(sc),
    s' = s.with("recipients", s.recipients.setBy(sc, r => r.exclude(Set(OLD)).union(Set(NEW))))
          .with("progress", s.progress.exclude(Set(sc))),
  }

  // A scope created meanwhile, by a device whose newest Root is version
  // `seen`, wraps to that Root's code keys if the codes read it, else to
  // none. Registered under the current Root it is active (the next Root
  // update carries it); under an older one it is held.
  action create(read: bool, seen: int): bool = all {
    s.nextScope <= MAX_SCOPE, seen <= s.rootVer,
    val sc = s.nextScope
    val wraps = if (read) s.codesAt.get(seen) else Set()
    val base = s.with("recipients", s.recipients.put(sc, wraps)).with("nextScope", sc + 1)
    s' = if (seen == s.rootVer)
      base.with("scopes", s.scopes.union(Set(sc))).with("reads", if (read) s.reads.union(Set(sc)) else s.reads)
    else
      base.with("held", s.held.union(Set(sc))).with("heldReads", if (read) s.heldReads.union(Set(sc)) else s.heldReads),
  }

  // A Root update after recovery approves a held scope: it becomes active
  // with a new data key wrapped to the current codes (if they read it).
  // Approvals wait while a recovery is in progress; ordinary edits do not.
  action approve(sc: int): bool = all {
    not(s.recovering), s.held.contains(sc),
    val read = s.heldReads.contains(sc)
    s' = bump(s, s.signers)
          .with("held", s.held.exclude(Set(sc))).with("heldReads", s.heldReads.exclude(Set(sc)))
          .with("approved", s.approved.union(Set(sc)))
          .with("scopes", s.scopes.union(Set(sc))).with("reads", if (read) s.reads.union(Set(sc)) else s.reads)
          .with("recipients", s.recipients.put(sc, if (read) s.signers else Set())),
  }

  // Any later key rotation of an active scope (a reader added or removed)
  // wraps to the code keys of the newest Root the publisher knows
  // (`keyset.root`), never to those of the Root a carried Grant names: a
  // removed code key is never wrapped to again.
  action rekey(sc: int): bool = all {
    s.scopes.contains(sc), not(s.progress.contains(sc)),
    s' = s.with("recipients", s.recipients.put(sc,
      if (s.reads.contains(sc)) s.codesAt.get(s.rootVer) else Set())),
  }

  // Step 4: Root update B removes the old code once the list is empty and
  // no scope in the directory wraps its current data key to the old code,
  // and every scope the codes read wraps to the new one.
  action rootB = all {
    s.recovering, s.progress == Set(),
    s.scopes.forall(sc => not(s.recipients.get(sc).contains(OLD))),
    s.reads.forall(sc => s.recipients.get(sc).contains(NEW)),
    s' = bump(s, Set(NEW)).with("signers", s.signers.exclude(Set(OLD))).with("recovering", false),
  }

  // The old kit is destroyed only after the Root no longer lists it.
  action destroyOld = all {
    not(s.signers.contains(OLD)), s.kits.contains(OLD),
    s' = s.with("kits", s.kits.exclude(Set(OLD))),
  }

  action idle = s' = s

  action step = {
    nondet sc = s.scopes.oneOf()
    nondet read = Bool.oneOf()
    nondet seen = 0.to(s.rootVer).oneOf()
    nondet h = s.held.union(Set(0)).oneOf()
    any { idle, prepare, rootA, move(sc), rekey(sc), create(read, seen), approve(h), rootB, destroyOld }
  }

  // At every point (including a stop or a crash between any two steps)
  // the person can read every scope with a kit they hold whose key the
  // Root still lists, and sign as that key.
  val recoverable = s.reads.forall(sc =>
    s.recipients.get(sc).intersect(s.kits).intersect(s.signers) != Set())
  // Once the Root no longer lists the old code ("recovery complete"), no
  // scope's current data key is wrapped to it.
  val oldClosed = s.signers.contains(OLD) or s.scopes.forall(sc => not(s.recipients.get(sc).contains(OLD)))
  // A held scope is neither read through the codes nor counted: it is in
  // no active set, so no gate depends on it.
  val heldApart = s.held.intersect(s.scopes) == Set() and s.heldReads.intersect(s.reads) == Set()
  val safety = recoverable and oldClosed and scopedReads and heldApart

  // Probe: a scope registered under an older Root is approved later.
  val neverApproved = s.approved == Set()

  // Probe: recovery completes.
  val neverDone = not(s.kits == Set(NEW) and s.reads.forall(sc => s.recipients.get(sc) == Set(NEW)))

  // A scope the codes do not read never gets a code wrap.
  val scopedReads = s.scopes.exclude(s.reads).forall(sc => s.recipients.get(sc).intersect(Set(OLD, NEW)) == Set())

  run fullRecoveryTest =
    init.then(prepare).then(rootA).then(move(1)).then(create(true, s.rootVer)).then(move(2)).then(rootB)
      .then(destroyOld)
      .expect(safety and not(neverDone))

  // A scope created during recovery already wraps to the new code.
  run scopeCreatedMidwayTest =
    init.then(prepare).then(rootA).then(create(true, s.rootVer)).expect(s.recipients.get(4) == Set(NEW))

  // A scope the codes never read (3) needs no move and blocks nothing.
  run unreadScopeTest =
    init.then(prepare).then(rootA).then(move(1)).then(move(2)).then(create(false, s.rootVer)).then(rootB)
      .expect(safety and s.recipients.get(3) == Set() and s.recipients.get(4) == Set())

  // Moving a scope closes its new data key to the old code at once.
  run moveRotatesTest =
    init.then(prepare).then(rootA).then(move(1)).expect(safety and s.recipients.get(1) == Set(NEW))

  // Root update B before every scope moved is refused.
  run earlyFinishRefusedTest =
    init.then(prepare).then(rootA).then(move(1)).then(rootB).fail()

  // A device that has not seen Root update A registers a scope under the
  // old Root: the scope is held, wraps only to the old code (and nobody
  // writes into it), and does not block Root update B.
  run staleCreationHeldTest =
    init.then(prepare).then(rootA).then(create(true, 0)).then(move(1)).then(move(2)).then(rootB)
      .expect(safety and s.held == Set(4) and s.recipients.get(4) == Set(OLD))

  // After recovery the held scope is approved under the current Root with
  // a new data key wrapped to the new code only.
  run heldApprovedAfterRecoveryTest =
    init.then(prepare).then(rootA).then(create(true, 0)).then(move(1)).then(move(2)).then(rootB)
      .then(approve(4)).then(destroyOld)
      .expect(safety and s.recipients.get(4) == Set(NEW) and s.reads.contains(4) and not(neverDone))

  // A device that saw only the Root before recovery creates a scope after
  // Root update B: held too, never active with the old code's wrap.
  run staleAfterRecoveryTest =
    init.then(prepare).then(rootA).then(move(1)).then(move(2)).then(rootB).then(create(true, 0))
      .expect(safety and s.held == Set(4))

  // Approvals wait while a recovery is in progress.
  run approveWaitsTest =
    init.then(prepare).then(rootA).then(create(true, 0)).then(approve(4)).fail()

  // A scope whose Grant was carried from the Root before recovery adds a
  // reader after Root update B: the new data key wraps to the new code
  // only, although the Grant's Root still lists the old one.
  run rekeyAfterRemovalTest =
    init.then(prepare).then(rootA).then(move(1)).then(move(2)).then(rootB).then(destroyOld).then(rekey(1))
      .expect(safety and s.recipients.get(1) == Set(NEW))
}
