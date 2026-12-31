// A control whose PUT was given up can still land. The owner reads its slot
// back, sees nothing, and goes on. The request reaches storage later.
//
// The owner remembers every control it signed for a slot which is still open
// (an attempt), with the re-encrypted stream that control makes live. When
// the control appears on the verified chain the attempt completes its work.
// An attempt whose slot another control took is forgotten.
//
// Stream 0 is the original body, 1 and 2 are re-encrypted copies. Device 0
// is the owner, device 1 the recovery device which can take over.
//
// MUTANT selects a broken variant that `safety` must catch:
//   1 the owner forgets a control it once read back as absent
//   2 the owner calls its own earlier control a fork
//   3 the owner discards an unused copy which an attempt can still publish
//   4 the former owner discards its copies without following the chain
module landing_core {
  const MUTANT: int

  type Control = { id: int, num: int, by: int, copy: int }
  type State = {
    // Storage: the accepted chain, requests on their way, streams present.
    chain: List[Control], sending: Set[Control], present: Set[int],
    // The owner's journal.
    pinned: int, proposal: Set[Control], attempts: Set[Control],
    copy: int, source: int, discarded: Set[int], locked: bool,
    // An edit in the open inbox replaced the file.
    superseded: bool, ids: int, copies: int
  }
  pure val ORIGINAL = 0
  pure val LAST = 4
  pure val NONE = { id: -1, num: 0, by: 0, copy: -1 }
  var s: State

  pure def bodyOf(chain: List[Control]): int =
    chain.foldl(ORIGINAL, (live, c) => if (c.copy >= 0) c.copy else live)
  pure def isOwner(a: State): bool = a.chain.slice(0, a.pinned).select(c => c.by == 1) == List()
  pure def current(a: State): bool = a.pinned == a.chain.length() and a.proposal == Set()

  action init = s' = {
    chain: List(), sending: Set(), present: Set(ORIGINAL),
    pinned: 0, proposal: Set(), attempts: Set(), copy: -1, source: -1,
    discarded: Set(), locked: false, superseded: false, ids: 0, copies: 0
  }

  // The verified chain reached this control: finish what it published.
  pure def accept(a: State, c: Control): State =
    val mine = a.proposal.union(a.attempts).exists(x => x.id == c.id)
    { ...a, pinned: c.num, proposal: Set(), superseded: false,
      attempts: a.attempts.filter(x => x.num > c.num),
      copy: if (mine and c.copy >= 0 and c.copy == a.copy) -1 else a.copy }

  action follow = all {
    s.proposal == Set(), s.pinned < s.chain.length(),
    s' = accept(s, s.chain[s.pinned])
  }
  action reencrypt = all {
    current(s), isOwner(s), s.copy < 0, s.copies < 2,
    s' = { ...s, copy: s.copies + 1, source: bodyOf(s.chain), copies: s.copies + 1,
      present: s.present.union(Set(s.copies + 1)) }
  }
  action propose(withCopy: bool): bool = all {
    current(s), isOwner(s), s.pinned < LAST, s.ids < 6,
    not(withCopy) or s.copy >= 0 and s.source == bodyOf(s.chain) and not(s.superseded),
    val c = { id: s.ids, num: s.pinned + 1, by: 0, copy: if (withCopy) s.copy else -1 }
    s' = { ...s, proposal: Set(c), sending: s.sending.union(Set(c)), ids: s.ids + 1 }
  }
  // Creation in an occupied slot is refused, a retry has the same bytes.
  action land(i: int): bool = all {
    s.sending.exists(x => x.id == i),
    val c = s.sending.fold(NONE, (found, x) => if (x.id == i) x else found)
    s' = { ...s, sending: s.sending.exclude(Set(c)),
      chain: if (c.num == s.chain.length() + 1) s.chain.append(c) else s.chain }
  }
  action readBack = all {
    s.proposal != Set(), not(s.locked),
    val c = s.proposal.fold(NONE, (_, x) => x)
    if (s.chain.length() < c.num)
      s' = { ...s, proposal: Set(),
        attempts: if (MUTANT == 1) s.attempts else s.attempts.union(Set(c)) }
    else {
      val found = s.chain[c.num - 1]
      val known = found.id == c.id or found.by != 0 or
        (MUTANT != 2 and s.attempts.exists(x => x.id == found.id))
      s' = if (known) accept(s, found) else { ...s, locked: true }
    }
  }
  action takeOver = all {
    s.chain.select(c => c.by == 1) == List(), s.chain.length() < LAST, s.ids < 6,
    s' = { ...s, chain: s.chain.append({ id: s.ids, num: s.chain.length() + 1, by: 1, copy: -1 }),
      ids: s.ids + 1 }
  }
  action supersede = s' = { ...s, superseded: true }

  // An unpublished copy whose source is gone is waste, unless a control on
  // its way can still make it live.
  action discard = all {
    s.proposal == Set(), s.copy >= 0,
    or {
      all { current(s), isOwner(s), or { s.source != bodyOf(s.chain), s.superseded } },
      all { not(isOwner(s)), current(s) },
      all { MUTANT == 4, s.chain.select(c => c.by == 1) != List() }
    },
    MUTANT == 3 or MUTANT == 4 or not(s.attempts.exists(x => x.copy == s.copy)),
    s' = { ...s, discarded: s.discarded.union(Set(s.copy)), copy: -1 }
  }
  action erase(k: int): bool = all {
    s.discarded.contains(k),
    s' = { ...s, present: s.present.exclude(Set(k)), discarded: s.discarded.exclude(Set(k)) }
  }
  // The signed plans retire every body the verified chain has replaced.
  pure def replaced(chain: List[Control]): Set[int] =
    chain.foldl({ live: ORIGINAL, gone: Set() }, (f, c) =>
      if (c.copy >= 0) { live: c.copy, gone: f.gone.union(Set(f.live)) } else f).gone
  action prune = all {
    current(s), s' = { ...s, present: s.present.exclude(replaced(s.chain)) }
  }
  action step = {
    nondet withCopy = Set(true, false).oneOf()
    nondet i = 0.to(5).oneOf()
    nondet k = Set(1, 2).oneOf()
    any { follow, reencrypt, propose(withCopy), land(i), readBack, takeOver, supersede, discard, erase(k), prune, s' = s }
  }

  val readable = s.present.contains(bodyOf(s.chain))
  val unlocked = not(s.locked)
  val safety = readable and unlocked

  // ---- Reachability probes (must be violated) ----
  val noLateLanding = not(s.pinned < s.chain.length() and s.attempts.exists(x => x.num == s.pinned + 1
    and x.id == s.chain[s.pinned].id and x.copy >= 0))
  val noOwnConflict = not(s.proposal.exists(c => s.chain.length() >= c.num
    and s.chain[c.num - 1].id != c.id and s.chain[c.num - 1].by == 0))
  val noCollected = s.present.contains(ORIGINAL)
  val noWasteErased = not(s.copies > 0 and s.copy < 0 and not(s.present.contains(1)) and bodyOf(s.chain) != 1)
}

module landing {
  import landing_core(MUTANT = 0).*

  run lateCopyTest = init.then(reencrypt).then(propose(true)).then(readBack)
    .expect(s.attempts.size() == 1).then(land(0)).then(follow).then(discard).fail()
  run lateCopyKeptTest = init.then(reencrypt).then(propose(true)).then(readBack).then(land(0)).then(follow)
    .then(prune).expect(safety and bodyOf(s.chain) == 1 and s.present == Set(1))
  run ownEarlierControlTest = init.then(reencrypt).then(propose(true)).then(readBack).then(land(0))
    .then(propose(false)).fail()
  run raceAtNextSlotTest = init.then(propose(false)).then(readBack)
    .then(propose(false)).then(land(0)).then(readBack).expect(safety and s.pinned == 1)
  run supersededCopyWaitsTest = init.then(reencrypt).then(propose(true)).then(readBack)
    .then(supersede).then(discard).fail()
  run handoverTest = init.then(reencrypt).then(propose(true)).then(readBack).then(land(0)).then(takeOver)
    .then(discard).fail()
  run lostSlotTest = init.then(reencrypt).then(propose(true)).then(readBack).then(takeOver).then(follow)
    .then(discard).then(erase(1)).expect(safety and s.present == Set(0))
}
module landing_forget { import landing_core(MUTANT = 1).* }
module landing_fork { import landing_core(MUTANT = 2).* }
module landing_discardEarly { import landing_core(MUTANT = 3).* }
module landing_formerOwner { import landing_core(MUTANT = 4).* }
