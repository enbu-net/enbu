// Retention across Authority terms (spec/next/README.md, Storage contract).
// The trust and data models stay separate; this one joins only what GC
// depends on from both: terms and handovers, deletion plans carried in
// Anchors, the roots that physically hold blobs, an old Authority that
// keeps deleting before it learns of a handover, and equivocation.
//
// No step relies on storage showing a record to every client at once:
// an Authority runs a plan as soon as its Anchor is published, without
// probing for a newer term, because every Anchor's Snapshot root holds its
// own blobs and a plan only names roots the planning Anchor no longer
// needs, so an old Authority that has not seen a handover cannot delete
// what the new term's Snapshot or pending Commits need.
//
// Storage holds roots. A Commit root holds the blob of its own value; a
// Snapshot root holds every blob of its Snapshot (OCI: manifest
// references; S3: its own copies). A blob is readable while some live
// root holds it. Only the Authority's Snapshot root shares blobs.
//
// Coverage and deletion plans sit in roots of their own (c-… and d-…
// tags), not in the Anchor's root, which is kept forever. Anchor x's
// Coverage pack is blob COVERAGE + x, held by its Coverage root
// COVERAGE_ROOTS + x; its plan pack is blob PLAN + x, held by its plan root
// PLAN_ROOTS + x. A term's first Anchor writes a carry root
// (CARRY_ROOTS + x) that references the old term's Coverage packs back to
// its horizon, so the old Authority can delete its own Coverage roots.
module next_gc {
  type Anchor = {
    term: int, seq: int, prev: int, snapshot: Set[int], root: int,
    coverage: Set[int], plan: Set[int],
    // The oldest Anchor of this chain whose Coverage is still kept.
    horizon: int,
  }
  type Commit = { anchor: int, replaces: Set[int] }
  type Authority = { cur: int, term: int, done: Set[int] }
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
  pure val COVERAGE_ROOTS = 200
  pure val PLAN_ROOTS = 300
  pure val CARRY_ROOTS = 400
  pure val COVERAGE = 500
  pure val PLAN = 600

  var s: State

  action init = s' = {
    anchors: Map(0 -> { term: 1, seq: 0, prev: -1, snapshot: Set(0), root: SNAPSHOT_ROOTS,
                        coverage: Set(), plan: Set(), horizon: 0 }),
    commits: Map(0 -> { anchor: 0, replaces: Set() }),
    holds: Map(0 -> Set(0), SNAPSHOT_ROOTS -> Set(0),
               COVERAGE_ROOTS -> Set(COVERAGE), PLAN_ROOTS -> Set(PLAN)),
    live: Set(0, SNAPSHOT_ROOTS, COVERAGE_ROOTS, PLAN_ROOTS),
    auth: Map(1 -> { cur: 0, term: 1, done: Set() }, 2 -> { cur: -1, term: 0, done: Set() }),
    backup: Map(1 -> 0, 2 -> -1),
    halted: Set(),
    term: 1,
    appointed: Map(1 -> 1),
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
  // The Anchors from h to x on x's chain (h inclusive): the ones whose
  // Coverage x still keeps when its horizon is h.
  pure def kept(st: State, h: int, x: int): Set[int] =
    ancestors(st, x).filter(y => ancestors(st, y).contains(h))
  // The first Anchor of x's term on x's chain.
  pure def firstOfTerm(st: State, x: int): int =
    ancestors(st, x).fold(x, (f, y) => if (anchor(st, y).term == anchor(st, x).term and anchor(st, y).seq == 0) y else f)
  // Anchor id's own Coverage and plan roots, published with it.
  pure def withOwnRoots(st: State, id: int): State =
    st.with("holds", st.holds.put(COVERAGE_ROOTS + id, Set(COVERAGE + id)).put(PLAN_ROOTS + id, Set(PLAN + id)))
      .with("live", st.live.union(Set(COVERAGE_ROOTS + id, PLAN_ROOTS + id)))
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
  //
  // The cut may move the horizon up to the Anchor it continues from. The
  // plan then adds the Coverage roots of this term's Anchors the horizon
  // passed, the carry root once the horizon leaves the old term, and the
  // plan root of the Anchor it continues from (this plan repeats what is
  // left of it).
  action cut(a: int): bool = cutMoving(a, false)
  action cutMoving(a: int, advance: bool): bool = all {
    s.nextAnchor < MAX_ANCHOR, s.nextRoot < MAX_ROOT,
    val me = s.auth.get(a)
    val x = anchor(s, me.cur)
    val cov = s.commits.keys().filter(c => s.commits.get(c).anchor == me.cur and s.live.contains(c))
    val snap = x.snapshot.union(cov).exclude(cov.map(c => s.commits.get(c).replaces).flatten())
    val root = SNAPSHOT_ROOTS + s.nextRoot
    val h = if (advance) me.cur else x.horizon
    val passed = kept(s, x.horizon, me.cur).exclude(kept(s, h, me.cur))
    val first = firstOfTerm(s, me.cur)
    val leaves = anchor(s, x.horizon).term < x.term and anchor(s, h).term == x.term
    // Leaving the old term also plans the old term's own Coverage roots of
    // the Anchors the carry root kept (an old Authority that stopped never
    // plans them itself).
    val carry = if (leaves) Set(CARRY_ROOTS + first).union(
                  (if (s.holds.keys().contains(CARRY_ROOTS + first)) s.holds.get(CARRY_ROOTS + first) else Set())
                    .map(b => COVERAGE_ROOTS + b - COVERAGE)) else Set()
    val plan = x.plan.exclude(me.done).union(Set(x.root)).union(x.snapshot.union(cov).exclude(snap))
                .union(passed.filter(y => anchor(s, y).term == x.term).map(y => COVERAGE_ROOTS + y))
                .union(carry).union(Set(PLAN_ROOTS + me.cur))
    all {
      me.cur >= 0, me.term == s.term or me.term == x.term,
      snap.forall(b => present(s, b)),
      val id = s.nextAnchor
      s' = withOwnRoots(s, id).with("anchors", s.anchors.put(id, { term: x.term, seq: x.seq + 1, prev: me.cur, snapshot: snap,
                    root: root, coverage: cov, plan: plan, horizon: h }))
            .with("holds", withOwnRoots(s, id).holds.put(root, snap)).with("live", withOwnRoots(s, id).live.union(Set(root)))
            .with("auth", s.auth.set(a, { ...me, cur: id }))
            .with("nextAnchor", id + 1).with("nextRoot", s.nextRoot + 1),
    }
  }

  // The Authority deletes one root of its current Anchor's plan as soon
  // as that Anchor is published, with no probe: also an old Authority that
  // has not seen a newer term's Grant yet (a Root that ended its Grant
  // included). It stops once it learns of the newer term; a halted one
  // stops.
  action execute(a: int, r: int): bool = all {
    not(s.halted.contains(a)), s.auth.get(a).cur >= 0,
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
    s' = s.with("auth", s.auth.set(b, { cur: -1, term: s.term + 1, done: Set() }))
          .with("term", s.term + 1).with("appointed", s.appointed.put(s.term + 1, b)),
  }
  // Only the Authority the Grant names may start the term; an old
  // Authority that merely learned of the Grant may not.
  pure def waiting(st: State, b: int): bool =
    st.appointed.get(st.term) == b and st.auth.get(b).term == st.term and st.auth.get(b).cur < 0 and newestOf(st, st.term) < 0

  // Normal handover: the new Authority continues from the newest Anchor of
  // the old term it finds and inherits its plan. Its first Anchor writes a
  // Snapshot root of its own, so whatever the old Authority still deletes
  // from later plans cannot touch it. Finding an older Anchor than the
  // newest (storage not showing the newest yet) only leaves the old
  // Authority's later plans to the old Authority.
  action handover(b: int): bool = handoverFrom(b, newestBelow(s, s.term))
  // Discovery may show an older Anchor of that term than the newest.
  action handoverFrom(b: int, base: int): bool = all {
    s.nextAnchor < MAX_ANCHOR, s.nextRoot < MAX_ROOT, waiting(s, b),
    base >= 0, newestBelow(s, s.term) >= 0, anchor(s, base).term == anchor(s, newestBelow(s, s.term)).term,
    val x = anchor(s, base)
    val root = SNAPSHOT_ROOTS + s.nextRoot
    val id = s.nextAnchor
    // A plan root already gone means the old Authority moved on to a later
    // plan that repeats it; that work stays with the old Authority.
    // Inheriting it also plans its root: this plan repeats it.
    val inherited = if (present(s, PLAN + base)) x.plan.union(Set(PLAN_ROOTS + base)) else Set()
    // The new carry root holds what the base term's carry root kept back
    // to the horizon, so that one is planned too.
    val oldCarry = CARRY_ROOTS + firstOfTerm(s, base)
    val superseded = if (s.holds.keys().contains(oldCarry)) Set(oldCarry) else Set()
    val st = withOwnRoots(s, id)
    all {
      x.snapshot.forall(b2 => present(s, b2)),
      kept(s, x.horizon, base).forall(y => present(s, COVERAGE + y)),
      s' = st.with("anchors", s.anchors.put(id, { term: s.term, seq: 0, prev: base, snapshot: x.snapshot,
                    root: root, coverage: Set(), plan: inherited.union(Set(x.root)).union(superseded), horizon: x.horizon }))
            .with("holds", st.holds.put(root, x.snapshot)
                    .put(CARRY_ROOTS + id, kept(s, x.horizon, base).map(y => COVERAGE + y)))
            .with("live", st.live.union(Set(root, CARRY_ROOTS + id)))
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
      s' = withOwnRoots(s, id).with("anchors", s.anchors.put(id, { term: s.term, seq: 0, prev: -1, snapshot: x.snapshot,
                    root: root, coverage: Set(), plan: Set(), horizon: id }))
            .with("holds", withOwnRoots(s, id).holds.put(root, x.snapshot))
            .with("live", withOwnRoots(s, id).live.union(Set(root)))
            .with("auth", s.auth.setBy(b, m => { ...m, cur: id }))
            .with("nextAnchor", id + 1).with("nextRoot", s.nextRoot + 1),
    }
  }

  // An old Authority learns of the newer term and stops.
  action learn(a: int): bool = all {
    s.auth.get(a).term < s.term, s.auth.get(a).cur >= 0,
    s' = s.with("auth", s.auth.set(a, { cur: -1, term: s.term, done: Set() })),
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
    nondet advance = Bool.oneOf()
    any {
      idle, write(k, replaces), cutMoving(a, advance), execute(a, r), appoint(a), handover(a), handoverFrom(a, k), emergency(a), learn(a),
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
  // Every Coverage pack the current Anchor keeps (its chain back to its
  // horizon) is readable, from the Anchor's own Coverage root or, for the
  // old term's Anchors, from the carry root of the term's first Anchor.
  // Unlike `retained`, this holds only without an equivocation: a restored
  // backup that cuts again and moves its horizon deletes Coverage roots
  // the other branch still keeps (coverageForkTest). That costs Coverage
  // only, never a value, and a device that reads such a branch finds a
  // Coverage root missing at or after its horizon, a storage fault, while
  // the Authority's scan halts the term (README, Discovery).
  val coverageKept = current(s) < 0 or doubleIssued(s) or
    kept(s, anchor(s, current(s)).horizon, current(s)).forall(y => present(s, COVERAGE + y))
  val safety = retained and coverageKept

  // Probes (each must be violated): an old Authority deleting after a
  // handover, a deletion plan crossing terms, an emergency term, a skipped
  // term, and an actual equivocation.
  val noStaleDelete = not(s.staleDeleted)
  val noInheritedPlan = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and anchor(s, x).term > 1 and anchor(s, x).plan != Set()))
  val noSkippedTerm = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and anchor(s, x).prev >= 0 and
    anchor(s, anchor(s, x).prev).term < anchor(s, x).term - 1))
  val noEmergency = not(s.anchors.keys().exists(x => anchor(s, x).prev == -1 and anchor(s, x).term > 1))
  val noDoubleIssue = not(doubleIssued(s))
  // Coverage is reclaimed: some Coverage pack is gone from storage (the
  // horizon passed it), and a carry root is deleted once the new term's
  // horizon left the old term. A handover finds the base's plan root gone.
  val noCoverageReclaimed = s.anchors.keys().forall(x => present(s, COVERAGE + x))
  val noCarryReclaimed = s.anchors.keys().forall(x => not(s.holds.keys().contains(CARRY_ROOTS + x)) or s.live.contains(CARRY_ROOTS + x))
  val noPlanRootGoneAtHandover = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and anchor(s, x).prev >= 0 and
    anchor(s, x).term > 1 and anchor(s, x).plan == Set(anchor(s, anchor(s, x).prev).root) and anchor(s, anchor(s, x).prev).plan != Set()))
  // A handover continues from an Anchor older than the old term's newest
  // (discovery showed the new Authority an older one, or the old
  // Authority kept cutting after it).
  val noStaleBase = not(s.anchors.keys().exists(x => anchor(s, x).seq == 0 and anchor(s, x).prev >= 0 and
    s.anchors.keys().exists(y => anchor(s, y).term == anchor(s, anchor(s, x).prev).term and
      anchor(s, y).seq > anchor(s, anchor(s, x).prev).seq)))

  // ---- Examples ----

  // A cut schedules the previous Snapshot root and the replaced Commit;
  // deleting both keeps the head readable.
  run cutAndDeleteTest =
    init.then(write(0, Set(0))).then(cut(1))
      .expect(anchor(s, 1).plan == Set(SNAPSHOT_ROOTS, 0, PLAN_ROOTS) and anchor(s, 1).snapshot == Set(1))
      .then(execute(1, SNAPSHOT_ROOTS)).then(execute(1, 0)).expect(retained)

  // A Commit root the Snapshot held is planned once a later cut replaces
  // it, so storage does not keep every replaced value.
  run replacedSnapshotCommitDeletedTest =
    init.then(write(0, Set())).then(cut(1)).expect(anchor(s, 1).snapshot == Set(0, 1))
      .then(write(1, Set(1))).then(cut(1))
      .expect(anchor(s, 2).snapshot == Set(0, 3) and anchor(s, 2).plan.contains(1))
      .then(execute(1, 1)).then(execute(1, anchor(s, 1).root))
      .expect(retained and not(present(s, 1)) and present(s, 3))

  // A handover inherits the unfinished plan; the old Authority, not yet
  // aware, keeps deleting, and nothing the new term needs goes.
  run handoverInheritsPlanTest =
    init.then(write(0, Set(0))).then(cut(1)).then(appoint(2)).then(handover(2))
      .expect(anchor(s, 2).plan.contains(0))
      .then(execute(1, 0)).then(execute(2, SNAPSHOT_ROOTS)).expect(retained)

  // The old Authority, not aware of the Grant yet, cuts; the base the new
  // Authority then reads includes that cut.
  run baseReadAfterGrantTest =
    init.then(appoint(2)).then(write(0, Set())).then(cut(1))
      .then(handover(2)).expect(anchor(s, 2).prev == 1 and retained)
  // Learning of the Grant does not let the old Authority start the term.
  run onlyGranteeHandoverTest = init.then(appoint(2)).then(learn(1)).then(handover(1)).fail()
  run onlyGranteeEmergencyTest = init.then(appoint(2)).then(learn(1)).then(emergency(1)).fail()
  run granteeStartsAfterLearnTest =
    init.then(appoint(2)).then(learn(1)).then(handover(2)).expect(s.auth.get(2).cur >= 0 and retained)

  // An old Authority that keeps cutting after a handover it has not seen
  // deletes from its own plans; the new term's own Snapshot root keeps
  // what it needs.
  run staleBranchDeletesSafelyTest =
    init.then(write(0, Set(0))).then(cut(1)).then(appoint(2)).then(handover(2))
      .then(write(1, Set(1))).then(cut(1))
      .then(execute(1, 1)).then(execute(1, anchor(s, 1).root)).then(execute(1, 0)).then(execute(1, SNAPSHOT_ROOTS))
      .expect(retained and not(noStaleDelete) and not(noStaleBase))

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
  // plan.
  run skippedTermTest =
    init.then(write(0, Set(0))).then(cut(1))
      .then(appoint(2)).then(appoint(1)).then(handover(2)).fail()
  run skippedTermHandoverTest =
    init.then(write(0, Set(0))).then(cut(1))
      .then(appoint(2)).then(appoint(1)).then(handover(1))
      .expect(retained and anchor(s, 2).term == 3 and anchor(s, 2).prev == 1 and anchor(s, 2).plan.contains(0))

  run emergencyAfterChainOfReplacementsTest =
    init.then(write(0, Set(0))).then(cut(1))
      .then(write(1, Set(1))).then(cut(1))
      .then(write(2, Set(3))).then(cut(1))
      .then(appoint(2)).then(emergency(2))
      .then(execute(1, 1)).then(execute(1, 3)).then(execute(1, 102)).expect(retained)

  run emergencyOwnsSnapshotTest =
    init.then(write(0, Set(0))).then(cut(1)).then(appoint(2)).then(emergency(2))
      .then(execute(1, 0)).then(execute(1, SNAPSHOT_ROOTS)).expect(retained)

  // With two earlier terms that both issued, the newest of the newer one
  // is inherited, whatever order the terms are visited in.
  run newestEarlierTermTest =
    init.then(appoint(2)).then(handover(2)).then(write(1, Set(0))).then(cut(2)).then(appoint(1))
      .expect(newestBelow(s, 3) == newestOf(s, 2) and anchor(s, newestBelow(s, 3)).term == 2)


  // Discovery shows the new Authority an older Anchor than the newest; the
  // old Authority runs the newer plan, which deletes the root the base
  // used, and the new term keeps what it needs.
  run handoverFromOlderAnchorTest =
    init.then(write(0, Set(0))).then(cut(1)).then(write(1, Set(1))).then(cut(1)).then(appoint(2))
      .then(handoverFrom(2, 1)).expect(anchor(s, 3).prev == 1)
      .then(execute(1, 1)).then(execute(1, anchor(s, 1).root)).expect(retained)

  // Moving the horizon plans the Coverage roots it passed; deleting them
  // leaves no Coverage the current Anchor keeps missing, and the Anchor
  // roots (forever) never held them.
  run coverageReclaimedTest =
    init.then(write(0, Set(0))).then(cut(1)).then(cutMoving(1, true)).then(cutMoving(1, true))
      .expect(anchor(s, 3).horizon == 2 and anchor(s, 3).plan.contains(COVERAGE_ROOTS + 1)
              and anchor(s, 2).plan.contains(COVERAGE_ROOTS))
      .then(execute(1, COVERAGE_ROOTS + 1)).then(execute(1, COVERAGE_ROOTS))
      .expect(safety and not(noCoverageReclaimed))

  // The old Authority, not aware of the handover, moves its horizon and
  // deletes its Coverage roots; the new term still reads the Coverage it
  // keeps through its carry root.
  run carryKeepsOldCoverageTest =
    init.then(write(0, Set(0))).then(cut(1)).then(appoint(2)).then(handover(2))
      .expect(anchor(s, 2).horizon == 0 and s.holds.get(CARRY_ROOTS + 2) == Set(COVERAGE, COVERAGE + 1))
      .then(cutMoving(1, true)).then(cutMoving(1, true))
      .then(execute(1, COVERAGE_ROOTS)).then(execute(1, COVERAGE_ROOTS + 1))
      .expect(safety and not(present(s, COVERAGE + 0) and s.live.contains(COVERAGE_ROOTS)))

  // Once the new term's horizon leaves the old term, the carry root is
  // planned and deleted.
  run carryDeletedTest =
    init.then(cut(1)).then(appoint(2)).then(handover(2)).then(cutMoving(2, true))
      .expect(anchor(s, 3).horizon == 2 and anchor(s, 3).plan.contains(CARRY_ROOTS + 2))
      .then(execute(2, CARRY_ROOTS + 2)).expect(safety and not(noCarryReclaimed))

  // The base's plan root is gone (the old Authority moved on to a plan
  // that repeats it): the new term does not inherit it, and the old
  // Authority's later plan still runs.
  run planRootGoneTest =
    init.then(write(0, Set(0))).then(cut(1)).then(cut(1)).then(appoint(2))
      .then(execute(1, PLAN_ROOTS + 1)).then(handoverFrom(2, 1))
      .expect(anchor(s, 3).plan == Set(anchor(s, 1).root) and not(noPlanRootGoneAtHandover))
      .then(execute(1, 0)).expect(safety)

  // A restored backup cuts again at the same position and moves its
  // horizon; its plan deletes Coverage the first branch keeps. Values stay.
  run coverageForkTest =
    init.then(saveBackup(1)).then(cut(1)).then(restoreBackup(1)).then(cutMoving(1, true))
      .then(cutMoving(1, true)).expect(anchor(s, 3).plan.contains(COVERAGE_ROOTS))
      .then(execute(1, COVERAGE_ROOTS))
      .expect(retained and doubleIssued(s) and not(present(s, COVERAGE)))

  // The old Authority stops right after the handover. The new term plans
  // the base's plan root it inherited, and once its horizon leaves the old
  // term, the old term's own Coverage roots with the carry root: nothing
  // of the old term's Coverage or plans stays behind.
  run oldTermRootsReclaimedTest =
    init.then(write(0, Set(0))).then(cut(1)).then(appoint(2)).then(handover(2)).then(learn(1))
      .expect(anchor(s, 2).plan.contains(PLAN_ROOTS + 1))
      .then(cutMoving(2, true))
      .expect(Set(COVERAGE_ROOTS, COVERAGE_ROOTS + 1, CARRY_ROOTS + 2).subseteq(anchor(s, 3).plan))
      .then(execute(2, COVERAGE_ROOTS)).then(execute(2, COVERAGE_ROOTS + 1)).then(execute(2, CARRY_ROOTS + 2))
      .then(execute(2, PLAN_ROOTS + 1)).then(execute(2, PLAN_ROOTS))
      .expect(safety and not(present(s, COVERAGE)) and not(present(s, COVERAGE + 1)) and not(present(s, PLAN + 1)))

  // Two handovers before the horizon moves: the second carry root holds
  // what the first kept, so the first is planned at the second handover,
  // and the old Coverage roots go once the horizon leaves the old terms.
  run repeatedHandoverCarryTest =
    init.then(write(0, Set(0))).then(cut(1)).then(appoint(2)).then(handover(2))
      .then(appoint(1)).then(handover(1)).then(learn(2))
      .expect(anchor(s, 3).plan.contains(CARRY_ROOTS + 2)
              and s.holds.get(CARRY_ROOTS + 3) == Set(COVERAGE, COVERAGE + 1, COVERAGE + 2))
      .then(cutMoving(1, true))
      .expect(Set(COVERAGE_ROOTS, COVERAGE_ROOTS + 1, COVERAGE_ROOTS + 2, CARRY_ROOTS + 3).subseteq(anchor(s, 4).plan))
      .then(execute(1, CARRY_ROOTS + 2)).then(execute(1, CARRY_ROOTS + 3))
      .then(execute(1, COVERAGE_ROOTS)).then(execute(1, COVERAGE_ROOTS + 1)).then(execute(1, COVERAGE_ROOTS + 2))
      .expect(safety and not(present(s, COVERAGE)) and not(present(s, COVERAGE + 1)) and not(present(s, COVERAGE + 2)))
}
