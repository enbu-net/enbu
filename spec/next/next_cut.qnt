// Data plane of the next protocol (spec/next/README.md) for one scope and
// one artifact. Each device has its own view: a pinned Anchor and the
// Commits it applied under that Anchor. Storage has no compare-and-swap:
// a Commit made under an older Anchor can be published after a cut, and
// every device observes the Inbox at its own pace.
//
// Version IDs are Commit IDs. Version 0 is the genesis value. Device 1 is
// the scope Authority and also a writer.
module next_cut {
  type Commit = { author: int, anchor: int, observed: Set[int], origin: int }
  type Anchor = { snapshot: Set[int], coverage: Set[int], writers: Set[int] }
  type State = {
    anchors: List[Anchor],
    commits: int -> Commit,
    outbox: int -> Set[int],
    inbox: Set[int],
    deleted: Set[int],
    pin: int -> int,
    applied: int -> Set[int],
    next: int,
  }

  pure val DEVICES = Set(1, 2, 3)
  pure val AUTHORITY = 1
  pure val MAX_ID = 7
  pure val NONE = -1

  var s: State

  action init = s' = {
    anchors: [{ snapshot: Set(0), coverage: Set(), writers: DEVICES }],
    commits: Map(0 -> { author: AUTHORITY, anchor: 0, observed: Set(), origin: NONE }),
    outbox: DEVICES.mapBy(_ => Set()),
    inbox: Set(),
    deleted: Set(),
    pin: DEVICES.mapBy(_ => 0),
    applied: DEVICES.mapBy(_ => Set()),
    next: 1,
  }

  pure def latest(st: State): int = st.anchors.length() - 1
  pure def anchorAt(st: State, k: int): Anchor = st.anchors[k]
  pure def retired(st: State, cs: Set[int]): Set[int] = cs.map(c => st.commits.get(c).observed).flatten()
  pure def known(st: State, d: int): Set[int] = anchorAt(st, st.pin.get(d)).snapshot.union(st.applied.get(d))
  pure def live(st: State, d: int): Set[int] = known(st, d).exclude(retired(st, st.applied.get(d)))
  pure def writers(st: State, d: int): Set[int] = anchorAt(st, st.pin.get(d)).writers
  // A Commit made under Anchor k can only be covered by Anchor k + 1.
  pure def covered(st: State, c: int): bool = {
    val k = st.commits.get(c).anchor + 1
    k <= latest(st) and anchorAt(st, k).coverage.contains(c)
  }
  pure def coveredImport(st: State, c: int): bool =
    st.commits.keys().exists(i => st.commits.get(i).origin == c and covered(st, i))
  pure def late(st: State, d: int, c: int): bool =
    st.commits.get(c).anchor < st.pin.get(d) and not(covered(st, c))

  // Edits apply locally at once and wait in the durable outbox.
  action edit(d: int): bool = all {
    s.next <= MAX_ID,
    writers(s, d).contains(d),
    val c = s.next
    s' = s.with("commits", s.commits.put(c, { author: d, anchor: s.pin.get(d), observed: live(s, d), origin: NONE }))
          .with("outbox", s.outbox.setBy(d, o => o.union(Set(c))))
          .with("applied", s.applied.setBy(d, a => a.union(Set(c))))
          .with("next", c + 1),
  }

  action publish(d: int, c: int): bool = all {
    s.outbox.get(d).contains(c),
    s' = s.with("inbox", s.inbox.union(Set(c))).with("outbox", s.outbox.setBy(d, o => o.exclude(Set(c)))),
  }

  // A device applies a Commit only under the Anchor it was made for, once
  // its author was a writer there and its observed versions are known.
  action deliver(d: int, c: int): bool = all { s.commits.keys().contains(c), deliverKnown(d, c) }
  action deliverKnown(d: int, c: int): bool = {
    val x = s.commits.get(c)
    all {
      s.inbox.contains(c), not(s.deleted.contains(c)), not(s.applied.get(d).contains(c)),
      x.anchor == s.pin.get(d), writers(s, d).contains(x.author),
      x.observed.subseteq(known(s, d)),
      s' = s.with("applied", s.applied.setBy(d, a => a.union(Set(c)))),
    }
  }

  // Devices move to any newer Anchor they happen to observe.
  action advance(d: int, k: int): bool = all {
    s.pin.get(d) < k, k <= latest(s),
    s' = s.with("pin", s.pin.set(d, k)).with("applied", s.applied.set(d, Set())),
  }

  // The Authority cuts from its own view: the Snapshot is its live set and
  // the Coverage the exact Commits it applied. It may also revoke writers.
  action cut(revoked: Set[int]): bool = all {
    s.pin.get(AUTHORITY) == latest(s),
    s.outbox.get(AUTHORITY) == Set(),
    not(revoked.contains(AUTHORITY)),
    val nextAnchor = { snapshot: live(s, AUTHORITY), coverage: s.applied.get(AUTHORITY),
                 writers: writers(s, AUTHORITY).exclude(revoked) }
    s' = s.with("anchors", s.anchors.append(nextAnchor))
          .with("pin", s.pin.set(AUTHORITY, latest(s) + 1))
          .with("applied", s.applied.set(AUTHORITY, Set())),
  }

  // The edit an import stands for: an import of an import keeps the
  // original as its origin.
  pure def root(st: State, c: int): int =
    if (st.commits.get(c).origin == NONE) c else st.commits.get(c).origin
  // A base version is resolved when some Anchor took it in or covered it;
  // it may since have been replaced, which keeps the import concurrent.
  pure def resolved(st: State, v: int): bool =
    covered(st, v) or 0.to(latest(st)).exists(k => anchorAt(st, k).snapshot.contains(v))

  // Auto-import: the original author or the Authority republishes a late
  // Commit under the current Anchor, while the original author is still a
  // writer. It replaces only what the edit observed and is still known.
  // A late import can be imported again until one import is covered.
  action autoImport(d: int, c: int): bool = all {
    s.commits.keys().contains(c), importKnown(d, c, false),
  }
  // With an unresolved base, only the author, after reviewing, imports.
  action reviewImport(d: int, c: int): bool = all {
    s.commits.keys().contains(c), importKnown(d, c, true),
  }
  action importKnown(d: int, c: int, reviewed: bool): bool = {
    val x = s.commits.get(c)
    val o = root(s, c)
    val author = s.commits.get(o).author
    val mine = s.outbox.get(d).contains(c)
    all {
      s.next <= MAX_ID,
      if (reviewed) d == author else (d == author or d == AUTHORITY or d == x.author),
      reviewed or x.observed.forall(v => known(s, d).contains(v) or resolved(s, v)),
      mine or (s.inbox.contains(c) and not(s.deleted.contains(c))),
      late(s, d, c),
      writers(s, d).contains(d), writers(s, d).contains(author),
      not(s.commits.keys().exists(i => i != c and s.commits.get(i).origin == o and
        (known(s, d).contains(i) or covered(s, i) or s.outbox.get(d).contains(i)))),
      val i = s.next
      s' = s.with("commits", s.commits.put(i, { author: d, anchor: s.pin.get(d),
                    observed: x.observed.intersect(known(s, d)), origin: o }))
            .with("outbox", s.outbox.setBy(d, ob => ob.exclude(Set(c)).union(Set(i))))
            .with("applied", s.applied.setBy(d, ap => ap.union(Set(i))))
            .with("next", i + 1),
    }
  }

  // Pruning deletes an exact set: covered Commits the current Snapshot does
  // not hold, and late Commits whose import is covered. Only the Authority's
  // Snapshot shares roots, so nothing else can depend on a deleted root.
  action prune = all {
    s.pin.get(AUTHORITY) == latest(s),
    val hold = anchorAt(s, latest(s)).snapshot
    val dels = s.inbox.filter(c => not(hold.contains(c)) and (covered(s, c) or coveredImport(s, root(s, c))))
    all { dels != Set(), s' = s.with("deleted", s.deleted.union(dels)) },
  }

  // The Authority may discard a late Commit whose author lost write access.
  action discard(c: int): bool = all {
    s.commits.keys().contains(c), s.inbox.contains(c), not(s.deleted.contains(c)), late(s, AUTHORITY, c),
    not(anchorAt(s, latest(s)).writers.contains(s.commits.get(c).author)),
    s' = s.with("deleted", s.deleted.union(Set(c))),
  }

  action step = {
    nondet d = DEVICES.oneOf()
    nondet c = 0.to(MAX_ID).oneOf()
    nondet k = 0.to(4).oneOf()
    nondet revoked = Set(Set(), Set(2), Set(3)).oneOf()
    any {
      edit(d), publish(d, c), deliver(d, c), advance(d, k),
      cut(revoked), autoImport(d, c), reviewImport(d, c), prune, discard(c),
    }
  }

  // Snapshot audit: every Snapshot equals the previous one plus the exact
  // Coverage, minus what the Coverage replaced.
  val compaction = 1.to(latest(s)).forall(k =>
    k > latest(s) or anchorAt(s, k).snapshot ==
      anchorAt(s, k - 1).snapshot.union(anchorAt(s, k).coverage).exclude(retired(s, anchorAt(s, k).coverage)))

  // Pruning never removes a root the current state holds.
  val pruning = anchorAt(s, latest(s)).snapshot.intersect(s.deleted) == Set()

  // No published edit of a current writer disappears unless the Snapshot
  // took it in, directly or as an import.
  val noLoss = s.deleted.forall(c =>
    covered(s, c) or coveredImport(s, root(s, c)) or
      not(anchorAt(s, latest(s)).writers.contains(s.commits.get(root(s, c)).author)))

  // Every edit of a current writer stays reachable: covered, imported, or
  // some record of it (the original or an import) is still pending.
  val noStranded = s.commits.keys().forall(o =>
    o == 0 or s.commits.get(o).origin != NONE or covered(s, o) or coveredImport(s, o) or
      not(anchorAt(s, latest(s)).writers.contains(s.commits.get(o).author)) or
      s.commits.keys().exists(i => root(s, i) == o and
        (DEVICES.exists(d => s.outbox.get(d).contains(i)) or
          (s.inbox.contains(i) and not(s.deleted.contains(i))))))

  // An import never launders the edit of an author who was not a writer.
  val noLaundering = s.commits.keys().forall(i => {
    val x = s.commits.get(i)
    x.origin == NONE or anchorAt(s, x.anchor).writers.contains(s.commits.get(x.origin).author)
  })

  // A device applies only Commits made under its own Anchor, so an old
  // Commit can never bring back what a cut replaced.
  val noResurrection = DEVICES.forall(d =>
    s.applied.get(d).forall(c => s.commits.get(c).anchor == s.pin.get(d)))

  // Not an invariant: the author and the Authority can import the same
  // edit before either sees the other, and both imports stay candidates.
  val singleImport = s.commits.keys().forall(c =>
    s.commits.keys().filter(i => s.commits.get(i).origin == c and covered(s, i)).size() <= 1)

  val safety = and { compaction, pruning, noLoss, noStranded, noLaundering, noResurrection }

  // Device 2 edits under Anchor 0 while the Authority cuts. The edit is
  // late, its author imports it, the next cut covers it, and pruning
  // deletes the original only then.
  run lateEditIsImportedTest =
    init.then(edit(2)).then(cut(Set())).then(publish(2, 1))
      .expect(safety and late(s, 1, 1))
      .then(advance(2, 1)).then(autoImport(2, 1)).then(publish(2, 2))
      .then(deliver(1, 2)).then(cut(Set()))
      .expect(safety and coveredImport(s, 1) and anchorAt(s, 2).snapshot == Set(2))
      .then(prune).expect(safety and s.deleted == Set(1))

  // A revoked writer's late edit cannot be imported by anyone.
  run revokedEditIsNotImportedTest =
    init.then(edit(3)).then(publish(3, 1)).then(cut(Set(3)))
      .then(advance(3, 1))
      .then(autoImport(1, 1)).fail()

  run doubleImportKeepsBothTest =
    init.then(edit(2)).then(publish(2, 1)).then(cut(Set())).then(advance(2, 1))
      .then(autoImport(2, 1)).then(autoImport(1, 1)).then(publish(2, 2)).then(publish(1, 3))
      .then(deliver(1, 2)).then(cut(Set()))
      .expect(safety and not(singleImport) and anchorAt(s, 2).snapshot == Set(2, 3))

  // An unpublished edit is imported, the import is published, and another
  // cut lands before the Authority applies it: the import is imported again.
  run importAcrossTwoCutsTest =
    init.then(edit(2)).then(cut(Set())).then(advance(2, 1)).then(autoImport(2, 1))
      .then(publish(2, 2)).then(cut(Set())).then(advance(2, 2)).then(autoImport(2, 2))
      .then(publish(2, 3)).then(deliver(1, 3)).then(cut(Set()))
      .expect(safety and coveredImport(s, 1) and anchorAt(s, 3).snapshot == Set(3))
      .then(prune).expect(safety and s.deleted == Set(2))

  // B observed A; neither reached a cut. The Authority finds only B: its
  // base A is unresolved, so B is not imported automatically.
  run unresolvedBaseNeedsReviewTest =
    init.then(edit(2)).then(publish(2, 1)).then(deliver(3, 1)).then(edit(3)).then(publish(3, 2))
      .then(cut(Set())).then(autoImport(1, 2)).fail()

  run unresolvedBaseReviewedTest =
    init.then(edit(2)).then(publish(2, 1)).then(deliver(3, 1)).then(edit(3)).then(publish(3, 2))
      .then(cut(Set())).then(advance(3, 1)).then(reviewImport(3, 2)).expect(safety)

  // Concurrent edits stay as two candidates through a cut.
  run concurrentEditsSurviveCutTest =
    init.then(edit(2)).then(edit(3)).then(publish(2, 1)).then(publish(3, 2))
      .then(deliver(1, 1)).then(deliver(1, 2)).then(cut(Set()))
      .expect(safety and anchorAt(s, 1).snapshot == Set(1, 2))
}
