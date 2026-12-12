// Trust plane of the next protocol (spec/next/README.md) for one scope.
// Root signers appoint a scope Authority with a Grant; the Authority signs
// a chain of Anchors in its term. Devices verify each step against their
// own pin. Storage has no compare-and-swap, a restored backup can make an
// Authority sign two Anchors at one position, and a device may be lost.
//
// Members are abstract principals 1..4. Devices 1..3 can sign; 9 is the
// Recovery Code, which signs as a Root member but pins nothing.
module next_authority {
  type Grant = { term: int, authority: int, base: int, recoveryOnly: bool }
  type Anchor = { grant: int, seq: int, prev: int, members: Set[int], reapproved: Set[int] }
  type State = {
    grants: int -> Grant,
    anchors: int -> Anchor,
    issued: int -> int,
    backup: int -> int,
    pin: int -> int,
    revoked: int -> Set[int],
    reviewed: int -> Set[int],
    halted: int -> int,
    lost: Set[int],
    nextAnchor: int,
    nextGrant: int,
  }

  pure val DEVICES = Set(1, 2, 3)
  pure val RECOVERY = 9
  pure val ROOT = Set(1, 2, RECOVERY)
  pure val THRESHOLD = 1
  pure val MEMBERS = Set(1, 2, 3, 4)
  pure val MAX_ANCHOR = 6
  pure val MAX_GRANT = 3
  pure val EMERGENCY = -1
  pure val DEPTH = 8

  var s: State

  action init = s' = {
    grants: Map(0 -> { term: 1, authority: 1, base: EMERGENCY, recoveryOnly: false }),
    anchors: Map(0 -> { grant: 0, seq: 0, prev: -1, members: MEMBERS, reapproved: MEMBERS }),
    issued: DEVICES.mapBy(d => if (d == 1) 0 else -1),
    backup: DEVICES.mapBy(d => if (d == 1) 0 else -1),
    pin: DEVICES.mapBy(_ => 0),
    revoked: DEVICES.mapBy(_ => Set()),
    reviewed: DEVICES.mapBy(_ => Set()),
    halted: DEVICES.mapBy(_ => 0),
    lost: Set(),
    nextAnchor: 1,
    nextGrant: 1,
  }

  pure def anchor(st: State, x: int): Anchor = st.anchors.get(x)
  pure def term(st: State, x: int): int = st.grants.get(anchor(st, x).grant).term
  pure def ancestors(st: State, x: int): Set[int] =
    1.to(DEPTH).fold(Set(x), (acc, _) =>
      acc.union(acc.map(a => anchor(st, a).prev).filter(p => p >= 0)))
  pure def maxTerm(st: State): int = st.grants.keys().fold(0, (m, g) =>
    if (st.grants.get(g).term > m) st.grants.get(g).term else m)

  // The Authority extends its own last issued Anchor. Losing its issued
  // state to a restored backup makes it sign a second Anchor at one seq.
  action issue(a: int, removed: Set[int], added: Set[int]): bool = all {
    s.nextAnchor <= MAX_ANCHOR, not(s.lost.contains(a)), s.issued.get(a) >= 0,
    val last = s.issued.get(a)
    val x = anchor(s, last)
    all {
      open(s, a, last), term(s, last) >= term(s, s.pin.get(a)),
      s.grants.get(x.grant).authority == a,
      val id = s.nextAnchor
      s' = s.with("anchors", s.anchors.put(id, { grant: x.grant, seq: x.seq + 1, prev: last,
                    members: x.members.exclude(removed).union(added), reapproved: added }))
            .with("issued", s.issued.set(a, id)).with("nextAnchor", id + 1),
    }
  }

  action saveBackup(a: int): bool = all { s' = s.with("backup", s.backup.set(a, s.issued.get(a))) }
  action restoreBackup(a: int): bool = all {
    s.backup.get(a) != s.issued.get(a),
    s' = s.with("issued", s.issued.set(a, s.backup.get(a))),
  }

  action lose(d: int): bool = all { not(s.lost.contains(d)), s' = s.with("lost", s.lost.union(Set(d))) }

  def signers(signing: Set[int]): bool = and {
    signing.subseteq(ROOT), signing.size() >= THRESHOLD,
    signing.intersect(s.lost) == Set(),
  }

  // Normal handover: the signers bring their pins and the Grant continues
  // from the newest of them, which must descend every other one. A Grant
  // signed by the Recovery Code alone can name any published base: nothing
  // vouches for it, so devices accept it only through review.
  action normalGrant(signing: Set[int], b: int, base: int): bool = all {
    s.nextAnchor <= MAX_ANCHOR, s.nextGrant <= MAX_GRANT, signers(signing),
    DEVICES.contains(b), not(s.lost.contains(b)),
    val pinned = signing.intersect(DEVICES).map(d => s.pin.get(d))
    all {
      s.anchors.keys().contains(base),
      pinned == Set() or pinned.contains(base), pinned.forall(p => ancestors(s, base).contains(p)),
      val g = s.nextGrant
      val id = s.nextAnchor
      val x = anchor(s, base)
      s' = s.with("grants", s.grants.put(g, { term: maxTerm(s) + 1, authority: b, base: base,
                    recoveryOnly: signing.intersect(DEVICES) == Set() }))
            .with("anchors", s.anchors.put(id, { grant: g, seq: 0, prev: base, members: x.members, reapproved: Set() }))
            .with("issued", s.issued.set(b, id)).with("nextGrant", g + 1).with("nextAnchor", id + 1),
    }
  }

  // Emergency recovery: no base is trusted, so the first Anchor of the new
  // term lists its whole membership as explicitly approved again.
  action emergencyGrant(signing: Set[int], b: int, members: Set[int]): bool = all {
    s.nextAnchor <= MAX_ANCHOR, s.nextGrant <= MAX_GRANT, signers(signing),
    DEVICES.contains(b), not(s.lost.contains(b)), members.contains(b),
    val g = s.nextGrant
    val id = s.nextAnchor
    s' = s.with("grants", s.grants.put(g, { term: maxTerm(s) + 1, authority: b, base: EMERGENCY,
                    recoveryOnly: signing.intersect(DEVICES) == Set() }))
          .with("anchors", s.anchors.put(id, { grant: g, seq: 0, prev: -1, members: members, reapproved: members }))
          .with("issued", s.issued.set(b, id)).with("nextGrant", g + 1).with("nextAnchor", id + 1),
  }

  pure def follows(st: State, pinned: int, x: int): bool = {
    val p = anchor(st, pinned)
    val y = anchor(st, x)
    val g = st.grants.get(y.grant)
    or {
      y.grant == p.grant and y.prev == pinned and y.seq == p.seq + 1,
      g.term > term(st, pinned) and y.seq == 0 and not(g.recoveryOnly) and
        (g.base == EMERGENCY or ancestors(st, y.prev).contains(pinned)),
    }
  }

  // The Anchors after `start` up to `target`, oldest first, along previous links.
  pure def chain(st: State, start: int, target: int): List[int] =
    1.to(DEPTH).fold({ cur: target, acc: List() }, (a, _) =>
      if (a.cur == start or a.cur < 0) a
      else { cur: anchor(st, a.cur).prev, acc: [a.cur].concat(a.acc) }).acc

  // Revocations and re-approvals apply in order along the verified path, so
  // a member re-added before a handover's base is not counted as revoked.
  pure def nextRevoked(st: State, d: int, x: int): Set[int] = {
    val start = { revoked: st.revoked.get(d), members: anchor(st, st.pin.get(d)).members }
    chain(st, st.pin.get(d), x).foldl(start, (acc, a) => {
      revoked: acc.revoked.union(acc.members.exclude(anchor(st, a).members)).exclude(anchor(st, a).reapproved),
      members: anchor(st, a).members,
    }).revoked
  }

  // A device halted in term t still follows a newer term, which is the
  // remedy for an equivocation; it never acts on term t again.
  pure def open(st: State, d: int, x: int): bool = term(st, x) > st.halted.get(d)
  pure def unhalt(st: State, d: int, x: int): int = if (term(st, x) > st.halted.get(d)) 0 else st.halted.get(d)

  // Automatic acceptance only along the verification rules above.
  action accept(d: int, x: int): bool = all {
    s.anchors.keys().contains(x), open(s, d, x), not(s.lost.contains(d)),
    follows(s, s.pin.get(d), x),
    s' = s.with("revoked", s.revoked.set(d, nextRevoked(s, d, x))).with("pin", s.pin.set(d, x))
          .with("halted", s.halted.set(d, unhalt(s, d, x))),
  }

  // Anything else in a newer term needs a person to review and approve the
  // membership it shows; that approval is the explicit re-approval.
  action review(d: int, x: int): bool = all {
    s.anchors.keys().contains(x), open(s, d, x), not(s.lost.contains(d)),
    term(s, x) > term(s, s.pin.get(d)), not(follows(s, s.pin.get(d), x)),
    s' = s.with("revoked", s.revoked.set(d, Set())).with("pin", s.pin.set(d, x))
          .with("reviewed", s.reviewed.setBy(d, r => r.union(Set(anchor(s, x).grant))))
          .with("halted", s.halted.set(d, unhalt(s, d, x))),
  }

  // Two Anchors at one position of one term, or two Grants for one term,
  // stop administration and pruning on the device that sees them.
  pure def conflicting(st: State, x: int, y: int): bool = and {
    x != y, anchor(st, x).grant == anchor(st, y).grant, anchor(st, x).seq == anchor(st, y).seq,
  }
  action detect(d: int, x: int): bool = all {
    s.anchors.keys().contains(x), s.halted.get(d) == 0, term(s, x) == term(s, s.pin.get(d)),
    ancestors(s, s.pin.get(d)).exists(y => conflicting(s, x, y)) or
      s.grants.keys().exists(g => g != anchor(s, x).grant and
        s.grants.get(g).term == term(s, x) and
        ancestors(s, s.pin.get(d)).exists(y => anchor(s, y).grant == g)),
    s' = s.with("halted", s.halted.set(d, term(s, s.pin.get(d)))),
  }

  action step = {
    nondet d = DEVICES.oneOf()
    nondet b = DEVICES.oneOf()
    nondet x = 0.to(MAX_ANCHOR).oneOf()
    nondet removed = Set(Set(), Set(3), Set(4)).oneOf()
    nondet added = Set(Set(), Set(3), Set(4)).oneOf()
    nondet signing = Set(Set(1), Set(2), Set(RECOVERY), Set(1, 2)).oneOf()
    nondet members = Set(Set(1, 2), Set(1, 2, 3), Set(2, 3)).oneOf()
    any {
      issue(d, removed, added), saveBackup(d), restoreBackup(d), lose(d),
      normalGrant(signing, b, x), emergencyGrant(signing, b, members),
      accept(d, x), review(d, x), detect(d, x),
    }
  }

  // Revoked rights never come back without explicit re-approval: a device
  // never pins an Anchor naming someone it saw revoked and not approved.
  val revocation = DEVICES.forall(d =>
    anchor(s, s.pin.get(d)).members.intersect(s.revoked.get(d)) == Set())

  // A Grant signed by the Recovery Code alone never takes a device over
  // silently: the device pins it only after a person reviewed it.
  val recoveryVisible = DEVICES.forall(d => {
    val g = anchor(s, s.pin.get(d)).grant
    not(s.grants.get(g).recoveryOnly) or s.reviewed.get(d).contains(g)
  })

  val safety = revocation and recoveryVisible

  // The Authority removes 4 and device 2 accepts it. A signer whose pin
  // is older hands over from before the removal: device 2 refuses it
  // automatically and takes it only through review.
  run staleBaseRefusedTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(normalGrant(Set(1), 3, 0))
      .then(accept(2, 2)).fail()

  run staleBaseReviewedTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(normalGrant(Set(1), 3, 0))
      .then(review(2, 2)).expect(safety and s.pin.get(2) == 2)

  // Losing every device leaves the Recovery Code: it appoints a new
  // Authority whose first Anchor approves its members again.
  run recoveryCodeTest =
    init.then(lose(1)).then(emergencyGrant(Set(RECOVERY), 2, Set(1, 2)))
      .then(review(2, 1)).expect(safety and anchor(s, s.pin.get(2)).members == Set(1, 2))

  // A thief holding only the Recovery Code cannot make a device follow a
  // Grant automatically, even one that names the device's own pin as base.
  run recoveryThiefNeedsReviewTest =
    init.then(normalGrant(Set(RECOVERY), 3, 0)).then(accept(2, 1)).fail()

  run recoveryThiefEmergencyNeedsReviewTest =
    init.then(emergencyGrant(Set(RECOVERY), 3, Set(2, 3))).then(accept(2, 1)).fail()

  // A restored backup makes the Authority sign seq 1 twice; a device that
  // pinned one of them halts when it sees the other.
  run equivocationHaltsTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set())).then(accept(2, 1))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set()))
      .then(detect(2, 2)).expect(s.halted.get(2) == 1)
      .then(accept(2, 2)).fail()

  // A halted device follows the next term and is open again.
  run haltEndsWithNewTermTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set())).then(accept(2, 1))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set())).then(detect(2, 2))
      .then(normalGrant(Set(2), 3, 1)).then(accept(2, 3))
      .expect(safety and s.halted.get(2) == 0 and s.pin.get(2) == 3)
      .then(detect(2, 2)).fail()

  // An Authority that followed a handover never issues in its old term.
  run noIssueAfterHandoverTest =
    init.then(issue(1, Set(), Set())).then(accept(1, 1)).then(accept(2, 1))
      .then(normalGrant(Set(2), 3, 1)).then(accept(1, 2))
      .then(issue(1, Set(), Set())).fail()

  // Member 4 is removed, device 2 sees it, the Authority adds 4 back and
  // hands over from there: device 2 follows without counting 4 revoked.
  run reapprovalBeforeHandoverTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(issue(1, Set(), Set(4))).then(accept(1, 1)).then(accept(1, 2))
      .then(normalGrant(Set(1), 3, 2)).then(accept(2, 3))
      .expect(safety and anchor(s, s.pin.get(2)).members.contains(4))
}
