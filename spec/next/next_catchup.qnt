// Catching up (keys.md, Catching up): the one way a device moves its pin.
// Within a term it follows the Anchor's skip links (the Anchors at
// seq - 1, - 2, - 4, ... of the same term, computed by the Authority from
// its own chain) greedily down to its pin's seq; across terms it walks to
// the term's first Anchor and then to the Anchor that one continues from.
// Where it lands decides: its own pin (accept), another Anchor at the
// pin's position (a fork, reported), or not the pin's term and seq at all
// (the new chain does not contain the pin: a base that skips the pin,
// shown to a person). Membership is left to next_keys (`catchUp`); this
// model checks the chain walk itself.
//
// The Authority may equivocate (a restored backup signs a second Anchor at
// a position) and a later term may continue from an Anchor older than a
// device's pin (a stale base). Ghost state: `ancestor` follows `previous`
// links over the full record map, which no device reads.
//
// MUTANT selects a broken variant that `safety` must catch:
//   1 the device compares only the position it lands on, not the Anchor
//   2 the Authority takes skip targets from storage (the first Anchor
//     stored at that position), not from its own chain
//   3 the device may jump below its pin and accepts any landing in its
//     pin's term at or below the pin's seq
module next_catchup_core {
  const MUTANT: int

  type Anchor = { term: int, seq: int, prev: int, skips: List[int] }
  type Result = { device: int, pin: int, target: int, outcome: int, hops: int }
  type State = {
    anchors: int -> Anchor,
    next: int,
    top: int,                     // newest term
    pin: int -> int,
    results: Set[Result],         // ghost: every walk and its outcome
  }

  pure val DEVICES = Set(1, 2)
  pure val MAX_SEQ = 12
  pure val MAX_TERM = 3
  pure val POW = [1, 2, 4, 8]
  pure val MAX_HOPS = 40
  pure val ACCEPT = 1
  pure val FORK = 2
  pure val REVIEW = 3

  var s: State

  action init = s' = {
    anchors: Map(0 -> { term: 0, seq: 0, prev: -1, skips: [] }),
    next: 1, top: 0, pin: DEVICES.mapBy(_ => 0), results: Set(),
  }

  // The ancestor of `id` at `seq` in id's own term, by `previous` links.
  def ancestorAt(st: State, id: int, seq: int): int =
    0.to(MAX_SEQ).fold(id, (cur, _) =>
      val a = st.anchors.get(cur)
      if (a.seq > seq and a.prev >= 0 and st.anchors.get(a.prev).term == a.term) a.prev else cur)

  // The first stored Anchor at (term, seq): what MUTANT 2 links to.
  def storedAt(st: State, term: int, seq: int): int =
    st.anchors.keys().fold(st.next, (best, k) =>
      val a = st.anchors.get(k)
      if (a.term == term and a.seq == seq and k < best) k else best)

  def skipsFor(st: State, parent: int, term: int, seq: int): List[int] =
    POW.foldl([], (acc, p) =>
      if (p > seq) acc
      else acc.append(if (MUTANT == 2) storedAt(st, term, seq - p) else ancestorAt(st, parent, seq - p)))

  // The Authority signs the next Anchor of the current term on top of
  // `parent`: its newest, or an older one after restoring a backup.
  action issue(parent: int): bool = {
    val p = s.anchors.get(parent)
    all {
      p.term == s.top, p.seq < MAX_SEQ,
      s' = s.with("anchors", s.anchors.put(s.next,
             { term: p.term, seq: p.seq + 1, prev: parent, skips: skipsFor(s, parent, p.term, p.seq + 1) }))
            .with("next", s.next + 1),
    }
  }

  // A new term's first Anchor continues from `base`: the newest Anchor of
  // the old term, or an older one (a stale base).
  action handover(base: int): bool = all {
    s.top < MAX_TERM,
    s' = s.with("anchors", s.anchors.put(s.next, { term: s.top + 1, seq: 0, prev: base, skips: [] }))
          .with("next", s.next + 1).with("top", s.top + 1),
  }

  // One greedy hop toward `goal` in cur's term: the skip that lands
  // lowest but not below the goal (MUTANT 3: the lowest skip at all).
  def hop(st: State, cur: int, goal: int): int = {
    val a = st.anchors.get(cur)
    a.skips.foldl(cur, (best, k) =>
      val b = st.anchors.get(k)
      if ((MUTANT == 3 or b.seq >= goal) and b.seq < st.anchors.get(best).seq) k else best)
  }

  type Walk = { cur: int, hops: int }
  def walk(st: State, pin: int, target: int): Walk = {
    val pa = st.anchors.get(pin)
    1.to(MAX_HOPS).fold({ cur: target, hops: 0 }, (w, _) =>
      val a = st.anchors.get(w.cur)
      if (a.term > pa.term and a.seq > 0) { cur: hop(st, w.cur, 0), hops: w.hops + 1 }
      else if (a.term > pa.term and a.prev >= 0) { cur: a.prev, hops: w.hops + 1 }
      else if (a.term == pa.term and a.seq > pa.seq) { cur: hop(st, w.cur, pa.seq), hops: w.hops + 1 }
      else w)
  }

  def outcome(st: State, pin: int, landed: int): int = {
    val pa = st.anchors.get(pin)
    val la = st.anchors.get(landed)
    if (la.term == pa.term and la.seq == pa.seq)
      if (landed == pin or MUTANT == 1) ACCEPT else FORK
    else if (MUTANT == 3 and la.term == pa.term and la.seq < pa.seq) ACCEPT
    else REVIEW
  }

  def later(st: State, a: int, b: int): bool = {
    val x = st.anchors.get(a)
    val y = st.anchors.get(b)
    x.term > y.term or (x.term == y.term and x.seq > y.seq)
  }

  // A device fetches a newer Anchor by name and walks back to its pin.
  action sync(d: int, target: int): bool = {
    val pin = s.pin.get(d)
    val w = walk(s, pin, target)
    val o = outcome(s, pin, w.cur)
    all {
      later(s, target, pin),
      s' = s.with("pin", if (o == ACCEPT) s.pin.set(d, target) else s.pin)
            .with("results", s.results.union(Set({ device: d, pin: pin, target: target, outcome: o, hops: w.hops }))),
    }
  }

  action step = {
    nondet a = s.anchors.keys().oneOf()
    nondet d = DEVICES.oneOf()
    any { issue(a), handover(a), sync(d, a), s' = s }
  }

  // ---- Ghost properties ----

  def ancestor(st: State, a: int, b: int): bool =
    0.to(MAX_SEQ * (MAX_TERM + 1)).fold(b, (cur, _) =>
      if (cur == a or cur < 0) cur else st.anchors.get(cur).prev) == a

  def bitlen(k: int): int = POW.foldl(0, (n, p) => if (k >= p) n + 1 else n)

  // Accepting moves the pin only to a descendant of it.
  val sound = s.results.forall(r => r.outcome == ACCEPT implies ancestor(s, r.pin, r.target))
  // Every descendant is accepted: no false fork or review.
  val complete = s.results.forall(r => ancestor(s, r.pin, r.target) implies r.outcome == ACCEPT)
  // A fork is reported only with two Anchors at the pin's position.
  val forkTrue = s.results.forall(r => r.outcome == FORK implies
    s.anchors.keys().exists(k => k != r.pin and s.anchors.get(k).term == s.anchors.get(r.pin).term
                                  and s.anchors.get(k).seq == s.anchors.get(r.pin).seq))
  // Within a term, k missed Anchors take at most ⌊log₂ k⌋ + 1 records.
  val bounded = s.results.forall(r =>
    val t = s.anchors.get(r.target)
    val p = s.anchors.get(r.pin)
    if (t.term == p.term) r.hops <= bitlen(t.seq - p.seq)
    else r.hops <= (t.term - p.term) * (bitlen(MAX_SEQ) + 1) + bitlen(MAX_SEQ))

  val safety = sound and complete and forkTrue and bounded

  // ---- Reachability probes (must be violated) ----
  val noFork = s.results.forall(r => r.outcome != FORK)
  val noReview = s.results.forall(r => r.outcome != REVIEW)
  val noLongJump = s.results.forall(r => not(r.outcome == ACCEPT
    and s.anchors.get(r.target).term == s.anchors.get(r.pin).term
    and s.anchors.get(r.target).seq - s.anchors.get(r.pin).seq >= 5))
  val noCrossTerm = s.results.forall(r => not(r.outcome == ACCEPT
    and s.anchors.get(r.target).term >= s.anchors.get(r.pin).term + 2))
}

module next_catchup {
  import next_catchup_core(MUTANT = 0).*

  // Eleven Anchors behind: 11 = 8 + 2 + 1, three records.
  run longJumpTest = init
    .then(issue(0)).then(issue(1)).then(issue(2)).then(issue(3)).then(issue(4)).then(issue(5))
    .then(issue(6)).then(issue(7)).then(issue(8)).then(issue(9)).then(issue(10))
    .then(sync(1, 11))
    .expect(s.pin.get(1) == 11 and s.results.forall(r => r.hops == 3) and safety)

  // A restored backup signs a second seq 2; a device pinned on the first
  // one lands on its own position on the other branch and reports a fork.
  run forkTest = init
    .then(issue(0)).then(issue(1)).then(sync(1, 2))
    .then(issue(1)).then(issue(3)).then(issue(4)).then(sync(1, 5))
    .expect(s.pin.get(1) == 2 and s.results.exists(r => r.outcome == FORK) and safety)

  // A new term that continues from an Anchor older than the pin does not
  // contain the pin: review, never accept.
  run staleBaseTest = init
    .then(issue(0)).then(issue(1)).then(sync(1, 2))
    .then(handover(1)).then(issue(3)).then(sync(1, 4))
    .expect(s.pin.get(1) == 2 and s.results.exists(r => r.outcome == REVIEW) and safety)

  // Two handovers later the device still reaches its pin.
  run crossTermTest = init
    .then(issue(0)).then(sync(1, 1)).then(issue(1)).then(handover(2)).then(issue(3))
    .then(handover(4)).then(issue(5)).then(issue(6)).then(sync(1, 7))
    .expect(s.pin.get(1) == 7 and safety)
}

module next_catchup_landOnly { import next_catchup_core(MUTANT = 1).* }
module next_catchup_storedSkips { import next_catchup_core(MUTANT = 2).* }
module next_catchup_overshoot { import next_catchup_core(MUTANT = 3).* }
