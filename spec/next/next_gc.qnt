// Retention across Authority terms (spec/next/README.md, Storage contract).
// The trust and data models stay separate; this one joins only what GC
// depends on from both: terms and handovers, deletion plans carried in
// Anchors, the roots that physically hold blobs, an old Authority that
// keeps deleting before it learns of a handover, and equivocation.
//
// Storage holds roots. A Commit root holds the blob of its own value; a
// Snapshot root holds every blob of its Snapshot (OCI: manifest
// references; S3: its own copies). A blob is readable while some live
// root holds it. Only the Authority's Snapshot root shares blobs.
module next_gc {
  type Anchor = {
    term: int, seq: int, prev: int, snapshot: Set[int], root: int,
    coverage: Set[int], plan: Set[int],
  }
  type Commit = { anchor: int, replaces: Set[int] }
  type Authority = { cur: int, term: int, done: Set[int], confirmed: int }
  type State = {
    anchors: int -> Anchor,
    commits: int -> Commit,
    holds: int -> Set[int],
    live: Set[int],
    auth: int -> Authority,
    backup: int -> int,
    halted: Set[int],
    term: int,
    // The Authority each published Grant names, by term.
    appointed: int -> int,
    // Terms whose Grant the current Root no longer carries (a Root update
    // ended that Authority; the scope waits for a Grant of a newer term).
    ended: Set[int],
    // Ghost: an Authority confirmed an Anchor after the Root ended its term.
    endedConfirmed: bool,
    // Ghost: an old Authority deleted after a newer term's Grant was
    // published (from the Grant on, not only once that term's first Anchor
    // exists: the window between them is the one the probe must reach).
    staleDeleted: bool,
    nextAnchor: int,
    nextRoot: int,
  }

  pure val AUTHORITIES = Set(1, 2)
  pure val MAX_ANCHOR = 6
  pure val MAX_ROOT = 14
  pure val EMERGENCY = -1
  pure val DEPTH = 8
  pure val MAX_TERM = 4
  // Snapshot roots are numbered from 100 so they never collide with blobs.
  pure val SNAPSHOT_ROOTS = 100

  var s: State

  action init = s' = {
    anchors: Map(0 -> { term: 1, seq: 0, prev: -1, snapshot: Set(0), root: SNAPSHOT_ROOTS,
                        coverage: Set(), plan: Set() }),
    commits: Map(0 -> { anchor: 0, replaces: Set() }),
    holds: Map(0 -> Set(0), SNAPSHOT_ROOTS -> Set(0)),
    live: Set(0, SNAPSHOT_ROOTS),
    auth: Map(1 -> { cur: 0, term: 1, done: Set(), confirmed: -1 }, 2 -> { cur: -1, term: 0, done: Set(), confirmed: -1 }),
    backup: Map(1 -> 0, 2 -> -1),
    halted: Set(),
    term: 1,
    appointed: Map(1 -> 1),
    ended: Set(),
    endedConfirmed: false,
    staleDeleted: false,
    nextAnchor: 1,
    nextRoot: 1,
  }

  pure def anchor(st: State, x: int): Anchor = st.anchors.get(x)
  pure def present(st: State, b: int): bool = st.live.exists(r => st.holds.get(r).contains(b))
  pure def ancestors(st: State, x: int): Set[int] =
    1.to(DEPTH).fold(Set(x), (acc, _) => acc.union(acc.map(a => anchor(st, a).prev).filter(p => p >= 0)))
  // The newest Anchor of a term that storage shows (discovery by probing).
  // The newest Anchor of the newest term below t that has any: a Grant
  // may have been issued and superseded before its Authority ever issued.
  pure def newestBelow(st: State, t: int): int =
    1.to(MAX_TERM).fold(-1, (m, u) =>
      if (u < t and newestOf(st, u) >= 0 and (m < 0 or u > anchor(st, m).term)) newestOf(st, u) else m)
  pure def newestOf(st: State, t: int): int =
    st.anchors.keys().filter(x => anchor(st, x).term == t).fold(-1, (m, x) =>
      if (m < 0 or anchor(st, x).seq > anchor(st, m).seq) x else m)

  // A writer, possibly offline on an old Anchor, publishes a Commit root
  // whose value replaces versions it saw: the Snapshot or other Commits
  // under the same Anchor.
  pure def visible(st: State, k: int): Set[int] =
    anchor(st, k).snapshot.union(st.commits.keys().filter(c => c > 0 and st.commits.get(c).anchor == k))
  action write(k: int, replaces: Set[int]): bool = all {
    s.nextRoot < SNAPSHOT_ROOTS, s.anchors.keys().contains(k),
    replaces.subseteq(visible(s, k)),
    val c = s.nextRoot
    s' = s.with("commits", s.commits.put(c, { anchor: k, replaces: replaces }))
          .with("holds", s.holds.put(c, Set(c))).with("live", s.live.union(Set(c)))
          .with("nextRoot", c + 1),
  }

  // Cut: the Snapshot takes the Commits made under the current Anchor; its
  // new root holds every blob of it. The plan inherits what is not done
  // yet and adds the previous Snapshot root and every Commit root the
  // previous Snapshot or this Coverage held that the new Snapshot does
  // not. The Anchor is published before any of its plan runs.
  action cut(a: int): bool = all {
    s.nextAnchor < MAX_ANCHOR, s.nextRoot < MAX_ROOT,
    val me = s.auth.get(a)
    val x = anchor(s, me.cur)
    val cov = s.commits.keys().filter(c => s.commits.get(c).anchor == me.cur and s.live.contains(c))
    val snap = x.snapshot.union(cov).exclude(cov.map(c => s.commits.get(c).replaces).flatten())
    val root = SNAPSHOT_ROOTS + s.nextRoot
    val plan = x.plan.exclude(me.done).union(Set(x.root)).union(x.snapshot.union(cov).exclude(snap))
    all {
      me.cur >= 0, me.term == s.term or me.term == x.term,
      snap.forall(b => present(s, b)),
      val id = s.nextAnchor
      s' = s.with("anchors", s.anchors.put(id, { term: x.term, seq: x.seq + 1, prev: me.cur, snapshot: snap,
                    root: root, coverage: cov, plan: plan }))
            .with("holds", s.holds.put(root, snap)).with("live", s.live.union(Set(root)))
            .with("auth", s.auth.set(a, { ...me, cur: id }))
            .with("nextAnchor", id + 1).with("nextRoot", s.nextRoot + 1),
    }
  }

  // After publishing an Anchor, the Authority probes for the next term's
  // Grant. A new Authority publishes its Grant before it reads its base,
  // so if the probe finds none, any later handover's base already
  // includes this Anchor and inherits its plan.
  // The probe also reads the newest Root (`r-{version + 1}` finds none):
  // a Root update that no longer carries this term's Grant ends it, and an
  // ended Authority confirms nothing more. Plans it confirmed before stay
  // valid (the next term inherits them through its base).
  action confirm(a: int): bool = all {
    s.auth.get(a).cur >= 0, s.auth.get(a).confirmed != s.auth.get(a).cur,
    s.term == anchor(s, s.auth.get(a).cur).term,
    not(s.ended.contains(anchor(s, s.auth.get(a).cur).term)),
    s' = s.with("auth", s.auth.setBy(a, m => { ...m, confirmed: m.cur }))
          .with("endedConfirmed", s.endedConfirmed or s.ended.contains(anchor(s, s.auth.get(a).cur).term)),
  }

  // A Root update leaves the current term's Grant out.
  action endTerm = all {
    not(s.ended.contains(s.term)),
    s' = s.with("ended", s.ended.union(Set(s.term))),
  }

  // The Authority deletes one root of its current Anchor's plan once it
  // confirmed that Anchor, even an old Authority that has not seen a
  // newer term since. A halted one stops.
  action execute(a: int, r: int): bool = all {
    not(s.halted.contains(a)), s.auth.get(a).cur >= 0, s.auth.get(a).confirmed == s.auth.get(a).cur,
    anchor(s, s.auth.get(a).cur).plan.contains(r), s.live.contains(r),
    s' = s.with("live", s.live.exclude(Set(r)))
          .with("auth", s.auth.setBy(a, m => { ...m, done: m.done.union(Set(r)) }))
          .with("staleDeleted", s.staleDeleted or s.term > anchor(s, s.auth.get(a).cur).term),
  }

  // Appointment: the Grant of the next term is published first. It names
  // the term and the Authority, not the Anchor it continues from, so an
  // old Authority's probe sees it from here on.
  action appoint(b: int): bool = all {
    s.term < MAX_TERM,
    s' = s.with("auth", s.auth.set(b, { cur: -1, term: s.term + 1, done: Set(), confirmed: -1 }))
          .with("term", s.term + 1).with("appointed", s.appointed.put(s.term + 1, b)),
  }
  // Only the Authority the Grant names may start the term; an old
  // Authority that merely learned of the Grant may not.
  pure def waiting(st: State, b: int): bool =
    st.appointed.get(st.term) == b and st.auth.get(b).term == st.term and st.auth.get(b).cur < 0 and newestOf(st, st.term) < 0

  // Normal handover: afterwards the new Authority reads the newest Anchor
  // of the old term that storage shows, continues from it with its first
  // Anchor and inherits its plan.
  action handover(b: int): bool = all {
    s.nextAnchor < MAX_ANCHOR, s.nextRoot < MAX_ROOT, waiting(s, b),
    val base = newestBelow(s, s.term)
    val x = anchor(s, base)
    val root = SNAPSHOT_ROOTS + s.nextRoot
    all {
      x.snapshot.forall(b2 => present(s, b2)),
      val id = s.nextAnchor
      s' = s.with("anchors", s.anchors.put(id, { term: s.term, seq: 0, prev: base, snapshot: x.snapshot,
                    root: root, coverage: Set(), plan: x.plan.union(Set(x.root)) }))
            .with("holds", s.holds.put(root, x.snapshot)).with("live", s.live.union(Set(root)))
            .with("auth", s.auth.setBy(b, m => { ...m, cur: id }))
            .with("nextAnchor", id + 1).with("nextRoot", s.nextRoot + 1),
    }
  }

  // Emergency: the old plan is not trusted. The new Authority copies the
  // current values (the newest Anchor it can read) into a Snapshot root
  // its term owns, and starts with an empty plan.
  action emergency(b: int): bool = all {
    s.nextAnchor < MAX_ANCHOR, s.nextRoot < MAX_ROOT, waiting(s, b),
    val x = anchor(s, newestBelow(s, s.term))
    val root = SNAPSHOT_ROOTS + s.nextRoot
    all {
      x.snapshot.forall(b2 => present(s, b2)),
      val id = s.nextAnchor
      s' = s.with("anchors", s.anchors.put(id, { term: s.term, seq: 0, prev: -1, snapshot: x.snapshot,
                    root: root, coverage: Set(), plan: Set() }))
            .with("holds", s.holds.put(root, x.snapshot)).with("live", s.live.union(Set(root)))
            .with("auth", s.auth.setBy(b, m => { ...m, cur: id }))
            .with("nextAnchor", id + 1).with("nextRoot", s.nextRoot + 1),
    }
  }

  // An old Authority learns of the newer term and stops.
  action learn(a: int): bool = all {
    s.auth.get(a).term < s.term, s.auth.get(a).cur >= 0,
    s' = s.with("auth", s.auth.set(a, { cur: -1, term: s.term, done: Set(), confirmed: -1 })),
  }

  // A restored backup makes the Authority cut again from an older Anchor.
  action saveBackup(a: int): bool = all { s' = s.with("backup", s.backup.set(a, s.auth.get(a).cur)) }
  action restoreBackup(a: int): bool = all {
    s.backup.get(a) >= 0, s.backup.get(a) != s.auth.get(a).cur,
    s.auth.get(a).term == anchor(s, s.backup.get(a)).term,
    s' = s.with("auth", s.auth.setBy(a, m => { ...m, cur: s.backup.get(a) })),
  }
  // Seeing two Anchors at one position halts its deletions.
  action detect(a: int): bool = all {
    not(s.halted.contains(a)),
    s.anchors.keys().exists(x => s.anchors.keys().exists(y =>
      x != y and anchor(s, x).term == anchor(s, y).term and anchor(s, x).seq == anchor(s, y).seq)),
    s' = s.with("halted", s.halted.union(Set(a))),
  }

  action idle = s' = s

  action step = {
    nondet a = AUTHORITIES.oneOf()
    nondet k = s.anchors.keys().oneOf()
    nondet r = s.live.oneOf()
    nondet replaces = Set(Set(), anchor(s, k).snapshot, visible(s, k)).oneOf()
    any {
      idle, write(k, replaces), cut(a), confirm(a), execute(a, r), appoint(a), handover(a), emergency(a), learn(a),
      endTerm,
      saveBackup(a), restoreBackup(a), detect(a),
    }
  }

  // ---- Properties ----

  // The newest Anchor of the current term, or of the previous one while
  // the new Authority has not issued yet.
  pure def current(st: State): int =
    if (newestOf(st, st.term) >= 0) newestOf(st, st.term) else newestBelow(st, st.term)
  // Commits the current state still needs: every Commit the current
  // chain has not covered (late ones, and those an abandoned branch
  // covered), unless a Commit still stored replaced it, directly or
  // through Commits since deleted (an emergency term starts a new chain,
  // so only replacement shows that an old value is superseded).
  pure def replacedFrom(st: State, rs: Set[int]): Set[int] =
    1.to(DEPTH).fold(rs.map(r => st.commits.get(r).replaces).flatten(), (acc, _) =>
      acc.union(acc.filter(c => st.commits.keys().contains(c)).map(c => st.commits.get(c).replaces).flatten()))
  pure def pending(st: State): Set[int] = {
    val chain = ancestors(st, current(st))
    val onChain = chain.map(x => anchor(st, x).coverage).flatten()
    val replacedLive = replacedFrom(st, st.commits.keys().filter(r => st.live.contains(r)))
    st.commits.keys().filter(c => c > 0 and not(onChain.contains(c)) and not(replacedLive.contains(c)))
  }

  val keptAll = current(s) < 0 or and {
    anchor(s, current(s)).snapshot.forall(b => present(s, b)),
    pending(s).forall(c => present(s, c)),
  }

  // Two Anchors at one position actually exist (a restored backup alone,
  // before it signs again, does not count).
  pure def doubleIssued(st: State): bool =
    st.anchors.keys().exists(x => st.anchors.keys().exists(y =>
      x != y and anchor(st, x).term == anchor(st, y).term and anchor(st, x).seq == anchor(st, y).seq))
  // The current state never loses a blob, with or without an
  // equivocation: every blob of the current Anchor's Snapshot and every
  // Commit still pending is readable. Equivocation is handled apart: a
  // device that sees two Anchors at one position halts its deletions
  // (`detect`), and the probe `noDoubleIssue` makes sure the simulation
  // reaches such states, so they are checked rather than exempted.
  val retained = keptAll
  // An Authority whose Grant the Root ended confirms nothing more.
  val endedSilent = not(s.endedConfirmed)
  val safety = retained and endedSilent

  // Probes (each must be violated): an old Authority deleting after a
  // handover, a deletion plan crossing terms, an emergency term, a skipped
  // term, and an actual equivocation.
  val noStaleDelete = not(s.staleDeleted)
  val noInheritedPlan = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and anchor(s, x).term > 1 and anchor(s, x).plan != Set()))
  val noSkippedTerm = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and anchor(s, x).prev >= 0 and
    anchor(s, anchor(s, x).prev).term < anchor(s, x).term - 1))
  val noEmergency = not(s.anchors.keys().exists(x => anchor(s, x).prev == -1 and anchor(s, x).term > 1))
  val noDoubleIssue = not(doubleIssued(s))
  // A later term starts after the Root ended the one before.
  val noEndedHandover = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and s.ended.contains(anchor(s, x).term - 1)))

  // ---- Examples ----

  // A cut schedules the previous Snapshot root and the replaced Commit;
  // deleting both keeps the head readable.
  run cutAndDeleteTest =
    init.then(write(0, Set(0))).then(cut(1))
      .expect(anchor(s, 1).plan == Set(SNAPSHOT_ROOTS, 0) and anchor(s, 1).snapshot == Set(1))
      .then(confirm(1)).then(execute(1, SNAPSHOT_ROOTS)).then(execute(1, 0)).expect(retained)

  // A Commit root the Snapshot held is planned once a later cut replaces
  // it, so storage does not keep every replaced value.
  run replacedSnapshotCommitDeletedTest =
    init.then(write(0, Set())).then(cut(1)).expect(anchor(s, 1).snapshot == Set(0, 1))
      .then(write(1, Set(1))).then(cut(1))
      .expect(anchor(s, 2).snapshot == Set(0, 3) and anchor(s, 2).plan.contains(1))
      .then(confirm(1)).then(execute(1, 1)).then(execute(1, anchor(s, 1).root))
      .expect(retained and not(present(s, 1)) and present(s, 3))

  // A handover inherits the unfinished plan; the old Authority, not yet
  // aware, keeps deleting, and nothing the new term needs goes.
  run handoverInheritsPlanTest =
    init.then(write(0, Set(0))).then(cut(1)).then(confirm(1)).then(appoint(2)).then(handover(2))
      .expect(anchor(s, 2).plan.contains(0))
      .then(execute(1, 0)).then(confirm(2)).then(execute(2, SNAPSHOT_ROOTS)).expect(retained)

  // The Grant is out before the new Authority reads its base. The old
  // Authority, not aware yet, cuts and cannot confirm; the base the new
  // Authority then reads includes that cut.
  run baseReadAfterGrantTest =
    init.then(appoint(2)).then(write(0, Set())).then(cut(1))
      .then(handover(2)).expect(anchor(s, 2).prev == 1 and retained)
  // Learning of the Grant does not let the old Authority start the term.
  run onlyGranteeHandoverTest = init.then(appoint(2)).then(learn(1)).then(handover(1)).fail()
  run onlyGranteeEmergencyTest = init.then(appoint(2)).then(learn(1)).then(emergency(1)).fail()
  run granteeStartsAfterLearnTest =
    init.then(appoint(2)).then(learn(1)).then(handover(2)).expect(s.auth.get(2).cur >= 0 and retained)
  run noConfirmAfterGrantTest =
    init.then(appoint(2)).then(write(0, Set())).then(cut(1)).then(confirm(1)).fail()

  // An old Authority that keeps cutting after a handover it has not seen
  // cannot confirm its new Anchors, so it never deletes what only its
  // own branch covered.
  run staleBranchCannotDeleteTest =
    init.then(appoint(2)).then(handover(2)).then(write(0, Set())).then(cut(1)).then(write(2, Set(2))).then(cut(1))
      .expect(anchor(s, 3).plan.contains(2)).then(confirm(1)).fail()

  // A writer offline on Anchor 0 publishes after the cut: its Commit stays
  // pending and is never in a plan.
  run lateCommitKeptTest =
    init.then(cut(1)).then(write(0, Set())).then(cut(1))
      .expect(retained and pending(s).contains(2) and anchor(s, 2).plan.forall(r => r != 2))

  // Emergency: the old Authority keeps deleting its plan; the new term
  // holds its own Snapshot root.
  // An emergency term drops the old chain's Coverage; a value that a
  // later Commit replaced through a deleted Commit is not pending.
  // Term 2's Authority never issues before term 3 is granted: the new
  // Authority continues from the newest Anchor of term 1 and inherits its
  // confirmed plan.
  run skippedTermTest =
    init.then(write(0, Set(0))).then(cut(1)).then(confirm(1))
      .then(appoint(2)).then(appoint(1)).then(handover(2)).fail()
  run skippedTermHandoverTest =
    init.then(write(0, Set(0))).then(cut(1)).then(confirm(1))
      .then(appoint(2)).then(appoint(1)).then(handover(1))
      .expect(retained and anchor(s, 2).term == 3 and anchor(s, 2).prev == 1 and anchor(s, 2).plan.contains(0))

  run emergencyAfterChainOfReplacementsTest =
    init.then(write(0, Set(0))).then(cut(1))
      .then(write(1, Set(1))).then(cut(1))
      .then(write(2, Set(3))).then(cut(1)).then(confirm(1))
      .then(appoint(2)).then(emergency(2))
      .then(execute(1, 1)).then(execute(1, 3)).then(execute(1, 102)).expect(retained)

  run emergencyOwnsSnapshotTest =
    init.then(write(0, Set(0))).then(cut(1)).then(confirm(1)).then(appoint(2)).then(emergency(2))
      .then(execute(1, 0)).then(execute(1, SNAPSHOT_ROOTS)).expect(retained)

  // With two earlier terms that both issued, the newest of the newer one
  // is inherited, whatever order the terms are visited in.
  run newestEarlierTermTest =
    init.then(appoint(2)).then(handover(2)).then(write(1, Set(0))).then(cut(2)).then(appoint(1))
      .expect(newestBelow(s, 3) == newestOf(s, 2) and anchor(s, newestBelow(s, 3)).term == 2)

  // The Root ends the Authority's Grant: it confirms no further Anchor
  // and so deletes nothing of it; what it confirmed before still runs,
  // and the next term inherits the rest.
  run endedConfirmsNothingTest =
    init.then(write(0, Set(0))).then(cut(1)).then(confirm(1)).then(endTerm)
      .then(write(1, Set(1))).then(cut(1)).then(confirm(1)).fail()
  run endedKeepsConfirmedPlanTest =
    init.then(write(0, Set(0))).then(cut(1)).then(confirm(1)).then(endTerm)
      .then(execute(1, 0)).then(appoint(2)).then(handover(2))
      .expect(retained and anchor(s, 2).plan.contains(SNAPSHOT_ROOTS) and not(noEndedHandover))
}
