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
//
// Two decisions are kept apart. Accepting a Commit is the same rule on
// every device and reads only the Commit and the device's own Anchors.
// Deciding that a late edit is done (so its record may be deleted) is the
// Authority's: at a cut it compares the stored sources with the imports it
// covers and lists the sources it certifies in the Anchor (`handles`).
//
// Guards read only what the acting device holds: its Anchors up to its
// pin, the Commits it applied or signed, and stored Commits (inbox less
// deleted). `root`, `coveredAt`, `gone`, `revived` and the *Truth
// definitions are ghost state for properties only.
module next_cut {
  type Version = { c: int, a: int }
  // `orig` is the original author the signer claims (the author itself
  // for a Commit without origin). An honest importer copies it from the
  // source it republishes.
  type Commit = {
    author: int, orig: int, anchor: int, observed: Set[Version], values: int -> int,
    origin: int, reviewed: bool,
  }
  type Anchor = {
    snapshot: Set[Version], coverage: Set[int], handles: Set[int], writers: Set[int], horizon: int,
  }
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
    // Ghost: pruning deleted a source while a faithful, unhandled import of
    // it was stored.
    goneFirst: bool,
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
    anchors: [{ snapshot: genesis, coverage: Set(), handles: Set(), writers: DEVICES, horizon: 0 }],
    commits: Map(0 -> { author: AUTHORITY, orig: AUTHORITY, anchor: 0, observed: Set(),
                        values: ARTIFACTS.mapBy(_ => 0), origin: NONE, reviewed: false }),
    outbox: DEVICES.mapBy(_ => Set()),
    inbox: Set(),
    deleted: Set(),
    pin: DEVICES.mapBy(_ => 0),
    applied: DEVICES.mapBy(_ => Set()),
    view: DEVICES.mapBy(_ => genesis),
    coveredAt: Map(0 -> 0),
    gone: Map(),
    revived: Set(),
    goneFirst: false,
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
  // p held write access in every Anchor from k to the device's pin: no
  // Anchor in between removed it, even if a later one added it back.
  pure def writerSince(st: State, d: int, p: int, k: int): bool =
    k.to(st.pin.get(d)).forall(j => anchorAt(st, j).writers.contains(p))
  pure def horizon(st: State, d: int): int = anchorAt(st, st.pin.get(d)).horizon
  pure def idAnchor(a: int): int = if (a < 10) NONE else (a - 10) / 100
  pure def stored(st: State): Set[int] = st.inbox.exclude(st.deleted)

  // An import republishes its source; a reviewed recovery is its author's
  // own new edit and names its source only for audit.
  pure def imports(st: State, i: int): bool = commit(st, i).origin != NONE and not(commit(st, i).reviewed)

  // ---- Coverage and handling as a device sees them ----

  // A Commit made under Anchor k can only be covered by Anchor k + 1. A
  // device knows that only if Anchor k + 1 is at or after its horizon.
  pure def statusKnown(st: State, d: int, c: int): bool = commit(st, c).anchor + 1 >= horizon(st, d)
  pure def coveredFor(st: State, d: int, c: int): bool = {
    val k = commit(st, c).anchor + 1
    k <= st.pin.get(d) and k >= horizon(st, d) and anchorAt(st, k).coverage.contains(c)
  }
  // A late Commit is handled for device d once an Anchor it holds (from
  // its horizon to its pin) covers it or certifies it in `handles`.
  pure def handled(st: State, d: int, c: int): bool =
    coveredFor(st, d, c) or horizon(st, d).to(st.pin.get(d)).exists(k => anchorAt(st, k).handles.contains(c))

  // An import carries its source when it has the same values and
  // replaces nothing the source did not observe. A reviewed recovery
  // carries an edit of its own author (the author decided).
  pure def faithful(st: State, i: int, x: int): bool = and {
    commit(st, i).origin == x, commit(st, i).values == commit(st, x).values,
    commit(st, i).observed.subseteq(commit(st, x).observed),
  }
  pure def carries(st: State, i: int, x: int): bool =
    if (commit(st, i).reviewed) commit(st, i).origin == x and commit(st, i).author == commit(st, x).author
    else faithful(st, i, x)
  // Two imports of one edit are the same result only if they carry the
  // same values and the same observed versions.
  pure def sameChange(st: State, x: int, y: int): bool = and {
    x != y, imports(st, x), imports(st, y), commit(st, x).origin == commit(st, y).origin,
    commit(st, x).values == commit(st, y).values, commit(st, x).observed == commit(st, y).observed,
  }
  // What a set of covered Commits handles among the Commits in `pool`:
  // their sources down the chain, and identical imports of the same edit.
  pure def handledIn(st: State, covered: Set[int], pool: Set[int]): Set[int] =
    1.to(MAX_ID).fold(covered, (h, _) => h.union(pool.filter(x =>
      h.exists(i => carries(st, i, x) or sameChange(st, x, i)))))

  // ---- Commit acceptance (the same on every device) ----

  // Every artifact a Commit touches is one it observed, one the device
  // already knows (an import whose base a cut replaced stays beside the
  // newer value as a concurrent candidate), or one it creates with an id
  // bound to its Anchor; an import may also carry the id of an Anchor
  // between the horizon and its own. A reviewed recovery is a person's
  // explicit choice and may bring back an artifact whose id is behind the
  // horizon; every device shows who did. A Commit without origin names
  // its own author as the original author.
  pure def wellFormed(st: State, d: int, x: Commit): bool = and {
    x.origin != NONE or x.orig == x.author,
    not(x.reviewed) or x.orig == x.author,
    x.reviewed or x.values.keys().forall(a => or {
      x.observed.exists(v => v.a == a),
      known(st, d).exists(v => v.a == a),
      idAnchor(a) == x.anchor,
      x.origin != NONE and idAnchor(a) + 1 >= horizon(st, d) and 0 <= idAnchor(a) and idAnchor(a) < x.anchor,
    }),
  }

  // A device applies a Commit only under the Anchor it was made for, once
  // its signer and the original author it names were writers there, its
  // observed versions are known and its shape is valid. No device reads
  // the source of an import to accept it.
  pure def acceptable(st: State, d: int, x: Commit): bool = and {
    x.anchor == st.pin.get(d), writers(st, d).contains(x.author), writers(st, d).contains(x.orig),
    x.observed.subseteq(known(st, d)), wellFormed(st, d, x),
  }

  // ---- Edits ----

  // One Commit edits or deletes several artifacts atomically.
  action write(d: int, arts: Set[int], del: bool): bool = all {
    s.next <= MAX_ID, writers(s, d).contains(d), arts != Set(),
    val c = s.next
    val lv = live(s, d)
    all {
      arts.forall(a => lv.exists(v => v.a == a)),
      record(d, c, { author: d, orig: d, anchor: s.pin.get(d), observed: lv.filter(v => arts.contains(v.a)),
                     values: arts.mapBy(_ => if (del) DELETED else c), origin: NONE, reviewed: false }),
    }
  }

  // A new artifact id binds the Anchor it was created under.
  action create(d: int): bool = all {
    s.next <= MAX_ID, writers(s, d).contains(d),
    val c = s.next
    record(d, c, { author: d, orig: d, anchor: s.pin.get(d), observed: Set(),
                   values: Map(10 + 100 * s.pin.get(d) + c -> c), origin: NONE, reviewed: false }),
  }

  // A rule-breaking writer claims to create an id that existed before,
  // possibly dressed up as an import with any original author.
  action forge(d: int, a: int, origin: int, orig: int): bool = all {
    s.next <= MAX_ID, d == BYZANTINE, writers(s, d).contains(d), origin == NONE or s.commits.keys().contains(origin),
    val c = s.next
    record(d, c, { author: d, orig: if (origin == NONE) d else orig, anchor: s.pin.get(d), observed: Set(),
                   values: Map(a -> c), origin: origin, reviewed: false }),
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
    s' = s.with("inbox", s.inbox.union(Set(c))).with("outbox", s.outbox.setBy(d, o => o.exclude(Set(c)))),
  }

  action deliver(d: int, c: int): bool = all {
    stored(s).contains(c), not(s.applied.get(d).contains(c)), acceptable(s, d, commit(s, c)),
    s' = s.with("applied", s.applied.setBy(d, a => a.union(Set(c))))
          .with("view", s.view.setBy(d, w => w.exclude(commit(s, c).observed).union(versions(s, c)))),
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
  // less dropped tombstones, the Coverage the exact Commits it applied,
  // and `handles` the stored late Commits that the Coverage carries
  // (checked against their stored bodies). It may revoke writers and move
  // the horizon, but only past Commits that pruning already removed or the
  // Snapshot still holds.
  action cut(revoked: Set[int], h: int): bool = all {
    s.pin.get(AUTHORITY) == latest(s), s.outbox.get(AUTHORITY) == Set(),
    not(revoked.contains(AUTHORITY)),
    horizon(s, AUTHORITY) <= h, h <= latest(s) + 1,
    val k = latest(s) + 1
    val lv = live(s, AUTHORITY)
    val dropped = drops(s, lv, h)
    val snap = lv.exclude(dropped)
    val cov = s.applied.get(AUTHORITY)
    val certified = handledIn(s, cov, stored(s).exclude(cov)).exclude(cov)
    // The Commits that the previous Snapshot held, or that held only
    // dropped tombstones, and that the new Snapshot no longer holds go
    // into this Anchor's deletion plan: once the horizon passes their
    // Coverage, pruning could no longer tell they were covered.
    val held = anchorAt(s, latest(s)).snapshot.map(v => v.c)
    val plan = stored(s).filter(c =>
      (held.contains(c) or dropped.exists(v => v.c == c)) and not(snap.exists(v => v.c == c)))
    all {
      // From the Anchors the Authority still holds: none it keeps below
      // the new horizon covers or certifies a stored Commit (Anchors below
      // the old horizon were checked by the cut that moved it there).
      stored(s).forall(c => plan.contains(c) or snap.exists(v => v.c == c) or
        not(horizon(s, AUTHORITY).to(h - 1).exists(j =>
          anchorAt(s, j).coverage.contains(c) or anchorAt(s, j).handles.contains(c)))),
      s' = s.with("anchors", s.anchors.append({ snapshot: snap, coverage: cov, handles: certified,
                    writers: writers(s, AUTHORITY).exclude(revoked), horizon: h }))
            .with("deleted", s.deleted.union(plan))
            .with("coveredAt", cov.fold(s.coveredAt, (m, c) => m.put(c, k)))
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

  // Auto-import: the device that signed a late Commit (its own edit or its
  // own import) or the Authority republishes it as it is under the current
  // Anchor, while its signer and the original author it names are still
  // writers. A device never imports someone else's Commit because it
  // names that device as original author: only the Authority, which pins
  // the newest Anchor, imports Commits signed by others. The source is a stored
  // Commit, or the importer's own unpublished one (which then never needs
  // publishing). It replaces only what the edit observed and is still
  // known. Unknown status (behind the horizon) or an unresolved base needs
  // review by the author.
  action autoImport(d: int, c: int): bool = {
    val x = commit(s, c)
    all {
      s.next <= MAX_ID,
      stored(s).contains(c) or (x.author == d and s.outbox.get(d).contains(c)),
      x.author == d or d == AUTHORITY,
      statusKnown(s, d, c), x.observed.forall(v => known(s, d).contains(v) or resolved(s, d, v)),
      x.anchor < s.pin.get(d), not(handled(s, d, c)),
      writers(s, d).contains(d), writers(s, d).contains(x.orig), writers(s, d).contains(x.author),
      // A writer removed and re-added since the Commit's Anchor gets no
      // auto-import: its re-approval does not reach back to edits it
      // signed under the older Anchor. The author can review it.
      writerSince(s, d, x.orig, x.anchor), writerSince(s, d, x.author, x.anchor),
      // A device does not import twice what it already holds.
      not(s.applied.get(d).union(s.outbox.get(d)).exists(i => commit(s, i).origin == c)),
      val i = s.next
      val y = { author: d, orig: x.orig, anchor: s.pin.get(d), observed: x.observed.intersect(known(s, d)),
                values: x.values, origin: c, reviewed: false }
      all {
        wellFormed(s, d, y),
        s' = s.with("commits", s.commits.put(i, y))
              .with("outbox", s.outbox.setBy(d, ob => ob.exclude(Set(c)).union(Set(i))))
              .with("applied", s.applied.setBy(d, ap => ap.union(Set(i))))
              .with("view", s.view.setBy(d, w => w.exclude(y.observed).union(x.values.keys().map(a => { c: i, a: a }))))
              .with("next", i + 1),
      }
    }
  }

  // Reviewed recovery: an ordinary new Commit by the author of a Commit it
  // signed (kept in its local record, stored or not). The person looks at
  // the current state, so the Commit replaces the versions of those
  // artifacts that the device shows now. It is never merged with other
  // imports of the same edit.
  // The person may keep the old values or change them (`changed`): either
  // way it is the author's new decision, and covering it settles the old
  // edit.
  action review(d: int, c: int): bool = reviewWith(d, c, false)
  action reviewWith(d: int, c: int, changed: bool): bool = {
    val x = commit(s, c)
    all {
      s.next <= MAX_ID, x.author == d, x.orig == d, x.anchor < s.pin.get(d), writers(s, d).contains(d),
      val i = s.next
      val y = { author: d, orig: d, anchor: s.pin.get(d),
                observed: live(s, d).filter(v => x.values.keys().contains(v.a)),
                values: if (changed) x.values.keys().mapBy(_ => s.next) else x.values, origin: c, reviewed: true }
      all {
        wellFormed(s, d, y),
        s' = s.with("commits", s.commits.put(i, y))
              .with("outbox", s.outbox.setBy(d, ob => ob.exclude(Set(c)).union(Set(i))))
              .with("applied", s.applied.setBy(d, ap => ap.union(Set(i))))
              .with("view", s.view.setBy(d, w => w.exclude(y.observed).union(y.values.keys().map(a => { c: i, a: a }))))
              .with("revived", s.revived.union(x.values.keys()))
              .with("next", i + 1),
      }
    }
  }

  // ---- Pruning ----

  // Pruning deletes an exact set: covered Commits the current Snapshot does
  // not hold, and late Commits an Anchor certified. Unknown status keeps
  // the Commit. Only the Authority's Snapshot shares roots.
  action prune = all {
    s.pin.get(AUTHORITY) == latest(s),
    val hold = anchorAt(s, latest(s)).snapshot.map(v => v.c)
    val dels = stored(s).filter(c => not(hold.contains(c)) and handled(s, AUTHORITY, c))
    all {
      dels != Set(),
      s' = s.with("deleted", s.deleted.union(dels))
            .with("goneFirst", s.goneFirst or stored(s).exclude(dels).exists(i =>
              imports(s, i) and dels.contains(commit(s, i).origin) and genuine(s, i) and not(handledTruth(s, i)))),
    }
  }

  // The Authority may discard a late Commit whose signer or named original
  // author lost write access.
  action discard(c: int): bool = all {
    stored(s).contains(c),
    commit(s, c).anchor < latest(s), not(coveredFor(s, AUTHORITY, c)),
    not(anchorAt(s, latest(s)).snapshot.exists(v => v.c == c)),
    not(anchorAt(s, latest(s)).writers.contains(commit(s, c).orig)) or
      not(anchorAt(s, latest(s)).writers.contains(commit(s, c).author)),
    s' = s.with("deleted", s.deleted.union(Set(c))),
  }

  // The Authority adds a writer back (an explicit re-approval) in an
  // administrative Anchor that covers nothing and keeps the Snapshot.
  action readd(p: int): bool = all {
    s.pin.get(AUTHORITY) == latest(s), s.outbox.get(AUTHORITY) == Set(), s.applied.get(AUTHORITY) == Set(),
    DEVICES.contains(p), not(writers(s, AUTHORITY).contains(p)),
    val a = anchorAt(s, latest(s))
    s' = s.with("anchors", s.anchors.append({ ...a, coverage: Set(), handles: Set(), writers: a.writers.union(Set(p)) }))
          .with("pin", s.pin.set(AUTHORITY, latest(s) + 1)).with("view", s.view.set(AUTHORITY, a.snapshot)),
  }

  // Nothing happens; keeps random traces from stopping early.
  action idle = s' = s

  action step = {
    nondet d = DEVICES.oneOf()
    nondet c = s.commits.keys().oneOf()
    // Late Commits of the chosen device's view, so imports are explored
    // often enough to reach rare interleavings (0 keeps the set non-empty).
    nondet late = s.commits.keys().filter(x => commit(s, x).anchor < s.pin.get(d)).union(Set(0)).oneOf()
    nondet k = 0.to(latest(s)).oneOf()
    nondet h = horizon(s, AUTHORITY).to(latest(s) + 1).oneOf()
    val ids = s.commits.keys().map(x => commit(s, x).values.keys()).flatten()
    nondet a1 = ids.oneOf()
    nondet a2 = ids.oneOf()
    nondet del = Bool.oneOf()
    nondet origin = Set(NONE).union(s.commits.keys()).oneOf()
    nondet orig = DEVICES.oneOf()
    nondet revoked = Set(Set(), Set(2), Set(3)).oneOf()
    any {
      idle,
      write(d, Set(a1, a2), del), create(d), forge(d, a1, origin, orig), publish(d, c), deliver(d, c),
      advance(d, k), cut(revoked, h), autoImport(d, c), autoImport(d, late), reviewWith(d, late, del), prune, discard(c),
      readd(d),
    }
  }

  // ---- Ghost definitions and properties ----

  // The edit an import stands for: follow auto-import links and stop at an
  // edit or a reviewed recovery (the author's own new decision).
  pure def root(st: State, c: int): int =
    1.to(MAX_ID).fold(c, (x, _) => if (imports(st, x)) commit(st, x).origin else x)
  pure def rootAuthor(st: State, c: int): int = commit(st, root(st, c)).author
  // Every import between c and the edit it stands for carries its source
  // and copies its original author (as honest importers do), so the chain
  // stands for its root's edit and names its root's author.
  pure def genuine(st: State, c: int): bool =
    1.to(MAX_ID).fold({ x: c, ok: true }, (acc, _) => {
      val o = commit(st, acc.x).origin
      if (not(imports(st, acc.x))) acc
      else { x: o, ok: acc.ok and faithful(st, acc.x, o) and commit(st, acc.x).orig == commit(st, o).orig }
    }).ok
  pure def coveredTruth(st: State, c: int): bool = st.coveredAt.keys().contains(c)
  pure def handledTruth(st: State, x: int): bool =
    handledIn(st, st.commits.keys().filter(c => coveredTruth(st, c)), st.commits.keys()).contains(x)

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

  // What the Authority certifies is true: each Commit in `handles` is
  // carried by a covered Commit.
  val certification = 1.to(latest(s)).forall(k => anchorAt(s, k).handles.forall(x => handledTruth(s, x)))

  // The Authority never forgets what it may delete: no stored Commit is
  // covered or certified only by Anchors behind the horizon (unless the
  // Snapshot holds it).
  val noForgotten = stored(s).forall(c => anchorAt(s, latest(s)).snapshot.exists(v => v.c == c) or
    not(0.to(anchorAt(s, latest(s)).horizon - 1).exists(k =>
      anchorAt(s, k).coverage.contains(c) or anchorAt(s, k).handles.contains(c))))

  // p has held write access since Anchor k without a break. Writers that
  // were removed and added back since k owe nothing for edits under k.
  pure def writerThrough(st: State, p: int, k: int): bool =
    k.to(latest(st)).forall(j => anchorAt(st, j).writers.contains(p))
  pure def currentWriter(st: State, c: int): bool = writerThrough(st, rootAuthor(st, c), commit(st, c).anchor)

  // A deleted genuine Commit of a current writer was handled (covered, or
  // carried on by a covered import or reviewed recovery, or identical to a
  // covered import), and its values reached some covered Commit.
  pure def done(st: State, c: int): bool = and {
    handledTruth(st, c),
    st.commits.keys().exists(i => coveredTruth(st, i) and or {
      commit(st, i).values == commit(st, c).values,
      // The author decided anew in a reviewed recovery that carries c.
      commit(st, i).reviewed and handledIn(st, Set(i), st.commits.keys()).contains(c),
    }),
  }
  val noLoss = s.deleted.forall(c => not(genuine(s, c)) or not(currentWriter(s, c)) or done(s, c))

  // Every edit of a current writer stays reachable: handled, or some
  // genuine record of it (the original or an import) is still pending.
  // Each edit and each reviewed recovery (a new decision) is its own
  // obligation. It is met by a pending record that stands for it: itself,
  // an import of it, or a later reviewed recovery of it (the author's
  // newer decision). Coverage of an older edit never meets the obligation
  // of a recovery made from it.
  pure def reaches(st: State, i: int, o: int): bool =
    1.to(MAX_ID).fold({ x: i, hit: i == o }, (acc, _) =>
      if (commit(st, acc.x).origin == NONE) acc
      else { x: commit(st, acc.x).origin, hit: acc.hit or commit(st, acc.x).origin == o }).hit
  val noStranded = s.commits.keys().forall(o =>
    o == 0 or imports(s, o) or handledTruth(s, o) or
      not(writerThrough(s, commit(s, o).author, commit(s, o).anchor)) or
      s.commits.keys().exists(i => reaches(s, i, o) and genuine(s, i) and
        (DEVICES.exists(d => s.outbox.get(d).contains(i)) or stored(s).contains(i))))

  // An honest importer republishes its source as it is, copies the
  // original author, and does so only while that author and the source's
  // signer are writers of the import's Anchor. So on a chain of honest
  // imports the named original author is the real one.
  val noLaundering = s.commits.keys().forall(i => {
    val x = commit(s, i)
    not(imports(s, i)) or not(HONEST.contains(x.author)) or and {
      faithful(s, i, x.origin), x.orig == commit(s, x.origin).orig,
      anchorAt(s, x.anchor).writers.contains(x.orig),
      anchorAt(s, x.anchor).writers.contains(commit(s, x.origin).author),
    }
  })
  val origTruth = s.commits.keys().forall(c => not(genuine(s, c)) or commit(s, c).orig == rootAuthor(s, c))

  // A removed writer's re-approval does not reach back: an honest import
  // republishes only a Commit whose signer and original author no Anchor
  // removed between the Commit's Anchor and the import's.
  val noBackdatedImport = s.commits.keys().forall(i => {
    val y = commit(s, i)
    val x = commit(s, y.origin)
    not(imports(s, i)) or not(HONEST.contains(y.author)) or
      x.anchor.to(y.anchor).forall(j => anchorAt(s, j).writers.contains(x.author) and anchorAt(s, j).writers.contains(x.orig))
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

  val safety = and {
    compaction, pruning, certification, noForgotten, noLoss, noStranded, noLaundering, origTruth, epochIsolation,
    noResurrection, convergence, atomicity, noBackdatedImport,
  }

  // Reachability probes: each must be violated by simulation, which shows
  // the situation it names occurs (task spec/simulate checks them).
  // `noDistinctImports` and `noSourceGoneFirst` need about a dozen steps in
  // one order that random traces of 20 steps do not find; the example
  // `sourcePrunedBeforeOtherImportTest` reaches both and checks `safety`
  // there.
  val noGone = s.gone.keys() == Set()
  val noRevival = s.revived == Set()
  val noLatePruned = not(s.deleted.exists(c => not(coveredTruth(s, c)) and handledTruth(s, c)))
  val noUnknownLate = not(stored(s).exists(c =>
    not(coveredTruth(s, c)) and commit(s, c).anchor + 1 < anchorAt(s, latest(s)).horizon))
  val noDistinctImports = not(s.commits.keys().exists(x => s.commits.keys().exists(y =>
    x != y and imports(s, x) and imports(s, y) and genuine(s, x) and genuine(s, y) and
      commit(s, x).origin == commit(s, y).origin and commit(s, x).observed != commit(s, y).observed)))
  val noMultiArtifactCut = not(1.to(latest(s)).exists(k =>
    anchorAt(s, k).coverage.exists(c => commit(s, c).values.keys().size() > 1)))
  // An import is pruned once a cut certified its source carried, while
  // another import of that source is still stored.
  val noSourceGoneFirst = not(s.goneFirst)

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
      .then(cut(Set(), 0)).then(advance(3, 1)).then(review(3, 2)).expect(safety)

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
    deleted1.then(advance(3, 2)).then(review(3, 1))
      .expect(safety and s.revived.contains(1))

  // A writer cannot re-create a dropped artifact by claiming its old id,
  // even as a fake import.
  run forgedCreateRejectedTest =
    init.then(write(1, Set(1), true)).then(publish(1, 1)).then(cut(Set(), 0)).then(cut(Set(), 2))
      .expect(s.gone.get(1) == 2).then(advance(3, 2))
      .then(forge(3, 1, NONE, 3)).then(publish(3, 2)).then(deliver(1, 2)).fail()

  run forgedImportRejectedTest =
    init.then(create(1)).then(write(1, Set(11), true)).then(publish(1, 1)).then(publish(1, 2))
      .then(cut(Set(), 0)).then(prune).then(cut(Set(), 2))
      .expect(s.gone.get(11) == 2).then(advance(3, 2))
      .then(forge(3, 11, 1, 2)).then(publish(3, 3)).then(deliver(1, 3)).fail()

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

  // A forged import (other values, origin naming device 2's edit) does
  // not borrow device 2's authorship once its real signer is revoked.
  run forgedOriginNotImportedTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(forge(3, 1, 1, 2)).then(publish(3, 2))
      .then(cut(Set(3), 0)).then(autoImport(1, 2)).fail()

  // An import naming an original author who lost write access is not
  // imported, whoever signed it.
  run revokedOrigNotImportedTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(forge(3, 1, 1, 2)).then(publish(3, 2))
      .then(cut(Set(2), 0)).then(autoImport(1, 2)).fail()

  // Receivers accept a forged import like any Commit of its signer (they
  // never read sources), but the Authority does not certify the source it
  // names: the real edit stays late and is still imported.
  run forgedOriginNotCertifiedTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(3, 1))
      .then(forge(3, 1, 1, 2)).then(publish(3, 2)).then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).coverage == Set(2) and not(handled(s, 1, 1)))
      .then(autoImport(1, 1)).then(publish(1, 3)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1))

  // The Authority and the author import the same late creation before
  // seeing each other: both imports stay candidates.
  run doubleImportOfCreationTest =
    init.then(create(2)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(1, 1)).then(autoImport(2, 1)).then(publish(1, 2)).then(publish(2, 3)).then(deliver(1, 3))
      .then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).snapshot.filter(v => v.a == 11) == Set({ c: 2, a: 11 }, { c: 3, a: 11 }))

  // A device imports its own late edit straight from its outbox: nobody
  // reads the stale original, so it is never published.
  run unpublishedSourceImportedTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(advance(2, 1)).then(autoImport(2, 1))
      .expect(s.outbox.get(2) == Set(2)).then(publish(2, 2)).then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and not(s.inbox.contains(1)) and anchorAt(s, 2).snapshot.contains({ c: 2, a: 1 }))

  // The Authority cannot import an edit it has not seen in storage.
  run unpublishedSourceNotImportedByAuthorityTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(autoImport(1, 1)).fail()

  // A reviewed recovery is the author's own edit: a cut that replaces and
  // deletes its source before it is published changes nothing for it, and
  // the author carries it forward to the current Anchor.
  run reviewedRecoveryOutlivesSourceTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(deliver(1, 1)).then(cut(Set(), 0))
      .then(cut(Set(), 2)).then(advance(2, 2)).then(review(2, 1))
      .then(write(1, Set(1), false)).then(publish(1, 3)).then(cut(Set(), 2))
      .expect(s.deleted.contains(1))
      .then(publish(2, 2)).then(advance(2, 3)).then(review(2, 2)).then(publish(2, 4)).then(deliver(1, 4))
      .expect(safety and s.applied.get(1).contains(4))

  // Restoring an import behind the horizon whose own source was pruned:
  // receivers never read sources.
  run restoreImportOfPrunedSourceTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2)).then(deliver(1, 2)).then(cut(Set(), 0)).then(prune)
      .expect(s.deleted.contains(1))
      .then(cut(Set(), 3)).then(advance(2, 3))
      .then(review(2, 2)).then(publish(2, 3)).then(deliver(1, 3))
      .expect(safety and s.applied.get(1).contains(3))

  // Two imports of one edit replace different versions (a cut came
  // between them). Covering one certifies the source, and pruning deletes
  // it while the other import is still stored: that import is a Commit of
  // its own, and is imported again without its source.
  run sourcePrunedBeforeOtherImportTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(cut(Set(), 0)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2))
      .then(write(1, Set(1), false)).then(publish(1, 3)).then(cut(Set(), 0))
      .then(autoImport(1, 1)).then(publish(1, 4)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1) and not(handled(s, 1, 2)))
      .then(prune).expect(safety and s.deleted.contains(1) and not(s.deleted.contains(2)) and not(noSourceGoneFirst)
        and not(noDistinctImports))
      .then(autoImport(1, 2)).then(publish(1, 5)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 2))

  // Concurrent edits stay as two candidates through a cut.
  run concurrentEditsSurviveCutTest =
    init.then(write(2, Set(1), false)).then(write(3, Set(1), false)).then(publish(2, 1)).then(publish(3, 2))
      .then(deliver(1, 1)).then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 1).snapshot.filter(v => v.a == 1) == Set({ c: 1, a: 1 }, { c: 2, a: 1 }))

  // Two identical imports: a cut covers one, and the Authority certifies
  // the source and the identical twin, so pruning deletes both.
  run identicalImportCertifiedTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0))
      .then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(1, 1)).then(autoImport(2, 1))
      .then(publish(1, 2)).then(publish(2, 3))
      .then(cut(Set(), 0))
      .expect(safety and anchorAt(s, 2).handles == Set(1, 3))
      .then(prune)
      .expect(safety and s.deleted.contains(1) and s.deleted.contains(3))

  // An import of an import (3 -> 2 -> 1). Another, different import of 2
  // (5, made once 2's base was replaced) is covered: the cut certifies 2
  // and 1 but not 3, pruning deletes 1 and 2, and 3 is still imported.
  run importOfPrunedChainTest =
    init.then(write(2, Set(1), false)).then(cut(Set(), 0)).then(publish(2, 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2)).then(cut(Set(), 0)).then(advance(2, 2))
      .then(autoImport(2, 2)).then(publish(2, 3))
      .then(write(1, Set(1), false)).then(publish(1, 4)).then(cut(Set(), 0))
      .then(autoImport(1, 2)).then(publish(1, 5)).then(cut(Set(), 0))
      .expect(handled(s, 1, 2) and handled(s, 1, 1) and not(handled(s, 1, 3)))
      .then(prune).expect(s.deleted.contains(1) and s.deleted.contains(2))
      .then(autoImport(1, 3)).then(publish(1, 6)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 3))

  // A reviewed recovery replaces what the person saw: the current value
  // written by device 1. An auto-import of the same edit keeps both.
  run reviewReplacesShownVersionsTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(write(1, Set(1), false)).then(publish(1, 2))
      .then(cut(Set(), 0)).then(advance(2, 1)).then(review(2, 1))
      .expect(commit(s, 3).observed == Set({ c: 2, a: 1 }) and live(s, 2).filter(v => v.a == 1) == Set({ c: 3, a: 1 }))
      .then(publish(2, 3)).then(deliver(1, 3)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1))

  // A device reviews only edits it signed as their original author: the
  // Authority cannot review its import of device 2's edit.
  run reviewOnlyOwnEditTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(cut(Set(), 0))
      .then(autoImport(1, 1)).then(publish(1, 2)).then(cut(Set(), 0)).then(review(1, 2)).fail()

  // A removed member names device 2 as the original author of its late
  // Commit. Device 2, still on the Anchor where 3 writes, does not import
  // it (it never signed it); only the Authority could, and it already
  // knows the removal.
  action forgedLate = init.then(forge(3, 1, 0, 2)).then(publish(3, 1)).then(cut(Set(), 0)).then(advance(2, 1))
    .then(cut(Set(3), 0))
  run forgedOrigNotImportedByNamedAuthorTest = forgedLate.then(autoImport(2, 1)).fail()
  run forgedOrigNotImportedByAuthorityTest = forgedLate.then(autoImport(1, 1)).fail()

  // A reviewed recovery may change the values: the author's new decision
  // settles the old edit once it is covered.
  run reviewChangesValuesTest =
    init.then(write(2, Set(1), false)).then(publish(2, 1)).then(cut(Set(), 0)).then(advance(2, 1))
      .then(reviewWith(2, 1, true)).expect(commit(s, 2).values == Map(1 -> 2))
      .then(publish(2, 2)).then(deliver(1, 2)).then(cut(Set(), 0))
      .expect(safety and handled(s, 1, 1)).then(prune).expect(safety and s.deleted.contains(1))

  // A creation made under the Anchor just behind the horizon still has a
  // known status and is imported; one older is not.
  run creationAtHorizonImportedTest =
    init.then(create(2)).then(publish(2, 1)).then(cut(Set(), 1)).then(advance(2, 1))
      .then(autoImport(2, 1)).then(publish(2, 2)).then(deliver(1, 2)).expect(safety)
  run creationBehindHorizonNotImportedTest =
    init.then(create(2)).then(publish(2, 1)).then(cut(Set(), 0)).then(cut(Set(), 2)).then(advance(2, 2))
      .then(autoImport(2, 1)).fail()

  // A writer removed and re-added since its Commit's Anchor: the Commit is
  // not auto-imported, and the Authority may discard it.
  run backdatedImportRefusedTest =
    init.then(cut(Set(2), 0)).then(write(2, Set(1), false)).then(readd(2)).then(publish(2, 1))
      .then(autoImport(AUTHORITY, 1)).fail()
  // Its author, a writer again, can still settle it by review.
  run backdatedReviewTest =
    init.then(cut(Set(2), 0)).then(write(2, Set(1), false)).then(readd(2)).then(publish(2, 1))
      .then(advance(2, 2)).then(reviewWith(2, 1, false)).expect(safety)

}
