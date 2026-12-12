// Data plane of the next protocol (spec/next/README.md) for one scope.
// Each device has its own view: a pinned Anchor and the Commits it applied
// under that Anchor. Storage has no compare-and-swap: a Commit made under
// an older Anchor can be published after a cut, and every device observes
// the Inbox at its own pace. A Commit edits, deletes (a tombstone) or
// creates several artifacts at once. The Authority keeps Coverage only
// back to a horizon; what lies behind it is unknown, not "not covered".
//
// A version is a Commit and an artifact. A value is the Commit that wrote
// it (imports carry the original value); DELETED is a tombstone. Artifact
// ids 1 and 2 exist at genesis; a created id binds the Anchor it was
// created under (id = 10 + 100 * anchor + nonce). Device 1 is the scope
// Authority and also a writer.
module next_cut {
  type Version = { c: int, a: int }
  type Commit = {
    author: int, anchor: int, observed: Set[Version], values: int -> int,
    origin: int, reviewed: bool,
  }
  type Anchor = { snapshot: Set[Version], coverage: Set[int], writers: Set[int], horizon: int }
  type State = {
    anchors: List[Anchor],
    commits: int -> Commit,
    outbox: int -> Set[int],
    inbox: Set[int],
    deleted: Set[int],
    pin: int -> int,
    applied: int -> Set[int],
    // Each device's live set, maintained step by step as an
    // implementation would; `convergence` compares it with the set view.
    view: int -> Set[Version],
    // Ghost truth: the Anchor that covered each Commit, never forgotten;
    // artifacts whose last tombstone a cut dropped, and at which Anchor;
    // artifacts a person brought back by review.
    coveredAt: int -> int,
    gone: int -> int,
    revived: Set[int],
    // Ghost: imports published after their source was deleted.
    lateVoid: Set[int],
    next: int,
  }

  pure val DEVICES = Set(1, 2, 3)
  pure val AUTHORITY = 1
  // Device 3 may break the rules as a writer; properties of views are
  // checked on the honest devices.
  pure val BYZANTINE = 3
  pure val HONEST = Set(1, 2)
  pure val ARTIFACTS = Set(1, 2)
  pure val DELETED = -1
  pure val MAX_ID = 7
  pure val NONE = -1

  var s: State

  pure val genesis: Set[Version] = ARTIFACTS.map(a => { c: 0, a: a })

  action init = s' = {
    anchors: [{ snapshot: genesis, coverage: Set(), writers: DEVICES, horizon: 0 }],
    commits: Map(0 -> { author: AUTHORITY, anchor: 0, observed: Set(), values: ARTIFACTS.mapBy(_ => 0),
                        origin: NONE, reviewed: false }),
    outbox: DEVICES.mapBy(_ => Set()),
    inbox: Set(),
    deleted: Set(),
    pin: DEVICES.mapBy(_ => 0),
    applied: DEVICES.mapBy(_ => Set()),
    view: DEVICES.mapBy(_ => genesis),
    coveredAt: Map(0 -> 0),
    gone: Map(),
    revived: Set(),
    lateVoid: Set(),
    next: 1,
  }

  pure def latest(st: State): int = st.anchors.length() - 1
  pure def anchorAt(st: State, k: int): Anchor = st.anchors[k]
  pure def commit(st: State, c: int): Commit = st.commits.get(c)
  pure def versions(st: State, c: int): Set[Version] = commit(st, c).values.keys().map(a => { c: c, a: a })
  pure def value(st: State, v: Version): int = commit(st, v.c).values.get(v.a)
  pure def retired(st: State, cs: Set[int]): Set[Version] = cs.map(c => commit(st, c).observed).flatten()
  pure def known(st: State, d: int): Set[Version] =
    anchorAt(st, st.pin.get(d)).snapshot.union(st.applied.get(d).map(c => versions(st, c)).flatten())
  pure def live(st: State, d: int): Set[Version] = known(st, d).exclude(retired(st, st.applied.get(d)))
  pure def writers(st: State, d: int): Set[int] = anchorAt(st, st.pin.get(d)).writers
  pure def horizon(st: State, d: int): int = anchorAt(st, st.pin.get(d)).horizon
  pure def idAnchor(a: int): int = if (a < 10) NONE else (a - 10) / 100

  // The edit an import stands for, following origin links.
  pure def root(st: State, c: int): int =
    1.to(MAX_ID).fold(c, (x, _) => if (commit(st, x).origin == NONE) x else commit(st, x).origin)
  pure def rootAuthor(st: State, c: int): int = commit(st, root(st, c)).author

  // ---- Coverage as a device sees it ----

  // A Commit made under Anchor k can only be covered by Anchor k + 1. A
  // device knows that only if Anchor k + 1 is at or after its horizon.
  pure def statusKnown(st: State, d: int, c: int): bool = commit(st, c).anchor + 1 >= horizon(st, d)
  pure def coveredFor(st: State, d: int, c: int): bool = {
    val k = commit(st, c).anchor + 1
    k <= st.pin.get(d) and k >= horizon(st, d) and anchorAt(st, k).coverage.contains(c)
  }
  pure def coveredTruth(st: State, c: int): bool = st.coveredAt.keys().contains(c)

  // Two imports of one edit are the same result only if they carry the
  // same values and the same observed versions.
  pure def sameChange(st: State, x: int, y: int): bool = and {
    x != y, commit(st, x).origin != NONE, commit(st, x).origin == commit(st, y).origin,
    commit(st, x).values == commit(st, y).values, commit(st, x).observed == commit(st, y).observed,
  }

  // An import carries its source only if it has the same values and
  // replaces nothing the source did not observe; devices check this
  // against the source record before counting the link.
  pure def faithful(st: State, i: int, x: int): bool = and {
    commit(st, i).origin == x, commit(st, i).values == commit(st, x).values,
    commit(st, i).observed.subseteq(commit(st, x).observed),
  }

  // A Commit device d holds authenticated evidence for: an Anchor it
  // holds (between its horizon and its pin) covers it, or its pinned
  // Snapshot keeps a version of it (with the original author).
  pure def attested(st: State, d: int, x: int): bool =
    coveredFor(st, d, x) or anchorAt(st, st.pin.get(d)).snapshot.exists(v => v.c == x)

  // The sources device d must read to check c's Origin chain: each link
  // until a Commit that is not an import or that d holds evidence for.
  pure def chainSources(st: State, d: int, c: int): Set[int] =
    1.to(MAX_ID).fold({ x: c, need: Set() }, (acc, _) =>
      if (not(imports(st, acc.x)) or attested(st, d, acc.x)) acc
      else { x: commit(st, acc.x).origin, need: acc.need.union(Set(commit(st, acc.x).origin)) }
    ).need

  // Every Origin link from c down to the edit it stands for is faithful,
  // so the chain's author really wrote these values. Device d checks each
  // link against the stored source; the walk stops at a Commit d holds
  // evidence for, so a deleted source behind it is never needed.
  pure def chainFaithful(st: State, d: int, c: int): bool =
    1.to(MAX_ID).fold({ x: c, ok: true }, (acc, _) => {
      val o = commit(st, acc.x).origin
      if (not(imports(st, acc.x)) or attested(st, d, acc.x)) { x: acc.x, ok: acc.ok }
      else { x: o, ok: acc.ok and not(st.deleted.contains(o)) and faithful(st, acc.x, o) }
    }).ok
  // Ghost: every link of the whole chain is faithful, deleted or not.
  pure def chainTrue(st: State, c: int): bool =
    1.to(MAX_ID).fold({ x: c, ok: true }, (acc, _) => {
      val o = commit(st, acc.x).origin
      if (o == NONE) acc else { x: o, ok: acc.ok and faithful(st, acc.x, o) }
    }).ok

  // An edit is handled once it, a faithful import of it, or an identical
  // import of the same edit is covered. A covered import of the same origin
  // with different content does not handle it.
  pure def handledBy(st: State, covered: Set[int]): Set[int] =
    1.to(MAX_ID).fold(covered, (h, _) => h.union(st.commits.keys().filter(x =>
      h.exists(i => faithful(st, i, x) or sameChange(st, x, i)))))
  pure def handled(st: State, d: int, x: int): bool =
    handledBy(st, st.commits.keys().filter(c => coveredFor(st, d, c))).contains(x)
  pure def handledTruth(st: State, x: int): bool =
    handledBy(st, st.commits.keys().filter(c => coveredTruth(st, c))).contains(x)

  // ---- Edits ----

  // One Commit edits or deletes several artifacts atomically.
  action write(d: int, arts: Set[int], del: bool): bool = all {
    s.next <= MAX_ID, writers(s, d).contains(d), arts != Set(),
    val c = s.next
    val lv = live(s, d)
    all {
      arts.forall(a => lv.exists(v => v.a == a)),
      record(d, c, { author: d, anchor: s.pin.get(d), observed: lv.filter(v => arts.contains(v.a)),
                     values: arts.mapBy(_ => if (del) DELETED else c), origin: NONE, reviewed: false }),
    }
  }

  // A new artifact id binds the Anchor it was created under.
  action create(d: int): bool = all {
    s.next <= MAX_ID, writers(s, d).contains(d),
    val c = s.next
    record(d, c, { author: d, anchor: s.pin.get(d), observed: Set(),
                   values: Map(10 + 100 * s.pin.get(d) + c -> c), origin: NONE, reviewed: false }),
  }

  // A rule-breaking writer claims to create an id that existed before,
  // possibly dressed up as an import.
  action forge(d: int, a: int, origin: int): bool = all {
    s.next <= MAX_ID, d == BYZANTINE, writers(s, d).contains(d), origin == NONE or s.commits.keys().contains(origin),
    val c = s.next
    record(d, c, { author: d, anchor: s.pin.get(d), observed: Set(), values: Map(a -> c),
                   origin: origin, reviewed: false }),
  }

  // Edits apply locally at once and wait in the durable outbox.
  action record(d: int, c: int, x: Commit): bool = all {
    s' = s.with("commits", s.commits.put(c, x))
          .with("outbox", s.outbox.setBy(d, o => o.union(Set(c))))
          .with("applied", s.applied.setBy(d, ap => ap.union(Set(c))))
          .with("view", s.view.setBy(d, w => w.exclude(x.observed).union(x.values.keys().map(a => { c: c, a: a }))))
          .with("next", c + 1),
  }

  action publish(d: int, c: int): bool = all {
    s.outbox.get(d).contains(c),
    s' = s.with("inbox", s.inbox.union(Set(c))).with("outbox", s.outbox.setBy(d, o => o.exclude(Set(c))))
          .with("lateVoid", if (void(s, c)) s.lateVoid.union(Set(c)) else s.lateVoid),
  }

  // Every artifact a Commit touches is either one it observed or one it
  // creates with an id bound to its Anchor; an import may carry the id of
  // an Anchor between the horizon and its own, or an artifact the edit it
  // stands for observed at a resolved version that a cut has since
  // replaced (it stays a concurrent candidate).
  // A reviewed import is a person's explicit choice and may bring back an
  // artifact whose id is behind the horizon; every device shows who did.
  pure def wellFormed(st: State, d: int, x: Commit): bool =
    x.reviewed or x.values.keys().forall(a => or {
      x.observed.exists(v => v.a == a),
      x.origin != NONE and commit(st, root(st, x.origin)).observed.exists(v => v.a == a and resolved(st, d, v)),
      // Another import of the same edit already brought the created id.
      x.origin != NONE and known(st, d).exists(v => v.a == a and root(st, v.c) == root(st, x.origin)),
      and {
        not(known(st, d).exists(v => v.a == a)),
        idAnchor(a) == x.anchor or
          (x.origin != NONE and idAnchor(a) + 1 >= horizon(st, d) and 0 <= idAnchor(a) and idAnchor(a) < x.anchor),
      },
    })

  // A device applies a Commit only under the Anchor it was made for, once
  // its author was a writer there and its observed versions are known.
  action deliver(d: int, c: int): bool = all { s.commits.keys().contains(c), deliverKnown(d, c) }
  action deliverKnown(d: int, c: int): bool = {
    val x = commit(s, c)
    all {
      s.inbox.contains(c), not(s.deleted.contains(c)), not(s.applied.get(d).contains(c)),
      x.anchor == s.pin.get(d), writers(s, d).contains(x.author),
      x.reviewed or writers(s, d).contains(rootAuthor(s, c)),
      x.observed.subseteq(known(s, d)), wellFormed(s, d, x), chainFaithful(s, d, c),
      // An import is checked against its published source; a reviewed
      // recovery stands on its author's signature alone.
      not(imports(s, c)) or (s.inbox.contains(x.origin) and not(s.deleted.contains(x.origin))),
      s' = s.with("applied", s.applied.setBy(d, a => a.union(Set(c))))
            .with("view", s.view.setBy(d, w => w.exclude(x.observed).union(versions(s, c)))),
    }
  }

  // Devices move to any newer Anchor they happen to observe.
  action advance(d: int, k: int): bool = all {
    s.pin.get(d) < k, k <= latest(s),
    s' = s.with("pin", s.pin.set(d, k)).with("applied", s.applied.set(d, Set()))
          .with("view", s.view.set(d, anchorAt(s, k).snapshot)),
  }

  // ---- Cuts ----

  // A tombstone leaves the Snapshot once its own Coverage is behind the
  // horizon and it is the only candidate of its artifact, so an edit-delete
  // conflict is never resolved by forgetting.
  pure def drops(st: State, vs: Set[Version], h: int): Set[Version] = vs.filter(v => and {
    value(st, v) == DELETED, commit(st, v.c).anchor + 1 < h,
    vs.forall(w => w.a != v.a or w == v),
  })

  // The Authority cuts from its own view: the Snapshot is its live set
  // less dropped tombstones, the Coverage the exact Commits it applied. It
  // may revoke writers and move the horizon, but only past Commits that
  // pruning already removed or the Snapshot still holds.
  action cut(revoked: Set[int], h: int): bool = all {
    s.pin.get(AUTHORITY) == latest(s), s.outbox.get(AUTHORITY) == Set(),
    not(revoked.contains(AUTHORITY)),
    horizon(s, AUTHORITY) <= h, h <= latest(s) + 1,
    val k = latest(s) + 1
    val lv = live(s, AUTHORITY)
    val dropped = drops(s, lv, h)
    val snap = lv.exclude(dropped)
    // The Commits that the previous Snapshot held, or that held only
    // dropped tombstones, and that the new Snapshot no longer holds go
    // into this Anchor's deletion plan: once the horizon passes their
    // Coverage, pruning could no longer tell they were covered.
    val held = anchorAt(s, latest(s)).snapshot.map(v => v.c)
    val plan = s.inbox.exclude(s.deleted).filter(c =>
      (held.contains(c) or dropped.exists(v => v.c == c)) and not(snap.exists(v => v.c == c)))
    all {
      s.inbox.forall(c => s.deleted.contains(c) or plan.contains(c) or
        // From the Anchors the Authority still holds: none it keeps below
        // the new horizon covers c (Anchors below the old horizon were
        // checked by the cut that moved it there).
        not(horizon(s, AUTHORITY).to(h - 1).exists(k => anchorAt(s, k).coverage.contains(c))) or
        snap.exists(v => v.c == c)),
      s' = s.with("anchors", s.anchors.append({ snapshot: snap, coverage: s.applied.get(AUTHORITY),
                    writers: writers(s, AUTHORITY).exclude(revoked), horizon: h }))
            .with("deleted", s.deleted.union(plan))
            .with("coveredAt", s.applied.get(AUTHORITY).fold(s.coveredAt, (m, c) => m.put(c, k)))
            .with("gone", dropped.fold(s.gone, (m, v) => m.put(v.a, k)))
            .with("pin", s.pin.set(AUTHORITY, k)).with("applied", s.applied.set(AUTHORITY, Set()))
            .with("view", s.view.set(AUTHORITY, snap)),
    }
  }

  // ---- Late edits ----

  // A base version is resolved when an Anchor at or after the horizon took
  // it in or covered it; it may since have been replaced.
  pure def resolved(st: State, d: int, v: Version): bool =
    horizon(st, d).to(st.pin.get(d)).exists(k =>
      anchorAt(st, k).snapshot.contains(v) or anchorAt(st, k).coverage.contains(v.c))

  // Auto-import: the original author, the Authority or the importer of a
  // late import republishes it under the current Anchor while the original
  // author is still a writer. It replaces only what the edit observed and
  // is still known. Unknown status (behind the horizon) or an unresolved
  // base needs review by the author.
  action autoImport(d: int, c: int): bool = all { s.commits.keys().contains(c), importKnown(d, c, false) }
  action reviewImport(d: int, c: int): bool = all { s.commits.keys().contains(c), importKnown(d, c, true) }
  action importKnown(d: int, c: int, reviewed: bool): bool = {
    val x = commit(s, c)
    val author = rootAuthor(s, c)
    all {
      s.next <= MAX_ID,
      if (reviewed) d == author
      else and {
        d == author or d == AUTHORITY or d == x.author,
        statusKnown(s, d, c),
        x.observed.forall(v => known(s, d).contains(v) or resolved(s, d, v)),
      },
      // An import's source is published first, so every receiver can
      // check the import against it. A reviewed recovery is the author's
      // own new edit from the values it holds locally: it needs no stored
      // source, and names it only for audit. The author recovers only what
      // matches an edit it made itself (its local record of the original).
      if (reviewed) chainTrue(s, c) else (s.inbox.contains(c) and not(s.deleted.contains(c)) and chainFaithful(s, d, c)),
      x.anchor < s.pin.get(d), not(coveredFor(s, d, c)), not(handled(s, d, c)),
      writers(s, d).contains(d), writers(s, d).contains(author),
      not(s.commits.keys().exists(i => commit(s, i).origin == c and
        (s.applied.get(d).contains(i) or coveredFor(s, d, i) or s.outbox.get(d).contains(i)))),
      val i = s.next
      val y = { author: d, anchor: s.pin.get(d), observed: x.observed.intersect(known(s, d)),
                values: x.values, origin: c, reviewed: reviewed }
      all {
        reviewed or wellFormed(s, d, y),
        s' = s.with("commits", s.commits.put(i, y))
              .with("outbox", s.outbox.setBy(d, ob => ob.exclude(Set(c)).union(Set(i))))
              .with("applied", s.applied.setBy(d, ap => ap.union(Set(i))))
              .with("view", s.view.setBy(d, w => w.exclude(y.observed).union(x.values.keys().map(a => { c: i, a: a }))))
              .with("revived", if (reviewed) s.revived.union(x.values.keys()) else s.revived)
              .with("next", i + 1),
      }
    }
  }

  // ---- Pruning ----

  // A Commit on the Origin chain of a stored, not yet handled import stays
  // (every link up to the first Commit the newest Anchor attests), so the
  // import can still be checked and its original author found.
  pure def referenced(st: State, c: int): bool =
    st.inbox.exclude(st.deleted).exists(i => imports(st, i) and not(handled(st, AUTHORITY, i)) and
      chainSources(st, AUTHORITY, i).contains(c))
  // An import republishes its source and depends on it; a reviewed
  // recovery is the author's own new edit and names its source only for
  // audit.
  pure def imports(st: State, i: int): bool = commit(st, i).origin != NONE and not(commit(st, i).reviewed)

  // An import published after its source was deleted (the source was
  // already handled when the Authority saw no import naming it) cannot be
  // checked; receivers ignore it and pruning may delete it.
  pure def void(st: State, i: int): bool =
    imports(st, i) and st.deleted.contains(commit(st, i).origin)

  // Pruning deletes an exact set: covered Commits the current Snapshot does
  // not hold, and late Commits that are handled. Unknown status keeps the
  // Commit. Only the Authority's Snapshot shares roots.
  action prune = all {
    s.pin.get(AUTHORITY) == latest(s),
    val hold = anchorAt(s, latest(s)).snapshot.map(v => v.c)
    val dels = s.inbox.exclude(s.deleted).filter(c =>
      not(hold.contains(c)) and not(referenced(s, c)) and
        (coveredFor(s, AUTHORITY, c) or handled(s, AUTHORITY, c) or void(s, c)))
    all { dels != Set(), s' = s.with("deleted", s.deleted.union(dels)) },
  }

  // The Authority may discard a late Commit whose original author lost
  // write access.
  action discard(c: int): bool = all {
    s.commits.keys().contains(c), s.inbox.contains(c), not(s.deleted.contains(c)),
    commit(s, c).anchor < latest(s), not(coveredFor(s, AUTHORITY, c)),
    not(anchorAt(s, latest(s)).snapshot.exists(v => v.c == c)),
    not(anchorAt(s, latest(s)).writers.contains(rootAuthor(s, c))), not(referenced(s, c)),
    s' = s.with("deleted", s.deleted.union(Set(c))),
  }

  // Nothing happens; keeps random traces from stopping early.
  action idle = s' = s

  action step = {
    nondet d = DEVICES.oneOf()
    nondet c = s.commits.keys().oneOf()
    nondet k = 0.to(latest(s)).oneOf()
    nondet h = horizon(s, AUTHORITY).to(latest(s) + 1).oneOf()
    val ids = s.commits.keys().map(x => commit(s, x).values.keys()).flatten()
    nondet a1 = ids.oneOf()
    nondet a2 = ids.oneOf()
    nondet del = Bool.oneOf()
    nondet origin = Set(NONE).union(s.commits.keys()).oneOf()
    nondet revoked = Set(Set(), Set(2), Set(3)).oneOf()
    any {
      idle,
      write(d, Set(a1, a2), del), create(d), forge(d, a1, origin), publish(d, c), deliver(d, c), advance(d, k),
      cut(revoked, h), autoImport(d, c), reviewImport(d, c), prune, discard(c),
    }
  }

  // ---- Properties ----

  pure def expected(st: State, k: int): Set[Version] = {
    val a = anchorAt(st, k)
    val e = anchorAt(st, k - 1).snapshot.union(a.coverage.map(c => versions(st, c)).flatten())
              .exclude(retired(st, a.coverage))
    e.exclude(drops(st, e, a.horizon))
  }

  // Snapshot audit: every Snapshot is the previous one plus the exact
  // Coverage, minus what it replaced and the tombstones it may drop.
  val compaction = 1.to(latest(s)).forall(k => anchorAt(s, k).snapshot == expected(s, k))

  // Pruning never removes a Commit the current Snapshot holds.
  val pruning = anchorAt(s, latest(s)).snapshot.forall(v => not(s.deleted.contains(v.c)))

  pure def currentWriter(st: State, c: int): bool = anchorAt(st, latest(st)).writers.contains(rootAuthor(st, c))

  // A deleted Commit of a current writer was handled: covered, or carried
  // on by an import (or an identical import) that was covered; and its
  // values reached some covered Commit. A void import may go once the
  // edit it stands for was handled that way.
  pure def done(st: State, c: int): bool = and {
    handledTruth(st, c),
    st.commits.keys().exists(i => coveredTruth(st, i) and commit(st, i).values == commit(st, c).values),
  }
  val noLoss = s.deleted.forall(c => not(currentWriter(s, c)) or done(s, c) or
    (void(s, c) and done(s, root(s, c))))

  // Every edit of a current writer stays reachable: handled, or some
  // record of it (the original or an import) is still pending.
  val noStranded = s.commits.keys().forall(o =>
    o == 0 or commit(s, o).origin != NONE or handledTruth(s, o) or not(currentWriter(s, o)) or
      s.commits.keys().exists(i => root(s, i) == o and
        (DEVICES.exists(d => s.outbox.get(d).contains(i)) or (s.inbox.contains(i) and not(s.deleted.contains(i))))))

  // No honest device makes or applies an import that launders the edit
  // of an author who is not a writer of the import's Anchor, or whose
  // Origin chain claims an author who did not write its values.
  val noLaundering = s.commits.keys().forall(i => {
    val x = commit(s, i)
    x.origin == NONE or
      (chainTrue(s, i) and (x.reviewed or anchorAt(s, x.anchor).writers.contains(rootAuthor(s, i)))) or
      not(HONEST.contains(x.author) or HONEST.exists(d => s.applied.get(d).contains(i)))
  })

  // A device applies only Commits made under its own Anchor.
  val epochIsolation = HONEST.forall(d =>
    s.applied.get(d).forall(c => commit(s, c).anchor == s.pin.get(d)))

  // An artifact whose last tombstone was dropped never shows a value again
  // on a device past that cut, unless a person revived it by review.
  val noResurrection = HONEST.forall(d =>
    live(s, d).forall(v => value(s, v) == DELETED or not(s.gone.keys().contains(v.a)) or
      s.gone.get(v.a) > s.pin.get(d) or s.revived.contains(v.a)))

  // The step-by-step view equals the set view, so delivery order does not
  // matter: devices with the same Anchor and Commits show the same values.
  val convergence = HONEST.forall(d => s.view.get(d) == live(s, d))

  // Every version of a Commit a device applied is known there (all or none).
  val atomicity = HONEST.forall(d =>
    s.applied.get(d).forall(c => versions(s, c).subseteq(known(s, d))))

  // A source goes only once its work is done: a stored import whose
  // source is gone stands for an edit that was handled (or whose author
  // lost write access), so ignoring the import loses nothing.
  val originsKept = s.inbox.exclude(s.deleted).forall(i =>
    not(void(s, i)) or handledTruth(s, i) or handledTruth(s, root(s, i)) or not(currentWriter(s, i)))

  // A stored, faithful import that is not void, not handled and whose
  // author still writes stays checkable: no source its chain still needs
  // is deleted. (A forged chain is refused anyway.)
  val chainsKept = s.inbox.exclude(s.deleted).forall(i =>
    not(imports(s, i)) or void(s, i) or handledTruth(s, i) or not(currentWriter(s, i)) or not(chainTrue(s, i)) or
      chainSources(s, AUTHORITY, i).forall(o => not(s.deleted.contains(o))))

  val safety = and {
    compaction, pruning, noLoss, originsKept, chainsKept, noStranded, noLaundering, epochIsolation,
    noResurrection, convergence, atomicity,
  }

  // Reachability probes: each must be violated by simulation, which shows
  // the situation it names occurs (task spec/simulate checks them).
  val noGone = s.gone.keys() == Set()
  val noRevival = s.revived == Set()
  // An import that arrived after its source was deleted was pruned (the
  // publication order is recorded, so an import published earlier and
  // pruned with its source does not reach this probe).
  val noVoidPruned = not(s.deleted.exists(c => s.lateVoid.contains(c)))
  val noLatePruned = not(s.deleted.exists(c => not(coveredTruth(s, c)) and handledTruth(s, c)))
  val noUnknownLate = not(s.inbox.exclude(s.deleted).exists(c =>
    not(coveredTruth(s, c)) and commit(s, c).anchor + 1 < anchorAt(s, latest(s)).horizon))
  val noDistinctImports = not(s.commits.keys().exists(x => s.commits.keys().exists(y =>
    x != y and commit(s, x).origin != NONE and commit(s, x).origin == commit(s, y).origin and not(sameChange(s, x, y)))))
  val noMultiArtifactCut = not(1.to(latest(s)).exists(k =>
    anchorAt(s, k).coverage.exists(c => commit(s, c).values.keys().size() > 1)))

  // ---- Examples ----

  // Device 2 edits under Anchor 0 while the Authority cuts. The edit is
  // late, its author imports it, the next cut covers it, and pruning
  // deletes the original only then.
  run lateEditIsImportedTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1))
      .then(advance(2, 1)).then(autoImport(2, 1)).then(publish(2, 2))
      .then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1) and anchorAt(s, 2).snapshot == Set({ c: 2, a: 1 }, { c: 0, a: 2 }))
      .then(prune).expect(safety and s.deleted == Set(1))

  // A Commit over two artifacts is imported whole.
  run multiArtifactImportTest =
    init.then(write(2, Set(1, 2), false)).then(cut(Set(), 0)).then(publish(2, 1))
      .then(advance(2, 1)).then(autoImport(2, 1)).then(publish(2, 2))
      .then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).snapshot == Set({ c: 2, a: 1 }, { c: 2, a: 2 }))

  // A revoked writer's late edit cannot be imported by anyone.
  run revokedEditIsNotImportedTest =
    init.then(write(3, Set(1), false)).then(publish(3, 1)).then(cut(Set(3), 0))
      .then(advance(3, 1)).then(autoImport(1, 1)).fail()

  // The author and the Authority import before seeing each other: both
  // imports stay candidates.
  run doubleImportKeepsBothTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(cut(Set(), 0)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(autoImport(1, 1)).then(publish(2, 2)).then(publish(1, 3))
      .then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).snapshot.filter(v => v.a == 1) == Set({ c: 2, a: 1 }, { c: 3, a: 1 }))

  // An import is published and another cut lands before the Authority
  // applies it: the import is imported again.
  run importAcrossTwoCutsTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1)).then(autoImport(2, 1))
      .then(publish(2, 2)).then(cut(Set(), 0)).then(advance(2, 2)).then(autoImport(2, 2))
      .then(publish(2, 3)).then(deliver(1, 3)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1) and handled(s, 1, 2))
      .then(prune).expect(safety and s.deleted == Set(1, 2))

  // B observed A; neither reached a cut. The Authority finds only B: its
  // base A is unresolved, so B is not imported automatically.
  run unresolvedBaseNeedsReviewTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(deliver(3, 1))
      .then(write(3, Set(1), false)).then(publish(3, 2))
      .then(cut(Set(), 0)).then(autoImport(1, 2)).fail()

  run unresolvedBaseReviewedTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(deliver(3, 1))
      .then(write(3, Set(1), false)).then(publish(3, 2))
      .then(cut(Set(), 0)).then(advance(3, 1)).then(reviewImport(3, 2)).expect(safety)

  // An edit and a delete of one artifact stay as two candidates, and the
  // tombstone is never dropped while the edit stands beside it.
  run editDeleteConflictKeptTest =
    init.then(write(2, Set(1), false)).then(write(3, Set(1), true)).then(publish(2, 1)).then(publish(3, 2))
      .then(deliver(1, 1)).then(deliver(1, 2)).then(cut(Set(), 0)).then(cut(Set(), 2))
      .expect(safety and anchorAt(s, 2).snapshot.filter(v => v.a == 1) == Set({ c: 1, a: 1 }, { c: 2, a: 1 }))

  // Artifact 1 is deleted and the tombstone dropped behind the horizon.
  // Device 3 edited it under Anchor 0 offline: its late edit is unknown
  // territory and needs review; it never comes back on its own.
  action deleted1 = init.then(write(3, Set(1), false)).then(write(1, Set(1), true)).then(publish(1, 2))
      .then(cut(Set(), 0)).then(cut(Set(), 2)).then(publish(3, 1))
  run deletedArtifactStaysDeletedTest =
    deleted1.expect(safety and s.gone.get(1) == 2).then(autoImport(1, 1)).fail()
  run deletedArtifactLateEditReviewedTest =
    deleted1.then(advance(3, 2)).then(reviewImport(3, 1))
      .expect(safety and s.revived.contains(1))

  // A writer cannot re-create a dropped artifact by claiming its old id,
  // even as a fake import.
  run forgedCreateRejectedTest =
    init.then(write(1, Set(1), true)).then(publish(1, 1)).then(cut(Set(), 0)).then(cut(Set(), 2))
      .expect(s.gone.get(1) == 2).then(advance(3, 2))
      .then(forge(3, 1, NONE)).then(publish(3, 2)).then(deliver(1, 2)).fail()

  run forgedImportRejectedTest =
    init.then(create(1)).then(write(1, Set(11), true)).then(publish(1, 1)).then(publish(1, 2))
      .then(cut(Set(), 0)).then(prune).then(cut(Set(), 2))
      .expect(s.gone.get(11) == 2).then(advance(3, 2))
      .then(forge(3, 11, 1)).then(publish(3, 3)).then(deliver(1, 3)).fail()

  // A created artifact is imported with the id bound to its own Anchor.
  run createdArtifactImportedTest =
    init.then(create(2)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2)).then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).snapshot.contains({ c: 2, a: 11 }))

  // A held value is replaced after the horizon passed its Coverage: the
  // cut plans the old Commit, so the horizon can keep moving.
  run replacedBehindHorizonTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(deliver(1, 1)).then(cut(Set(), 0))
      .then(cut(Set(), 2)).then(advance(2, 2)).then(write(2, Set(1), false)).then(publish(2, 2))
      .then(deliver(1, 2)).then(cut(Set(), 2))
      .expect(safety and s.deleted.contains(1) and anchorAt(s, 3).snapshot.contains({ c: 2, a: 1 }))

  // A late edit whose base a cut replaced is imported with nothing left
  // to replace and stays beside the newer value.
  run importWithReplacedBaseTest =
    init.then(write(2, Set(1), false)).then(write(3, Set(1), false)).then(publish(3, 2))
      .then(deliver(1, 2)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).expect(commit(s, 3).observed == Set()).then(publish(2, 3))
      .then(deliver(1, 3)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).snapshot.filter(v => v.a == 1) == Set({ c: 2, a: 1 }, { c: 3, a: 1 }))

  // A forged import that names an edit as its origin but carries other
  // values does not handle that edit, so pruning keeps it.
  // A forged import (other values, origin naming device 2's edit) does not
  // borrow device 2's authorship once its real author is revoked.
  run forgedOriginNotImportedTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(forge(3, 1, 1)).then(publish(3, 2))
      .then(cut(Set(3), 0)).then(autoImport(1, 2)).fail()

  run forgedOriginNotDeliveredTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(3, 1))
      .then(forge(3, 1, 1)).then(publish(3, 2)).then(deliver(1, 2)).fail()

  // The Authority and the author import the same late creation before
  // seeing each other: both imports stay candidates.
  run doubleImportOfCreationTest =
    init.then(create(2)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(1, 1)).then(autoImport(2, 1)).then(publish(1, 2)).then(publish(2, 3)).then(deliver(1, 3))
      .then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).snapshot.filter(v => v.a == 11) == Set({ c: 2, a: 11 }, { c: 3, a: 11 }))

  // An unpublished edit is not imported: receivers could not check the
  // import against it.
  run unpublishedSourceNotImportedTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(advance(2, 1)).then(autoImport(2, 1)).fail()

  // Two imports of one edit replace different versions (a cut came
  // between them); covering one does not let pruning drop the source
  // while the other is still stored.
  // A reviewed recovery is the author's own edit: a cut that replaces and
  // deletes its source before it is published does not void it, and the
  // author carries it forward to the current Anchor.
  run reviewedRecoveryOutlivesSourceTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(deliver(1, 1)).then(cut(Set(), 0))
      .then(cut(Set(), 2)).then(advance(2, 2)).then(reviewImport(2, 1))
      .then(write(1, Set(1), false)).then(publish(1, 3)).then(cut(Set(), 2))
      .expect(s.deleted.contains(1) and not(void(s, 2)))
      .then(publish(2, 2)).then(advance(2, 3)).then(reviewImport(2, 2)).then(publish(2, 4)).then(deliver(1, 4))
      .expect(safety and s.applied.get(1).contains(4))

  // Restoring an import behind the horizon whose own source was pruned:
  // the chain check stops at the covered import, so receivers never need
  // the deleted source.
  run restoreImportOfPrunedSourceTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2)).then(deliver(1, 2)).then(cut(Set(), 0)).then(prune)
      .expect(s.deleted.contains(1))
      .then(cut(Set(), 3)).then(advance(2, 3))
      .then(reviewImport(2, 2)).then(publish(2, 3)).then(deliver(1, 3))
      .expect(safety and s.applied.get(1).contains(3))

  run sourceKeptForPendingImportTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(cut(Set(), 0)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2))
      .then(write(1, Set(1), false)).then(publish(1, 3)).then(cut(Set(), 0))
      .then(autoImport(1, 1)).then(publish(1, 4)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1) and not(handled(s, 1, 2)) and referenced(s, 1))
      // Nothing may go: 1 is referenced by 2, 2 is not handled.
      .then(prune).fail()

  // Concurrent edits stay as two candidates through a cut.
  run concurrentEditsSurviveCutTest =
    init.then(write(2, Set(1), false)).then(write(3, Set(1), false)).then(publish(2, 1)).then(publish(3, 2))
      .then(deliver(1, 1)).then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 1).snapshot.filter(v => v.a == 1) == Set({ c: 1, a: 1 }, { c: 2, a: 1 }))

  // Two identical imports published before their source is deleted: a cut
  // covers one, pruning deletes the source and the other together. That
  // import did not arrive late, so the void-pruning probe is not reached.
  run earlyImportPrunedWithSourceTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0))
      .then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(1, 1)).then(autoImport(2, 1))
      .then(publish(1, 2)).then(publish(2, 3))
      .then(cut(Set(), 0))
      .then(prune)
      .expect(s.deleted.contains(1) and s.deleted.contains(3) and s.lateVoid == Set() and noVoidPruned)

  // An import of an import (3 -> 2 -> 1) stays checkable after another,
  // different import of 2 (5, made once 2's base was replaced) is
  // covered: 2 and 1 are then handled but 3 is not, so pruning keeps 1 as
  // well as 2 (both stay referenced), and 3 can still be imported.
  run chainSourcesKeptTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2)).then(cut(Set(), 0)).then(advance(2, 2))
      .then(autoImport(2, 2)).then(publish(2, 3))
      .then(write(1, Set(1), false)).then(publish(1, 4)).then(cut(Set(), 0))
      .then(autoImport(1, 2)).then(publish(1, 5)).then(cut(Set(), 0))
      .expect(handled(s, 1, 2) and handled(s, 1, 1) and not(handled(s, 1, 3)) and referenced(s, 1))
      .then(autoImport(1, 3))
      .expect(safety)
}
