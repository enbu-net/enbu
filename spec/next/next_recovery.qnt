// Replacing the Recovery Code across scopes (spec/next/README.md, Recovery
// Code), repeated: each recovery moves from the current code to a new one.
// Moving the Root to the new code and moving each scope's tree root seal to it are
// separate steps; the process may stop at any point and resume from the
// Root's `recovery` list, and scopes may be created meanwhile.
//
// Scope registration is approved by the Root: a scope's first Grant names
// the Root its registering device saw. A verifier at the newest Root sees
// it active when that Root is the newest, or when a later Root update
// carries it (`grants`); otherwise it is held (no Grant is active, nobody
// writes into it, it counts for no gate) until a Root update after
// recovery approves it with a new data key wrapped to the current codes.
// A Root update carries only the scopes its signers saw, so a scope in use
// that the recovering device has not seen is left out by Root update A and
// becomes held too.
//
// Codes are 9, 10, 11, 12 in order. A scope is readable through a kit when
// its keys-head seals to a code key that the person holds and that is still
// in the Root. The codes read only the scopes in `reads` (the Root entry's
// `scopes`); a replacement keeps that set.
module next_recovery {
  type State = {
    scopes: Set[int],
    reads: Set[int],
    recipients: int -> Set[int],
    signers: Set[int],
    code: int,
    progress: Set[int],
    recovering: bool,
    kits: Set[int],
    nextScope: int,
    rootVer: int,
    codesAt: int -> Set[int],
    held: Set[int],
    heldReads: Set[int],
    approved: Set[int],
    // Held scopes the person gave up recovering through the codes (their
    // data stays with the member devices that hold it).
    abandoned: Set[int],
    recoveries: int,
    // Ghost: scopes registered from a Root whose codes include one already
    // destroyed (a device offline since before that recovery).
    stale: Set[int],
  }

  pure val FIRST = 9
  pure val MAX_CODE = 12
  pure val ALL_CODES = FIRST.to(MAX_CODE)
  pure val MAX_SCOPE = 6

  var s: State

  action init = s' = {
    scopes: Set(1, 2, 3), reads: Set(1, 2), recipients: Map(1 -> Set(FIRST), 2 -> Set(FIRST), 3 -> Set()),
    signers: Set(FIRST), code: FIRST, progress: Set(), recovering: false, kits: Set(FIRST), nextScope: 4,
    rootVer: 0, codesAt: Map(0 -> Set(FIRST)), held: Set(), heldReads: Set(), approved: Set(), abandoned: Set(),
    recoveries: 0, stale: Set(),
  }

  // A new Root version; `codes` are the code keys a scope registered under
  // it wraps to (only the new one once recovery started).
  pure def bump(st: State, codes: Set[int]): State =
    st.with("rootVer", st.rootVer + 1).with("codesAt", st.codesAt.put(st.rootVer + 1, codes))
  pure def oldCodes(st: State): Set[int] = st.signers.exclude(Set(st.code))

  // Step 1: the person saves the new kit before anything is published.
  action prepare = all {
    not(s.recovering), s.code < MAX_CODE, s.signers == Set(s.code),
    s' = s.with("code", s.code + 1).with("kits", s.kits.union(Set(s.code + 1))),
  }

  // Step 2: Root update A adds the new code, keeps the old one and lists
  // every scope the codes read among those its signers saw as still to
  // move. A scope they did not see is not carried: it becomes held.
  action rootA(saw: Set[int]): bool = all {
    s.kits.contains(s.code), not(s.recovering), not(s.signers.contains(s.code)), saw.subseteq(s.scopes),
    val missed = s.scopes.exclude(saw)
    s' = bump(s, Set(s.code)).with("signers", s.signers.union(Set(s.code)))
          .with("progress", s.reads.intersect(saw)).with("recovering", true)
          .with("scopes", saw).with("reads", s.reads.intersect(saw))
          .with("held", s.held.union(missed)).with("heldReads", s.heldReads.union(s.reads.intersect(missed))),
  }

  // Step 3: one scope gets a new data key (generation + 1) wrapped to the
  // new code and not to the old one, and leaves the list. Its later data
  // is closed to the old code from here on.
  action move(sc: int): bool = all {
    s.recovering, s.progress.contains(sc),
    s' = s.with("recipients", s.recipients.setBy(sc, r => r.exclude(oldCodes(s)).union(Set(s.code))))
          .with("progress", s.progress.exclude(Set(sc))),
  }

  // A scope created by a device whose newest Root is version `seen`. It
  // wraps to that Root's code keys if the codes read it, else to none. A
  // verifier at the newest Root sees it active only if `seen` is that Root
  // (the next Root update carries it); otherwise it is held.
  action create(read: bool, seen: int): bool = all {
    s.nextScope <= MAX_SCOPE, seen <= s.rootVer,
    val sc = s.nextScope
    val wraps = if (read) s.codesAt.get(seen) else Set()
    val base = s.with("recipients", s.recipients.put(sc, wraps)).with("nextScope", sc + 1)
                .with("stale", if (wraps.exists(k => not(s.kits.contains(k)))) s.stale.union(Set(sc)) else s.stale)
    s' = if (seen == s.rootVer)
      base.with("scopes", s.scopes.union(Set(sc))).with("reads", if (read) s.reads.union(Set(sc)) else s.reads)
    else
      base.with("held", s.held.union(Set(sc))).with("heldReads", if (read) s.heldReads.union(Set(sc)) else s.heldReads),
  }

  // A Root update after recovery approves a held scope: it becomes active
  // with a new data key wrapped to the current codes (if they read it).
  // Approvals and new registrations' activation wait while a recovery is
  // in progress; ordinary edits in active scopes do not.
  action approve(sc: int): bool = all {
    not(s.recovering), s.held.contains(sc),
    val read = s.heldReads.contains(sc)
    s' = bump(s, s.signers)
          .with("held", s.held.exclude(Set(sc))).with("heldReads", s.heldReads.exclude(Set(sc)))
          .with("approved", s.approved.union(Set(sc))).with("abandoned", s.abandoned.exclude(Set(sc)))
          .with("scopes", s.scopes.union(Set(sc))).with("reads", if (read) s.reads.union(Set(sc)) else s.reads)
          .with("recipients", s.recipients.put(sc, if (read) s.signers else Set())),
  }

  // The person gives up recovering a held scope through the codes: shown
  // as "only on the devices that hold it", never decided silently.
  action abandon(sc: int): bool = all {
    s.held.contains(sc), not(s.abandoned.contains(sc)),
    s' = s.with("abandoned", s.abandoned.union(Set(sc))),
  }

  // Any later key rotation of an active scope (a reader added or removed)
  // wraps to the code keys of the newest Root the publisher knows
  // (the keys-head `root`), never to those of the Root a carried Grant names: a
  // removed code key is never wrapped to again.
  action rekey(sc: int): bool = all {
    s.scopes.contains(sc), not(s.progress.contains(sc)),
    s' = s.with("recipients", s.recipients.put(sc,
      if (s.reads.contains(sc)) s.codesAt.get(s.rootVer) else Set())),
  }

  // An Authority offline since Root version `seen` comes back and rotates
  // a scope's key from its old view. Verifiers refuse a keys-head that seals
  // to a code key their Root removed, so it lands only when that view's
  // codes are all still in the Root; otherwise the Authority must first
  // catch up (fetch the newer Root, which the keys-head `root` then names).
  action staleRekey(sc: int, seen: int): bool = all {
    s.scopes.contains(sc), not(s.progress.contains(sc)), seen <= s.rootVer,
    val wraps = if (s.reads.contains(sc)) s.codesAt.get(seen) else Set()
    all {
      wraps.subseteq(s.signers), not(s.reads.contains(sc)) or wraps.contains(s.code) or not(s.recovering),
      s' = s.with("recipients", s.recipients.put(sc, wraps)),
    }
  }

  // Step 4: Root update B removes the old code once the list is empty and
  // no active scope wraps its current data key to the old code, and every
  // active scope the codes read wraps to the new one.
  action rootB = all {
    s.recovering, s.progress == Set(),
    s.scopes.forall(sc => s.recipients.get(sc).intersect(oldCodes(s)) == Set()),
    s.reads.forall(sc => s.recipients.get(sc).contains(s.code)),
    s' = bump(s, Set(s.code)).with("signers", Set(s.code)).with("recovering", false)
          .with("recoveries", s.recoveries + 1),
  }

  // An old kit is destroyed only after the Root no longer lists it and
  // every scope outside the moved set that still wraps to it (a held
  // scope) was approved under the current codes or explicitly abandoned.
  action destroy(k: int): bool = all {
    s.kits.contains(k), not(s.signers.contains(k)),
    s.held.forall(sc => not(s.recipients.get(sc).contains(k)) or s.abandoned.contains(sc)),
    s' = s.with("kits", s.kits.exclude(Set(k))),
  }

  action idle = s' = s

  action step = {
    nondet sc = s.scopes.oneOf()
    nondet read = Bool.oneOf()
    nondet seen = 0.to(s.rootVer).oneOf()
    nondet h = s.held.union(Set(0)).oneOf()
    nondet saw = s.scopes.powerset().oneOf()
    nondet k = s.kits.oneOf()
    any {
      idle, prepare, rootA(saw), move(sc), rekey(sc), staleRekey(sc, seen), create(read, seen), approve(h), abandon(h), rootB,
      destroy(k),
    }
  }

  // At every point (including a stop or a crash between any two steps)
  // the person can read every active scope the codes read with a kit they
  // hold whose key the Root still lists, and sign as that key.
  val recoverable = s.reads.forall(sc =>
    s.recipients.get(sc).intersect(s.kits).intersect(s.signers) != Set())
  // A code key the Root no longer lists wraps no active scope's current
  // data key.
  val oldClosed = s.scopes.forall(sc => s.recipients.get(sc).intersect(ALL_CODES).subseteq(s.signers))
  // A held scope is neither read through the codes nor counted: it is in
  // no active set, so no gate depends on it.
  val heldApart = s.held.intersect(s.scopes) == Set() and s.heldReads.intersect(s.reads) == Set()
  // A scope the codes do not read never gets a code wrap.
  val scopedReads = s.scopes.exclude(s.reads).forall(sc => s.recipients.get(sc).intersect(ALL_CODES) == Set())
  // No kit is destroyed while a held scope depends on it, unless the
  // person gave that scope up (or it was registered after that kit was
  // already gone, by a device offline since).
  val noSilentLoss = s.held.forall(sc => s.abandoned.contains(sc) or s.stale.contains(sc) or
    s.recipients.get(sc).intersect(ALL_CODES) == Set() or s.recipients.get(sc).intersect(s.kits) != Set())
  val safety = recoverable and oldClosed and scopedReads and heldApart and noSilentLoss

  // Probes: recovery completes; it completes three times in a row; a held
  // scope is approved later; Root update A misses a scope in use.
  val neverDone = s.recoveries == 0
  val neverThree = s.recoveries < 3
  val neverApproved = s.approved == Set()
  val neverMissed = not(s.held.exists(sc => sc <= 3))

  run fullRecoveryTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(create(true, s.rootVer)).then(move(2)).then(rootB)
      .then(destroy(9))
      .expect(safety and not(neverDone) and s.kits == Set(10))

  // Three recoveries in a row, each closing the previous code.
  run threeRecoveriesTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(rootB).then(destroy(9))
      .then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(rootB).then(destroy(10))
      .then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(rootB).then(destroy(11))
      .expect(safety and not(neverThree) and s.kits == Set(12) and s.recipients.get(1) == Set(12))

  // A second recovery starts only after the first finished.
  run overlappingRecoveryRefusedTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(prepare).fail()

  // A scope created during recovery already wraps to the new code.
  run scopeCreatedMidwayTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(create(true, s.rootVer)).expect(s.recipients.get(4) == Set(10))

  // A scope the codes never read (3) needs no move and blocks nothing.
  run unreadScopeTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(create(false, s.rootVer)).then(rootB)
      .expect(safety and s.recipients.get(3) == Set() and s.recipients.get(4) == Set())

  // Moving a scope closes its new data key to the old code at once.
  run moveRotatesTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).expect(safety and s.recipients.get(1) == Set(10))

  // Root update B before every scope moved is refused.
  run earlyFinishRefusedTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(rootB).fail()

  // The recovering device had not seen scope 2: Root update A leaves it
  // out, so it is held from then on. Recovery completes for scope 1, but
  // the old kit stays until scope 2 is approved (or abandoned).
  run missedScopeHeldTest =
    init.then(prepare).then(rootA(Set(1, 3))).expect(s.held == Set(2) and s.progress == Set(1))
      .then(move(1)).then(rootB).expect(safety and not(neverMissed))
      .then(destroy(9)).fail()
  run missedScopeApprovedTest =
    init.then(prepare).then(rootA(Set(1, 3))).then(move(1)).then(rootB).then(approve(2)).then(destroy(9))
      .expect(safety and s.recipients.get(2) == Set(10) and s.reads.contains(2))
  run missedScopeAbandonedTest =
    init.then(prepare).then(rootA(Set(1, 3))).then(move(1)).then(rootB).then(abandon(2)).then(destroy(9))
      .expect(safety and s.held == Set(2))

  // A device that has not seen Root update A registers a scope under the
  // old Root: the scope is held, wraps only to the old code (and nobody
  // writes into it), and does not block Root update B.
  run staleCreationHeldTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(create(true, 0)).then(move(1)).then(move(2)).then(rootB)
      .expect(safety and s.held == Set(4) and s.recipients.get(4) == Set(9))

  // After recovery the held scope is approved under the current Root with
  // a new data key wrapped to the new code only.
  run heldApprovedAfterRecoveryTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(create(true, 0)).then(move(1)).then(move(2)).then(rootB)
      .then(approve(4)).then(destroy(9))
      .expect(safety and s.recipients.get(4) == Set(10) and s.reads.contains(4) and not(neverDone))

  // A device that saw only the Root before recovery creates a scope after
  // Root update B: held too, never active with the old code's wrap.
  run staleAfterRecoveryTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(rootB).then(create(true, 0))
      .expect(safety and s.held == Set(4))

  // Approvals wait while a recovery is in progress.
  run approveWaitsTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(create(true, 0)).then(approve(4)).fail()

  // A scope whose Grant was carried from the Root before recovery adds a
  // reader after Root update B: the new data key wraps to the new code
  // only, although the Grant's Root still lists the old one.
  run rekeyAfterRemovalTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(rootB).then(destroy(9)).then(rekey(1))
      .expect(safety and s.recipients.get(1) == Set(10))

  // An Authority that last saw the Root before recovery comes back after
  // Root update B: its keys-head would seal to the removed code, so verifiers
  // refuse it.
  run staleAuthorityRekeyRefusedTest =
    init.then(prepare).then(rootA(Set(1, 2, 3))).then(move(1)).then(move(2)).then(rootB).then(staleRekey(1, 0)).fail()
}
