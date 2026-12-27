// `previous` across a reader addition (spec/next/README.md, Read view,
// merge and the working copy). A Snapshot candidate of a `text` or
// `dotenv` artifact keeps the version it replaced (`previous`, with its
// material and DEK) as the base of a three-way merge. A reader added at an
// Anchor gets that Anchor's Snapshot and everything after it, so a
// `previous` there could hand it a value from before it joined.
//
// The rule: the Anchor that adds a reader writes every candidate with
// `previous = null`, and a later cut sets `previous` only for a candidate
// that replaced a version the newest reader-adding Anchor's Snapshot held
// as current, or one accepted after it: a value every reader already got. Commits made under an Anchor are encrypted to that Anchor's
// readers (a reader addition rotates the pack key), so a Commit written
// before the reader joined is readable to it only once a cut takes it into
// a Snapshot as a current value.
//
// One Authority cuts. Writers may write under any Anchor (a late Commit
// from a device offline on an old one). Versions are ids from 1; artifact
// ids 1 and 2 start with versions 1 and 2 at Anchor 0.
module next_history {
  type Candidate = { cur: int, prev: int }
  type Anchor = { readers: Set[int], cand: int -> Candidate, joinedAt: int }
  type Version = { art: int, under: int, replaces: int }
  type State = {
    anchors: List[Anchor],
    versions: int -> Version,
    covered: Set[int],
    // Ghost: the Anchor whose Snapshot first held each version as current.
    acc: int -> int,
    next: int,
  }

  pure val ARTIFACTS = Set(1, 2)
  pure val DEVICES = Set(1, 2, 3)
  pure val NONE = -1
  pure val MAX_ANCHORS = 6
  pure val MAX_VERSIONS = 12

  var s: State

  action init = s' = {
    anchors: [{ readers: Set(1), cand: Map(1 -> { cur: 1, prev: NONE }, 2 -> { cur: 2, prev: NONE }), joinedAt: 0 }],
    versions: Map(1 -> { art: 1, under: 0, replaces: NONE }, 2 -> { art: 2, under: 0, replaces: NONE }),
    covered: Set(1, 2),
    acc: Map(1 -> 0, 2 -> 0),
    next: 3,
  }

  pure def last(st: State): int = st.anchors.length() - 1
  pure def at(st: State, k: int): Anchor = st.anchors[k]

  // A writer on Anchor k edits an artifact; its Commit replaces the
  // version that Anchor's Snapshot shows.
  action write(k: int, art: int): bool = all {
    s.next <= MAX_VERSIONS, 0 <= k, k <= last(s),
    s' = s.with("versions", s.versions.put(s.next, { art: art, under: k, replaces: at(s, k).cand.get(art).cur }))
          .with("next", s.next + 1),
  }

  // A cut takes every Commit not yet covered. Per artifact the newest
  // one wins (conflicts are another model's subject); the others are
  // covered as losers. `added` are the readers this Anchor adds.
  action cut(added: Set[int]): bool = all {
    s.anchors.length() < MAX_ANCHORS,
    val x = at(s, last(s))
    val id = last(s) + 1
    val fresh = s.versions.keys().exclude(s.covered)
    val joinedAt = if (added.subseteq(x.readers)) x.joinedAt else id
    val cand = ARTIFACTS.mapBy(art => {
      val mine = fresh.filter(v => s.versions.get(v).art == art)
      if (mine == Set()) {
        if (joinedAt == id) { cur: x.cand.get(art).cur, prev: NONE } else x.cand.get(art)
      } else {
        val w = mine.fold(0, (m, v) => if (v > m) v else m)
        val r = s.versions.get(w).replaces
        val shown = s.acc.get(r) >= joinedAt or at(s, joinedAt).cand.get(art).cur == r
        { cur: w, prev: if (joinedAt < id and shown) r else NONE }
      }
    })
    s' = s.with("anchors", s.anchors.append({ readers: x.readers.union(added), cand: cand, joinedAt: joinedAt }))
          .with("covered", s.covered.union(fresh))
          .with("acc", ARTIFACTS.fold(s.acc, (m, art) =>
            if (m.keys().contains(cand.get(art).cur)) m else m.put(cand.get(art).cur, id))),
  }

  action idle = s' = s

  action step = {
    nondet k = 0.to(last(s)).oneOf()
    nondet art = ARTIFACTS.oneOf()
    nondet added = Set(Set(), Set(2), Set(3)).oneOf()
    any { idle, write(k, art), cut(added) }
  }

  // ---- Properties ----

  // The Anchor that added reader d.
  pure def joined(st: State, d: int): int =
    0.to(last(st)).fold(NONE, (j, k) => if (j == NONE and at(st, k).readers.contains(d)) k else j)
  // What reader d can decrypt: the current and previous values of every
  // Snapshot from the Anchor that added it, and every Commit made under
  // an Anchor whose readers include it.
  pure def readable(st: State, d: int): Set[int] =
    0.to(last(st)).filter(k => at(st, k).readers.contains(d)).map(k => {
      val c = at(st, k).cand
      ARTIFACTS.map(art => c.get(art).cur).union(ARTIFACTS.map(art => c.get(art).prev).exclude(Set(NONE)))
        .union(st.versions.keys().filter(v => st.versions.get(v).under == k))
    }).flatten()
  // A version replaced before Anchor j: current in an earlier Snapshot,
  // not current in Snapshot j.
  pure def replacedBefore(st: State, v: int, j: int): bool = and {
    st.acc.keys().contains(v), st.acc.get(v) < j,
    not(ARTIFACTS.exists(art => at(st, j).cand.get(art).cur == v)),
  }
  // historyClosed: a reader never decrypts a value that was replaced
  // before the Anchor that added it.
  val historyClosed = DEVICES.forall(d => joined(s, d) == NONE or
    readable(s, d).forall(v => not(replacedBefore(s, v, joined(s, d)))))
  val safety = historyClosed

  // Probes (each must be violated): a merge base after a reader joined,
  // and a late Commit from before a reader addition taken in after it.
  val noPreviousAfterJoin = 1.to(last(s)).forall(k => at(s, k).joinedAt == 0 or
    ARTIFACTS.forall(art => at(s, k).cand.get(art).prev == NONE))
  val noLateAcrossJoin = not(s.versions.keys().exists(v =>
    s.acc.keys().contains(v) and at(s, s.acc.get(v)).joinedAt > s.versions.get(v).under))

  // ---- Examples ----

  // Adding a reader drops `previous`, so the reader never gets the value
  // the current one replaced.
  run joinDropsPreviousTest =
    init.then(write(0, 1)).then(cut(Set())).expect(at(s, 1).cand.get(1) == { cur: 3, prev: 1 })
      .then(cut(Set(2))).expect(at(s, 2).cand.get(1) == { cur: 3, prev: NONE } and historyClosed)

  // An edit after the join keeps its base: the replaced value was current
  // when the reader joined, so the reader already held it.
  run previousAfterJoinTest =
    init.then(cut(Set(2))).then(write(1, 1)).then(cut(Set()))
      .expect(at(s, 2).cand.get(1) == { cur: 3, prev: 1 } and historyClosed and not(noPreviousAfterJoin))

  // An edit made under the Anchor before the join and taken in by the
  // joining cut: its base was replaced before the join, so no `previous`.
  run editAtJoinTest =
    init.then(write(0, 1)).then(cut(Set(2))).expect(at(s, 1).cand.get(1) == { cur: 3, prev: NONE } and historyClosed)

  // A late Commit made on Anchor 0 and covered after the join: current,
  // so readable, but its base was replaced before the join and stays out.
  run lateAcrossJoinTest =
    init.then(write(0, 1)).then(cut(Set())).then(cut(Set(2))).then(write(0, 1)).then(cut(Set()))
      .expect(at(s, 3).cand.get(1) == { cur: 4, prev: NONE } and historyClosed and not(noLateAcrossJoin))
}
