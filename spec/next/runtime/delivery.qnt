// Delivery of edits across a checkpoint. The owner lists an inbox, verifies
// what it listed, and publishes later; other devices keep writing meanwhile.
// A PUT, the answer to it and the owner's publication are separate steps.
//
// A checkpoint closes one inbox and leaves a receipt: which edits of that
// anchor it covers. A device whose confirmed edit was left out signs it again
// under the current anchor when the audience is the same, and asks a person
// when the audience changed, when the receipt has expired, or when the first
// send was never confirmed. A repeated edit observes only versions which are
// still live, so it can become a conflict but never replaces unseen work.
//
// Unsigned objects and edits which name an unknown version stay out of the
// checkpoint, uncovered. They never stop it.
//
// Edits 1 and 2 both observe edit 0. Edit 3 comes from a broken client.
//
// MUTANT selects a broken variant that `safety` must catch:
//   1 a confirmed edit left out of a checkpoint is only marked for review
//   2 it is dropped from the outbox without evidence
//   3 it is repeated without consulting the receipt
//   4 it is repeated for an audience nobody approved
//   5 the repeated edit observes whatever is live by then
//   6 one invalid object or missing dependency stops the checkpoint
module delivery_core {
  const MUTANT: int

  type Entry = { edit: int, at: int, obs: Set[int], approved: int }
  type Draft = {
    at: int, obs: Set[int], approved: int,
    landed: bool, sent: bool, told: bool, review: bool, checked: int
  }
  type State = {
    anchor: int, audiences: int -> int, receipts: int -> Set[int],
    drafts: int -> Draft, queued: Set[int], inbox: Set[Entry], junk: Set[int],
    scanned: int, seen: Set[Entry],
    live: Set[int], applied: Set[int],
    // Ghosts. No device reads them.
    twice: bool, refused: bool, repeated: Set[int]
  }
  type Folded = { live: Set[int], known: Set[int], taken: Set[int] }

  pure val HONEST = Set(0, 1, 2)
  pure val EDITS = Set(0, 1, 2, 3)
  pure val LAST = 4
  pure val WINDOW = 2
  pure def base(e: int): Set[int] =
    if (e == 0) Set() else if (e == 3) Set(9) else Set(0)

  var s: State

  action init = s' = {
    anchor: 0, audiences: Map(0 -> 0), receipts: Map(),
    drafts: EDITS.mapBy(_ => { at: -1, obs: Set(), approved: -1, landed: false,
      sent: false, told: false, review: false, checked: -1 }),
    queued: Set(), inbox: Set(), junk: Set(), scanned: -1, seen: Set(),
    live: Set(), applied: Set(), twice: false, refused: false, repeated: Set()
  }

  // One register transition for readers and for the checkpoint. An edit
  // waits unless every version it names is known.
  pure def replay(a: State, entries: Set[Entry]): Folded =
    0.to(3).fold({ live: a.live, known: a.applied, taken: Set() }, (f, i) =>
      val ready = entries.filter(x => x.edit == i and x.obs.subseteq(f.known))
      if (ready == Set()) f else {
        live: f.live.exclude(ready.map(x => x.obs).flatten()).union(Set(i)),
        known: f.known.union(Set(i)), taken: f.taken.union(Set(i))
      })
  pure def open(a: State): Set[Entry] = a.inbox.filter(x => x.at == a.anchor)
  pure def visible(a: State): Set[int] = replay(a, open(a)).live

  action change(e: int, d: Draft): bool =
    s' = { ...s, drafts: s.drafts.set(e, d), queued: s.queued.union(Set(e)) }

  action sign(e: int): bool = all {
    s.drafts.get(e).at < 0, e == 3 or base(e).subseteq(visible(s)),
    change(e, { ...s.drafts.get(e), at: s.anchor, obs: base(e), approved: s.audiences.get(s.anchor) })
  }
  // The request can reach storage after its inbox has closed.
  action land(e: int): bool = all {
    val d = s.drafts.get(e)
    all {
      d.at >= 0, not(d.landed),
      s' = { ...s, drafts: s.drafts.set(e, { ...d, landed: true }),
        inbox: s.inbox.union(Set({ edit: e, at: d.at, obs: d.obs, approved: d.approved })) }
    }
  }
  pure def covered(a: State, e: int, at: int): bool =
    a.receipts.keys().contains(at) and a.receipts.get(at).contains(e)
  // The answer arrives. Success is reported only for the current inbox or a
  // covered edit, exactly what the device can check at that moment. A send
  // confirmed late is looked at again before asking a person.
  action answer(e: int): bool = all {
    val d = s.drafts.get(e)
    all {
      d.landed, not(d.sent),
      s' = { ...s, drafts: s.drafts.set(e, { ...d, sent: true, review: false,
        told: d.told or d.at == s.anchor or covered(s, e, d.at) }) }
    }
  }
  pure def again(a: State, d: Draft): Draft = { ...d,
    at: a.anchor, landed: false, sent: false, review: false, checked: a.anchor,
    obs: if (MUTANT == 5) visible(a) else d.obs.intersect(visible(a))
  }
  action maintain(e: int): bool = all {
    HONEST.contains(e), s.queued.contains(e), s.drafts.get(e).at < s.anchor, s.drafts.get(e).at >= 0,
    val d = s.drafts.get(e)
    val evidence = s.receipts.keys().contains(d.at)
    val same = s.audiences.get(d.at) == s.audiences.get(s.anchor)
    if (MUTANT != 3 and covered(s, e, d.at) or MUTANT == 2)
      s' = { ...s, queued: s.queued.exclude(Set(e)) }
    else if (d.sent and not(d.review) and (evidence or MUTANT == 3) and (same or MUTANT == 4) and MUTANT != 1)
      s' = { ...s, drafts: s.drafts.set(e, again(s, d)), repeated: s.repeated.union(Set(e)) }
    else s' = { ...s, drafts: s.drafts.set(e, { ...d, review: true, checked: s.anchor }) }
  }
  // A person approved the current audience and content.
  action confirm(e: int): bool = all {
    HONEST.contains(e), s.queued.contains(e), s.drafts.get(e).review, s.drafts.get(e).checked == s.anchor,
    not(covered(s, e, s.drafts.get(e).at)), s.receipts.keys().contains(s.drafts.get(e).at),
    change(e, { ...again(s, s.drafts.get(e)), approved: s.audiences.get(s.anchor) })
  }
  action litter = s' = { ...s, junk: s.junk.union(Set(s.anchor)) }
  action list = s' = { ...s, scanned: s.anchor, seen: open(s) }
  action crash = s' = { ...s, scanned: -1, seen: Set() }

  // Publish what was listed, however long ago. `other` is a changed audience.
  action publish(other: bool): bool = all {
    s.scanned == s.anchor, s.anchor < LAST,
    val f = replay(s, s.seen)
    if (MUTANT == 6 and (s.junk.contains(s.anchor) or s.seen.exists(x => not(f.taken.contains(x.edit)))))
      s' = { ...s, refused: true }
    else s' = { ...s,
      anchor: s.anchor + 1, scanned: -1, seen: Set(), live: f.live, applied: f.known,
      audiences: s.audiences.put(s.anchor + 1, s.audiences.get(s.anchor) + (if (other) 1 else 0)),
      receipts: s.receipts.keys().filter(k => k > s.anchor - WINDOW).union(Set(s.anchor))
        .mapBy(k => if (k == s.anchor) f.taken else s.receipts.get(k)),
      twice: s.twice or f.taken.intersect(s.applied) != Set()
    }
  }

  action step = {
    nondet e = EDITS.oneOf()
    nondet other = Set(true, false).oneOf()
    any { sign(e), land(e), answer(e), maintain(e), confirm(e), litter, list, crash, publish(other), s' = s }
  }

  // An edit reported as shared is in the shared history, or its author's
  // device still holds it.
  val held = HONEST.forall(e => s.drafts.get(e).told implies
    s.applied.contains(e) or open(s).exists(x => x.edit == e) or s.queued.contains(e))
  // Once that device has looked at the current anchor, a confirmed edit is
  // on its way again. A person is asked only for a reason.
  val returned = HONEST.intersect(s.queued).forall(e =>
    val d = s.drafts.get(e)
    d.review and d.sent and d.checked == s.anchor implies
      not(s.receipts.keys().contains(d.at)) or s.audiences.get(d.at) != s.audiences.get(s.anchor))
  val once = not(s.twice)
  // Every version which disappeared was seen by an edit which replaced it.
  val replaced = s.applied.exclude(s.live).forall(v => s.applied.exists(e => base(e).contains(v)))
  val audience = s.inbox.forall(x => x.approved == s.audiences.get(x.at))
  val progress = not(s.refused)
  val clean = not(s.applied.contains(3))
  val safety = held and returned and once and replaced and audience and progress and clean

  // ---- Reachability probes (must be violated) ----
  val noReturn = s.applied.intersect(s.repeated) == Set()
  val noExpiredEvidence = HONEST.forall(e => not(s.drafts.get(e).review and not(s.receipts.keys().contains(s.drafts.get(e).at))))
  val noAudienceReview = HONEST.forall(e => not(s.drafts.get(e).sent and s.drafts.get(e).review))
  val noCutOverJunk = s.junk.forall(k => k == s.anchor)
}

module delivery {
  import delivery_core(MUTANT = 0).*

  run crossedTest = init.then(sign(0)).then(list).then(land(0)).then(answer(0))
    .expect(s.drafts.get(0).told).then(publish(false)).expect(safety and s.live == Set())
    .then(maintain(0)).then(land(0)).then(list).then(publish(false))
    .expect(safety and s.live == Set(0) and s.repeated == Set(0))
  run receivedTest = init.then(sign(0)).then(land(0)).then(list).then(publish(false))
    .then(answer(0)).then(maintain(0)).expect(safety and s.queued == Set() and s.live == Set(0))
  run changedAudienceTest = init.then(sign(0)).then(list).then(land(0)).then(answer(0)).then(publish(true))
    .then(maintain(0)).expect(safety and s.drafts.get(0).review)
    .then(confirm(0)).then(land(0)).then(list).then(publish(false)).expect(safety and s.live == Set(0))
  // A replacement won the race. The late edit stays beside it.
  run lateConflictTest = init.then(sign(0)).then(land(0)).then(sign(1)).then(sign(2)).then(land(2))
    .then(list).then(land(1)).then(answer(1)).then(publish(false)).expect(s.live == Set(2))
    .then(maintain(1)).then(land(1)).then(list).then(publish(false)).expect(safety and s.live == Set(1, 2))
  run unconfirmedTest = init.then(sign(0)).then(list).then(publish(false)).then(land(0))
    .then(maintain(0)).expect(safety and s.drafts.get(0).review and s.repeated == Set())
  run expiredTest = init.then(sign(0)).then(land(0)).then(list).then(publish(false)).then(answer(0))
    .then(list).then(publish(false)).then(list).then(publish(false))
    .then(maintain(0)).expect(safety and s.drafts.get(0).review).then(confirm(0)).fail()
  run quarantineTest = init.then(litter).then(sign(3)).then(land(3)).then(sign(0)).then(land(0))
    .then(list).then(publish(false)).expect(safety and s.live == Set(0))
  run closedInboxTest = init.then(list).then(publish(false)).then(publish(false)).fail()
}
module delivery_reviewOnly { import delivery_core(MUTANT = 1).* }
module delivery_drop { import delivery_core(MUTANT = 2).* }
module delivery_noReceipt { import delivery_core(MUTANT = 3).* }
module delivery_anyAudience { import delivery_core(MUTANT = 4).* }
module delivery_observeAll { import delivery_core(MUTANT = 5).* }
module delivery_blocked { import delivery_core(MUTANT = 6).* }
