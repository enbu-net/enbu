// Trust plane of the next protocol (spec/next/README.md) for one scope.
// Root signers appoint a scope Authority with a Grant; the Authority signs
// a chain of Anchors in its term. Devices verify each step against their
// own pins and know only the records they have seen. Storage has no
// compare-and-swap, so two signers can appoint two Authorities for one
// term, a restored backup can make an Authority sign two Anchors at one
// position, and keys can be lost or stolen.
//
// Members are abstract principals 1..4, each with two separate rights in
// an Anchor's membership: read (10 * p + 1) and write (10 * p + 2). A writer
// must also read; revoking either right is tracked on its own. Keys 1..3 are the honest devices'
// keys, 8 is a device key the thief owns, 9 and 7 are the old and the new
// Recovery Code. A stolen key signs whatever the thief wants.
module next_authority {
  type Root = {
    signers: Set[int], threshold: int, prev: int, recoveryOnly: bool,
    oldSigning: Set[int], newSigning: Set[int],
    // The Grants (signed under earlier Roots) that stay active under this
    // Root: each scope's current Grant as the signers found it.
    grants: Set[int],
    // Ghost: signed by the thief.
    forged: bool,
  }
  type Grant = {
    root: int, term: int, authority: int, base: int, membership: Set[int],
    signedBy: Set[int], recoveryOnly: bool,
  }
  type Anchor = { grant: int, seq: int, prev: int, members: Set[int] }
  type Adoption = { grant: int, removed: Set[int], root: int }
  type State = {
    roots: int -> Root,
    grants: int -> Grant,
    anchors: int -> Anchor,
    // What each device has seen of storage, and its pins.
    seenGrants: int -> Set[int],
    rootPin: int -> int,
    pin: int -> int,
    revoked: int -> Set[int],
    halted: int -> int,
    rootHalted: int -> bool,
    reviewed: int -> Set[int],
    reviewedRoots: int -> Set[int],
    // Ghost: keys each device saw leave its Root, and the Grants it adopted
    // automatically with the keys it had seen removed at that time.
    removedSeen: int -> Set[int],
    adopted: int -> Set[Adoption],
    // Ghost: the Grants each device followed an Anchor of, with the Root
    // it pinned then.
    followed: int -> Set[{ grant: int, root: int }],
    // Ghost: the rights each device saw removed, kept apart from
    // `revoked` and computed by its own rules (oracleMove) straight from
    // the README, so `revocation` does not check the protocol's
    // bookkeeping against itself.
    gone: int -> Set[int],
    // The Authority's durable issuing state and an older copy of it.
    issued: int -> int,
    backup: int -> int,
    // The highest term each Authority issued in; kept apart from the
    // issuing state (a hardware counter), so a backup cannot lower it.
    topTerm: int -> int,
    lost: Set[int],
    stolen: Set[int],
    // Storage: records whose position's tag a later push moved to another
    // record (GHCR keeps them as untagged package versions), and the
    // records each device's scan of the package versions found.
    untagged: Set[int],
    found: int -> Set[int],
    nextRoot: int,
    nextGrant: int,
    nextAnchor: int,
  }

  pure val DEVICES = Set(1, 2, 3)
  pure val THIEF = 8
  pure val RECOVERY = 9
  pure val NEW_RECOVERY = 7
  pure val CODES = Set(RECOVERY, NEW_RECOVERY)
  pure def readRight(p: int): int = 10 * p + 1
  pure def writeRight(p: int): int = 10 * p + 2
  pure def full(ps: Set[int]): Set[int] = ps.map(p => Set(readRight(p), writeRight(p))).flatten()
  pure def isWrite(m: int): bool = m % 10 == 2
  // Every write right comes with the read right of the same principal.
  pure def wellRights(ms: Set[int]): bool = ms.forall(m => not(isWrite(m)) or ms.contains(m - 1))
  pure val MEMBERS = full(Set(1, 2, 3, 4))
  pure val MAX_ROOT = 3
  pure val MAX_GRANT = 4
  pure val MAX_ANCHOR = 7
  pure val MAX_TERM = 4
  pure val EMERGENCY = -1
  pure val DEPTH = 8

  var s: State

  action init = s' = {
    roots: Map(0 -> { signers: Set(1, 2, RECOVERY), threshold: 1, prev: -1, recoveryOnly: false,
                      oldSigning: Set(), newSigning: Set(), grants: Set(), forged: false }),
    grants: Map(0 -> { root: 0, term: 1, authority: 1, base: EMERGENCY, membership: MEMBERS,
                       signedBy: Set(1), recoveryOnly: false }),
    anchors: Map(0 -> { grant: 0, seq: 0, prev: EMERGENCY, members: MEMBERS }),
    seenGrants: DEVICES.mapBy(_ => Set(0)),
    rootPin: DEVICES.mapBy(_ => 0),
    pin: DEVICES.mapBy(_ => 0),
    revoked: DEVICES.mapBy(_ => Set()),
    halted: DEVICES.mapBy(_ => 0),
    rootHalted: DEVICES.mapBy(_ => false),
    reviewed: DEVICES.mapBy(_ => Set()),
    reviewedRoots: DEVICES.mapBy(_ => Set()),
    removedSeen: DEVICES.mapBy(_ => Set()),
    adopted: DEVICES.mapBy(_ => Set()),
    followed: DEVICES.mapBy(_ => Set()),
    gone: DEVICES.mapBy(_ => Set()),
    issued: DEVICES.mapBy(d => if (d == 1) 0 else -1),
    backup: DEVICES.mapBy(d => if (d == 1) 0 else -1),
    topTerm: DEVICES.mapBy(d => if (d == 1) 1 else 0),
    lost: Set(),
    stolen: Set(),
    untagged: Set(),
    found: DEVICES.mapBy(_ => Set()),
    nextRoot: 1,
    nextGrant: 1,
    nextAnchor: 1,
  }

  pure def anchor(st: State, x: int): Anchor = st.anchors.get(x)
  pure def grantOf(st: State, x: int): Grant = st.grants.get(anchor(st, x).grant)
  pure def term(st: State, x: int): int = grantOf(st, x).term
  pure def ancestors(st: State, x: int): Set[int] =
    1.to(DEPTH).fold(Set(x), (acc, _) =>
      acc.union(acc.map(a => anchor(st, a).prev).filter(p => p >= 0)))
  // Discovery: a device finds a record by its position's tag, by digest
  // through a later record's `previous`, or in its own package-version
  // scan. An overwritten record is untagged and found only the last two
  // ways.
  pure def visible(st: State, d: int, x: int): bool =
    st.anchors.keys().exists(y => (not(st.untagged.contains(y)) or st.found.get(d).contains(y))
      and ancestors(st, y).contains(x))
  // An Anchor's position is its tag, a-{scope}-{term}-{seq}: Anchors of
  // two concurrent Grants of one term share it.
  pure def samePosition(st: State, x: int, y: int): bool =
    x != y and term(st, x) == term(st, y) and anchor(st, x).seq == anchor(st, y).seq
  // A fork in term t: two Grants of t, or two Anchors at one position.
  pure def forkIn(st: State, t: int): bool = or {
    st.grants.keys().exists(g => st.grants.keys().exists(h =>
      g != h and st.grants.get(g).term == t and st.grants.get(h).term == t)),
    st.anchors.keys().exists(x => st.anchors.keys().exists(y => samePosition(st, x, y) and term(st, x) == t)),
  }
  // Publishing x at its position moves the tag from any record there.
  pure def pushed(st: State, x: Anchor): Set[int] =
    st.untagged.union(st.anchors.keys().filter(y =>
      term(st, y) == st.grants.get(x.grant).term and anchor(st, y).seq == x.seq))
  pure def rootChain(st: State, r: int): Set[int] =
    1.to(DEPTH).fold(Set(r), (acc, _) =>
      acc.union(acc.map(a => st.roots.get(a).prev).filter(p => p >= 0)))
  // A device knows only the terms of the Grants it has seen.
  pure def seenTerm(st: State, ds: Set[int]): int =
    ds.fold(0, (m, d) => st.seenGrants.get(d).fold(m, (n, g) =>
      if (st.grants.get(g).term > n) st.grants.get(g).term else n))
  pure def meets(st: State, r: int, signing: Set[int]): bool = and {
    signing != Set(), signing.subseteq(st.roots.get(r).signers),
    signing.size() >= st.roots.get(r).threshold,
  }
  // Device keys alone (no Recovery Code) can meet the threshold.
  pure def adminsCanAct(signers: Set[int], threshold: int): bool =
    threshold >= 1 and signers.exclude(CODES).size() >= threshold
  // Signatures that vouch for nothing more than a Recovery Code.
  pure def recoveryOnly(signing: Set[int]): bool = signing.subseteq(CODES)
  pure def usable(st: State, k: int): bool = not(st.lost.contains(k)) and not(st.stolen.contains(k))
  pure def honest(st: State, d: int): bool = DEVICES.contains(d) and usable(st, d)

  pure def withSeen(st: State, ds: Set[int], g: int): State =
    st.with("seenGrants", st.seenGrants.keys().mapBy(d =>
      if (ds.contains(d)) st.seenGrants.get(d).union(Set(g)) else st.seenGrants.get(d)))

  // ---- Root updates ----

  // A Root update names its previous Root and carries signatures that meet
  // the old threshold and the new one. Honest signers sign from the Root
  // the operating device pins; the Recovery Code is typed on that device.
  // The update carries the Grant of the operator's pinned Anchor while it
  // is active there; `endAuthority` leaves it out, which is how the Root
  // ends that Authority.
  action updateRoot(op: int, oldSigning: Set[int], newSigning: Set[int], signers: Set[int], threshold: int): bool =
    updateRootCarrying(op, oldSigning, newSigning, signers, threshold, true)
  action endAuthority(op: int, oldSigning: Set[int], newSigning: Set[int], signers: Set[int], threshold: int): bool =
    updateRootCarrying(op, oldSigning, newSigning, signers, threshold, false)
  action updateRootCarrying(op: int, oldSigning: Set[int], newSigning: Set[int], signers: Set[int], threshold: int,
                            carry: bool): bool = {
    val r = s.rootPin.get(op)
    val g = anchor(s, s.pin.get(op)).grant
    all {
      s.nextRoot < MAX_ROOT, honest(s, op),
      oldSigning.union(newSigning).forall(k =>
        CODES.contains(k) or honest(s, k) and s.rootPin.get(k) == r),
      meets(s, r, oldSigning), newSigning.subseteq(signers), newSigning.size() >= threshold,
      not(signers.contains(THIEF)),
      // Never zero admins: device keys alone meet the new threshold, so the
      // workspace never depends on the Recovery Code to act.
      adminsCanAct(signers, threshold),
      newRoot(r, signers, threshold, oldSigning, newSigning,
              if (carry and active(s, op, g)) Set(g) else Set(), false),
    }
  }

  // The thief signs a Root update with stolen keys alone, from any Root,
  // naming any new signers and signing for them with stolen keys and its
  // own key 8, and carrying every Grant there is; devices check both
  // thresholds.
  action stolenRoot(oldSigning: Set[int], newSigning: Set[int], r: int, signers: Set[int]): bool = all {
    s.nextRoot < MAX_ROOT, s.roots.keys().contains(r),
    oldSigning.subseteq(s.stolen), newSigning.subseteq(s.stolen.union(Set(THIEF))),
    newRoot(r, signers, 1, oldSigning, newSigning, s.grants.keys(), true),
  }

  action newRoot(r: int, signers: Set[int], threshold: int, oldSigning: Set[int], newSigning: Set[int],
                 grants: Set[int], forged: bool): bool = all {
    s' = s.with("roots", s.roots.put(s.nextRoot, { signers: signers, threshold: threshold, prev: r,
                  recoveryOnly: recoveryOnly(oldSigning), oldSigning: oldSigning, newSigning: newSigning,
                  grants: grants, forged: forged }))
          .with("nextRoot", s.nextRoot + 1),
  }

  // A Root update verifies only with signatures that meet the previous
  // Root's threshold and its own, and only if device keys alone meet its
  // threshold (never zero admins): a device refuses any other Root, even
  // after review, whoever signed it.
  pure def rootValid(st: State, r: int): bool = and {
    meets(st, st.roots.get(r).prev, st.roots.get(r).oldSigning), meets(st, r, st.roots.get(r).newSigning),
    adminsCanAct(st.roots.get(r).signers, st.roots.get(r).threshold),
  }
  pure def chainValid(st: State, r: int): bool = rootChain(st, r).forall(x => x == 0 or rootValid(st, x))

  // Keys that leave the Root on the way from `start` to `target`.
  pure def removedBetween(st: State, start: int, target: int): Set[int] =
    rootChain(st, target).exclude(rootChain(st, start)).fold(Set(), (acc, r) =>
      acc.union(st.roots.get(st.roots.get(r).prev).signers.exclude(st.roots.get(r).signers)))

  // A device follows the next Root automatically when the old threshold
  // includes a device key; a Recovery-only update needs review.
  action acceptRoot(d: int, r: int): bool = all {
    s.roots.keys().contains(r), honest(s, d), not(s.rootHalted.get(d)),
    s.roots.get(r).prev == s.rootPin.get(d), not(s.roots.get(r).recoveryOnly), rootValid(s, r),
    moveRoot(d, r, false),
  }
  // A person reviews a Root update the device does not follow by itself,
  // or picks one side after a Root fork.
  action reviewRoot(d: int, r: int): bool = {
    val p = s.rootPin.get(d)
    all {
      s.roots.keys().contains(r), honest(s, d), r != p,
      // After a fork halt: one side of the fork, never back to its parent
      // (that would revive keys a later Root removed).
      rootChain(s, r).contains(p) or s.rootHalted.get(d) and r != s.roots.get(p).prev and rootChain(s, r).contains(s.roots.get(p).prev),
      chainValid(s, r),
      moveRoot(d, r, true),
    }
  }
  action moveRoot(d: int, r: int, rev: bool): bool = {
    val p = s.rootPin.get(d)
    val passed = rootChain(s, r).exclude(rootChain(s, p))
    all {
      s' = s.with("rootPin", s.rootPin.set(d, r))
            // A key the Root's threshold explicitly put back counts again.
            .with("removedSeen", s.removedSeen.setBy(d, x => x.union(removedBetween(s, p, r))
              .union(if (rootChain(s, r).contains(p)) Set() else s.roots.get(p).signers.exclude(s.roots.get(r).signers))
              .exclude(s.roots.get(r).signers)))
            .with("reviewedRoots", s.reviewedRoots.setBy(d, x => if (rev) x.union(passed) else x))
            .with("rootHalted", s.rootHalted.set(d, false)),
    }
  }

  // Two Root updates of one Root: the device stops following updates
  // until a person reviews which one to keep.
  action detectRoot(d: int, r: int): bool = {
    val p = s.rootPin.get(d)
    all {
      s.roots.keys().contains(r), honest(s, d), not(s.rootHalted.get(d)), p > 0, r != p,
      s.roots.get(r).prev == s.roots.get(p).prev, chainValid(s, r),
      s' = s.with("rootHalted", s.rootHalted.set(d, true)),
    }
  }

  // ---- Grants ----

  // Honest appointment. The signers sign under the Root they pin and pick
  // the next term from the Grants they have seen, so two signers who have
  // not seen each other's Grant pick the same term. A normal Grant's base
  // must descend every device signer's pin; an emergency Grant carries
  // the membership the Root approves again.
  action grant(signing: Set[int], b: int, base: int, membership: Set[int]): bool = {
    val ds = signing.intersect(DEVICES)
    val viewers = ds.union(Set(b))
    val r = s.rootPin.get(b)
    val pinned = ds.map(d => s.pin.get(d))
    all {
      s.nextGrant < MAX_GRANT, honest(s, b),
      signing.forall(k => CODES.contains(k) or honest(s, k) and s.rootPin.get(k) == r),
      meets(s, r, signing), seenTerm(s, viewers) < MAX_TERM,
      if (base == EMERGENCY) membership.contains(b)
      else all {
        s.anchors.keys().contains(base), membership == Set(),
        pinned == Set() or pinned.contains(base),
        pinned.forall(p => ancestors(s, base).contains(p)),
      },
      newGrant(viewers, { root: r, term: seenTerm(s, viewers) + 1, authority: b, base: base,
                          membership: full(membership), signedBy: signing, recoveryOnly: recoveryOnly(signing) }),
    }
  }

  // The thief signs a Grant with stolen keys alone: any Root those keys
  // meet, any term, any base, any Authority (often its own key 8).
  action stolenGrant(signing: Set[int], r: int, t: int, b: int, base: int, membership: Set[int]): bool = all {
    s.nextGrant < MAX_GRANT, s.roots.keys().contains(r),
    signing.subseteq(s.stolen), meets(s, r, signing),
    base == EMERGENCY or s.anchors.keys().contains(base),
    newGrant(Set(), { root: r, term: t, authority: b, base: base, membership: full(membership),
                      signedBy: signing, recoveryOnly: recoveryOnly(signing) }),
  }

  action newGrant(viewers: Set[int], g: Grant): bool = all {
    s' = withSeen(s, viewers, s.nextGrant).with("grants", s.grants.put(s.nextGrant, g))
          .with("nextGrant", s.nextGrant + 1),
  }

  // ---- Anchors ----

  pure def hasFirst(st: State, g: int): bool =
    st.anchors.keys().exists(x => anchor(st, x).grant == g and anchor(st, x).seq == 0)

  // The appointed Authority signs the first Anchor of its term: the base's
  // membership (normal) or the membership the Root approved (emergency). The
  // Grant's base is a lower bound: after the Grant is published the
  // Authority continues from the newest Anchor of that term it finds,
  // which descends from the base.
  action issueFirst(a: int, g: int): bool = all {
    s.grants.keys().contains(g), issueFirstFrom(a, g, s.grants.get(g).base),
  }
  pure def continues(st: State, base: int, prev: int): bool =
    prev == base or (base != EMERGENCY and st.anchors.keys().contains(prev) and
      ancestors(st, prev).contains(base) and anchor(st, prev).grant == anchor(st, base).grant)
  action issueFirstFrom(a: int, g: int, prev: int): bool = all {
    s.nextAnchor < MAX_ANCHOR, honest(s, a), s.grants.keys().contains(g),
    s.seenGrants.get(a).contains(g), not(hasFirst(s, g)),
    val x = s.grants.get(g)
    all {
      x.authority == a, x.term > s.halted.get(a), x.term >= term(s, s.pin.get(a)), active(s, a, g),
      not(forkIn(s, x.term)),
      s.issued.get(a) < 0 or x.term > term(s, s.issued.get(a)), x.term > s.topTerm.get(a),
      continues(s, x.base, prev),
      val emergency = x.base == EMERGENCY
      newAnchor(a, { grant: g, seq: 0, prev: prev,
                     members: if (emergency) x.membership else anchor(s, prev).members }),
    }
  }

  // The honest Authority extends its own last issued Anchor. Losing its
  // issued state to a restored backup makes it sign one seq twice.
  // `issue` removes or adds principals with both rights; `issueRights`
  // changes single rights: removing a read right also removes the write
  // right, adding a write right also adds the read right.
  action issue(a: int, removed: Set[int], added: Set[int]): bool = issueRights(a, full(removed), full(added))
  action issueRights(a: int, removed: Set[int], added: Set[int]): bool = all {
    s.nextAnchor < MAX_ANCHOR, honest(s, a), s.issued.get(a) >= 0,
    val last = s.issued.get(a)
    val x = anchor(s, last)
    all {
      open(s, a, last), term(s, last) >= term(s, s.pin.get(a)), term(s, last) >= s.topTerm.get(a),
      grantOf(s, last).authority == a, active(s, a, x.grant),
      // The Authority scans the package versions before it signs and
      // stops issuing in a term where it finds two records at a position.
      not(forkIn(s, term(s, last))),
      newAnchor(a, { grant: x.grant, seq: x.seq + 1, prev: last,
                     members: x.members.exclude(removed).exclude(removed.filter(m => not(isWrite(m))).map(m => m + 1))
                       .union(added).union(added.filter(m => isWrite(m)).map(m => m - 1)) }),
    }
  }

  // A stolen Authority key signs anything within its own Grants.
  action stolenAnchor(g: int, prev: int, members: Set[int]): bool = all {
    s.nextAnchor < MAX_ANCHOR, s.grants.keys().contains(g),
    val x = s.grants.get(g)
    val extends = if (s.anchors.keys().contains(prev)) anchor(s, prev).grant == g else false
    all {
      s.stolen.contains(x.authority) or x.authority == THIEF,
      extends or (prev == x.base and not(hasFirst(s, g))),
      val x2 = { grant: g, seq: if (extends) anchor(s, prev).seq + 1 else 0, prev: prev, members: members }
      s' = s.with("anchors", s.anchors.put(s.nextAnchor, x2)).with("untagged", pushed(s, x2))
            .with("nextAnchor", s.nextAnchor + 1),
    }
  }

  action newAnchor(a: int, x: Anchor): bool = all {
    s' = s.with("anchors", s.anchors.put(s.nextAnchor, x)).with("untagged", pushed(s, x))
          .with("found", s.found.set(a, s.anchors.keys()))
          .with("issued", s.issued.set(a, s.nextAnchor)).with("nextAnchor", s.nextAnchor + 1)
          .with("topTerm", s.topTerm.setBy(a, t => if (s.grants.get(x.grant).term > t) s.grants.get(x.grant).term else t)),
  }

  action saveBackup(a: int): bool = all { honest(s, a), s' = s.with("backup", s.backup.set(a, s.issued.get(a))) }
  action restoreBackup(a: int): bool = all {
    honest(s, a), s.backup.get(a) != s.issued.get(a),
    s' = s.with("issued", s.issued.set(a, s.backup.get(a))),
  }

  // At most one of the three devices is lost or stolen, so two honest
  // devices remain to act and observe.
  pure def spare(st: State): bool = DEVICES.filter(d => usable(st, d)).size() == DEVICES.size()
  action lose(d: int): bool = all { DEVICES.contains(d), spare(s), s' = s.with("lost", s.lost.union(Set(d))) }
  action steal(k: int): bool = all {
    not(s.stolen.contains(k)), not(s.lost.contains(k)), k == RECOVERY or spare(s),
    s' = s.with("stolen", s.stolen.union(Set(k))),
  }

  // ---- Verification on a device ----

  // A Grant is in one of three states for a device:
  // - historical: signed by the threshold of the Root it names, a Root on
  //   the device's verified Root chain (a later Root never makes that
  //   signature invalid);
  // - active: historical, and signed under the Root the device pins or
  //   carried by that Root's `grants`;
  // - inactive: anything else.
  // Only an active Grant's Authority is followed; a historical one still
  // explains the Anchors a device already holds. A key the device saw
  // leave its Root can therefore sign only historical Grants.
  pure def historical(st: State, d: int, g: int): bool = and {
    rootChain(st, st.rootPin.get(d)).contains(st.grants.get(g).root),
    meets(st, st.grants.get(g).root, st.grants.get(g).signedBy),
  }
  pure def active(st: State, d: int, g: int): bool = and {
    historical(st, d, g),
    st.grants.get(g).root == st.rootPin.get(d) or st.roots.get(st.rootPin.get(d)).grants.contains(g),
  }

  // The first Anchor of a term follows the Grant's base, and an emergency
  // one shows exactly the membership the Root approved.
  pure def startsRight(st: State, x: int): bool = {
    val g = grantOf(st, x)
    continues(st, g.base, anchor(st, x).prev) and (g.base != EMERGENCY or anchor(st, x).members == g.membership)
  }

  // The Grants of the Anchors after the pin up to x (or all of x's
  // ancestors the pin does not have, after a jump).
  pure def newGrants(st: State, pinned: int, x: int): Set[int] =
    ancestors(st, x).exclude(ancestors(st, pinned)).map(a => anchor(st, a).grant)

  // A device follows automatically only when no Grant on the way is
  // Recovery-only (unless a person already reviewed it there).
  pure def follows(st: State, d: int, x: int): bool = {
    val pinned = st.pin.get(d)
    val p = anchor(st, pinned)
    val y = anchor(st, x)
    val g = grantOf(st, x)
    wellRights(y.members) and or {
      y.grant == p.grant and y.prev == pinned and y.seq == p.seq + 1 and active(st, d, y.grant),
      and {
        g.term > term(st, pinned), y.seq == 0, active(st, d, y.grant),
        newGrants(st, pinned, x).forall(h => not(st.grants.get(h).recoveryOnly) or st.reviewed.get(d).contains(h)),
        startsRight(st, x),
        g.base == EMERGENCY or ancestors(st, y.prev).contains(pinned),
      },
    }
  }

  // The Anchors after `start` up to `target`, oldest first.
  pure def chain(st: State, start: int, target: int): List[int] =
    1.to(DEPTH).fold({ cur: target, acc: List() }, (a, _) =>
      if (a.cur == start or a.cur < 0) a
      else { cur: anchor(st, a.cur).prev, acc: [a.cur].concat(a.acc) }).acc

  // Removals and additions apply in order along a verified path; an
  // Authority's addition is an explicit re-approval.
  pure def applyChain(st: State, rev: Set[int], from: int, path: List[int]): Set[int] =
    path.foldl({ revoked: rev, members: anchor(st, from).members }, (acc, a) => {
      revoked: acc.revoked.union(acc.members.exclude(anchor(st, a).members))
                 .exclude(anchor(st, a).members.exclude(acc.members)),
      members: anchor(st, a).members,
    }).revoked

  // The first Anchor of x's term on x's chain.
  pure def firstOf(st: State, x: int): int =
    ancestors(st, x).fold(x, (f, y) =>
      if (anchor(st, y).grant == anchor(st, x).grant and anchor(st, y).seq == 0) y else f)

  // Ghost oracle (README, Revocation): on a path every Anchor counts, a
  // member missing from one is gone and one an Anchor adds back returns.
  // `held` are rights that additions on this path may not bring back.
  pure def oraclePath(st: State, gone: Set[int], held: Set[int], from: int, path: List[int]): Set[int] =
    path.foldl({ at: from, gone: gone }, (acc, b) => {
      at: b,
      gone: acc.gone
        .union(anchor(st, acc.at).members.exclude(anchor(st, b).members))
        .exclude(anchor(st, b).members.exclude(anchor(st, acc.at).members).exclude(held)),
    }).gone

  // Ghost oracle: the device moves its pin to x. Without a path, everyone
  // the pin listed and the new first Anchor does not is gone; only the
  // emergency membership brings anyone back, never additions on the way; once
  // pinned, later additions count as usual.
  pure def oracleMove(st: State, d: int, x: int): Set[int] = {
    val p = st.pin.get(d)
    val g = st.gone.get(d)
    if (ancestors(st, x).contains(p)) oraclePath(st, g, Set(), p, chain(st, p, x))
    else {
      val f = firstOf(st, x)
      val gr = grantOf(st, f)
      val dropped = g.union(anchor(st, p).members.exclude(anchor(st, f).members))
      val held = if (gr.base == EMERGENCY) dropped.exclude(gr.membership) else dropped
      oraclePath(st, held, held, f, chain(st, f, x))
    }
  }

  // What a device counts as revoked after moving its pin to x. Along a
  // path from its pin every step counts. Without one (a jump to a term
  // whose base skips the pin, or an emergency term) everyone the pin
  // listed and the new term's first Anchor does not is revoked, and only
  // the Root's emergency membership re-approves: the new term's own later
  // additions do not, since that Authority never saw the revocations.
  pure def nextRevoked(st: State, d: int, x: int): Set[int] = {
    val p = st.pin.get(d)
    if (ancestors(st, x).contains(p)) applyChain(st, st.revoked.get(d), p, chain(st, p, x))
    else {
      val f = firstOf(st, x)
      val g = grantOf(st, f)
      val rev0 = st.revoked.get(d).union(anchor(st, p).members.exclude(anchor(st, f).members))
      val kept = if (g.base == EMERGENCY) rev0.exclude(g.membership) else rev0
      applyChain(st, kept, f, chain(st, f, x)).union(kept)
    }
  }

  pure def open(st: State, d: int, x: int): bool = term(st, x) > st.halted.get(d)
  pure def unhalt(st: State, d: int, x: int): int = if (term(st, x) > st.halted.get(d)) 0 else st.halted.get(d)

  action accept(d: int, x: int): bool = all {
    s.anchors.keys().contains(x), honest(s, d), visible(s, d, x), open(s, d, x), follows(s, d, x),
    val g = anchor(s, x).grant
    val fresh = g != anchor(s, s.pin.get(d)).grant
    s' = withSeen(s, Set(d), g)
          .with("revoked", s.revoked.set(d, nextRevoked(s, d, x))).with("pin", s.pin.set(d, x))
          .with("gone", s.gone.set(d, oracleMove(s, d, x)))
          .with("halted", s.halted.set(d, unhalt(s, d, x)))
          .with("adopted", s.adopted.setBy(d, a =>
            if (fresh) a.union(Set({ grant: g, removed: s.removedSeen.get(d), root: s.rootPin.get(d) })) else a))
          .with("followed", s.followed.setBy(d, f => f.union(Set({ grant: g, root: s.rootPin.get(d) })))),
  }

  // A newer term that does not follow automatically (a Recovery-only
  // Grant, or a base that skips what the device saw) is shown to a person.
  // The review decides whether to trust the new administration; it is not
  // a membership approval, so it never brings back a revoked member. An
  // emergency membership is the Root's approval; later Anchors of the term
  // apply as usual, so the new Authority can remove a member first.
  action review(d: int, x: int): bool = all {
    s.anchors.keys().contains(x), honest(s, d), visible(s, d, x), open(s, d, x),
    term(s, x) > term(s, s.pin.get(d)), not(follows(s, d, x)),
    val f = firstOf(s, x)
    val rev = nextRevoked(s, d, x)
    all {
      anchor(s, f).seq == 0, active(s, d, anchor(s, x).grant), startsRight(s, f),
      anchor(s, x).members.intersect(rev) == Set(), wellRights(anchor(s, x).members),
      s' = withSeen(s, Set(d), anchor(s, x).grant)
            .with("revoked", s.revoked.set(d, rev)).with("pin", s.pin.set(d, x))
            .with("gone", s.gone.set(d, oracleMove(s, d, x)))
            .with("reviewed", s.reviewed.setBy(d, r => r.union(newGrants(s, s.pin.get(d), x))))
            .with("followed", s.followed.setBy(d, f => f.union(Set({ grant: anchor(s, x).grant, root: s.rootPin.get(d) }))))
            .with("halted", s.halted.set(d, unhalt(s, d, x))),
    }
  }

  // A device learns of a Grant without following it (a listing, a hint).
  action fetch(d: int, g: int): bool = all {
    s.grants.keys().contains(g), honest(s, d), not(s.seenGrants.get(d).contains(g)),
    s' = withSeen(s, Set(d), g),
  }

  // Two Anchors at one position of one Grant, or two Grants of the pinned
  // term that the device has seen, stop administration for that term.
  pure def conflicting(st: State, x: int, y: int): bool = and {
    x != y, anchor(st, x).grant == anchor(st, y).grant, anchor(st, x).seq == anchor(st, y).seq,
  }
  action detect(d: int, x: int): bool = all {
    s.anchors.keys().contains(x), honest(s, d), visible(s, d, x), s.halted.get(d) == 0,
    val t = term(s, s.pin.get(d))
    val mine = anchor(s, s.pin.get(d)).grant
    all {
      term(s, x) == t and ancestors(s, s.pin.get(d)).exists(y => conflicting(s, x, y)) or
        s.seenGrants.get(d).union(Set(anchor(s, x).grant)).exists(g => g != mine and s.grants.get(g).term == t),
      s' = withSeen(s, Set(d), anchor(s, x).grant).with("halted", s.halted.set(d, t)),
    }
  }

  // Two verified records at one position are a fork whether or not the
  // device's chain holds either (a device that joined later still reports
  // it): the term halts for the device.
  action detectFound(d: int, x: int, y: int): bool = all {
    s.anchors.keys().contains(x), s.anchors.keys().contains(y), honest(s, d),
    visible(s, d, x), visible(s, d, y), samePosition(s, x, y), term(s, x) > s.halted.get(d),
    s' = s.with("halted", s.halted.set(d, term(s, x))),
  }

  // A device scans the package versions (`enbu doctor`, or an Authority
  // before it signs): it finds every record, untagged ones included.
  action scan(d: int): bool = all {
    honest(s, d), s' = s.with("found", s.found.set(d, s.anchors.keys())),
  }

  // Nothing happens; keeps random traces from stopping early.
  action idle = s' = s

  action step = {
    nondet d = DEVICES.filter(e => honest(s, e)).oneOf()
    nondet b = DEVICES.union(Set(THIEF)).oneOf()
    nondet x = s.anchors.keys().oneOf()
    nondet k2 = s.anchors.keys().oneOf()
    nondet g = s.grants.keys().oneOf()
    nondet r = s.roots.keys().oneOf()
    nondet t = 1.to(MAX_TERM).oneOf()
    nondet k = Set(1, 2, 3, RECOVERY).oneOf()
    nondet removed = Set(Set(), Set(31), Set(32), Set(41), Set(42), full(Set(3))).oneOf()
    nondet added = Set(Set(), Set(31), Set(32), Set(41), Set(42), full(Set(4))).oneOf()
    nondet signing = Set(Set(1), Set(2), Set(RECOVERY), Set(1, 2), Set(2, NEW_RECOVERY), Set(NEW_RECOVERY)).oneOf()
    nondet newSigning = Set(Set(1), Set(2), Set(RECOVERY), Set(NEW_RECOVERY), Set(THIEF)).oneOf()
    nondet signers = Set(Set(1, 2, NEW_RECOVERY), Set(2, RECOVERY), Set(2, NEW_RECOVERY), Set(1, 2, THIEF), Set(RECOVERY, NEW_RECOVERY)).oneOf()
    nondet threshold = Set(1, 2).oneOf()
    nondet membership = Set(Set(1, 2), Set(1, 2, 3), Set(2, 3), Set(2, 4)).oneOf()
    nondet base = Set(EMERGENCY).union(s.anchors.keys()).oneOf()
    any {
      idle, updateRoot(d, signing, newSigning, signers, threshold), stolenRoot(signing, newSigning, r, signers),
      endAuthority(d, signing, newSigning, signers, threshold),
      acceptRoot(d, r), reviewRoot(d, r), detectRoot(d, r),
      grant(signing, d, base, if (base == EMERGENCY) membership else Set()),
      stolenGrant(signing, r, t, b, base, membership),
      issueFirst(d, g), issueFirstFrom(d, g, x), issueRights(d, removed, added), stolenAnchor(g, x, full(membership)),
      stolenAnchor(g, x, full(membership).exclude(Set(21))),
      saveBackup(d), restoreBackup(d), lose(d), steal(k),
      accept(d, x), review(d, x), fetch(d, g), detect(d, x), scan(d), detectFound(d, x, k2),
    }
  }

  // ---- Properties ----

  // Revoked rights never come back without explicit re-approval: an
  // Authority's addition on a verified path, or a Root-approved emergency membership.
  val revocation = DEVICES.forall(d => and {
    anchor(s, s.pin.get(d)).members.intersect(s.revoked.get(d)) == Set(),
    // Checked against the ghost, not the protocol's own `revoked`.
    anchor(s, s.pin.get(d)).members.intersect(s.gone.get(d)) == Set(),
  })
  // A device's current membership never lets anyone write who cannot read.
  val writersRead = DEVICES.forall(d => wellRights(anchor(s, s.pin.get(d)).members))

  // A Recovery Code alone never takes a device over silently: every
  // Recovery-only Root on the device's Root chain, and every Recovery-only
  // Grant on its pinned Anchor chain, were reviewed by a person on that device.
  val recoveryVisible = DEVICES.forall(d => and {
    ancestors(s, s.pin.get(d)).forall(a =>
      not(grantOf(s, a).recoveryOnly) or s.reviewed.get(d).contains(anchor(s, a).grant)),
    rootChain(s, s.rootPin.get(d)).forall(r =>
      not(s.roots.get(r).recoveryOnly) or s.reviewedRoots.get(d).contains(r)),
  })

  // A key a device saw leave its Root never appoints, on its own, an
  // Authority that device adopts automatically afterwards.
  val removedPowerless = DEVICES.forall(d =>
    s.adopted.get(d).forall(a => s.grants.get(a.grant).signedBy.exclude(a.removed) != Set() or
      // The Root the device pinned vouched for it by carrying it: the
      // current threshold decided to keep that Authority.
      s.roots.get(a.root).grants.contains(a.grant)))

  // A Root update that leaves a Grant out ends it for good: no Root the
  // honest signers make carries a Grant that a Root before it on its chain
  // left out (a thief holding enough Root keys could, as it could grant
  // anything). A device follows an Anchor only of a Grant that the Root it
  // pins signed or carries.
  val endedStaysEnded = and {
    s.roots.keys().forall(q => s.roots.get(q).forged or s.roots.get(q).grants.forall(g => {
      val gr = s.grants.get(g).root
      rootChain(s, q).forall(p => p == gr or not(rootChain(s, p).contains(gr)) or s.roots.get(p).grants.contains(g))
    })),
    DEVICES.forall(d => s.followed.get(d).forall(f =>
      s.grants.get(f.grant).root == f.root or s.roots.get(f.root).grants.contains(f.grant))),
  }

  // Every Root the honest signers make keeps an admin: device keys alone
  // meet its threshold (a thief's forged Root is outside this guarantee).
  // No device pins one either, whoever made it (a thief included).
  val adminsRemain = and {
    s.roots.keys().forall(r =>
      s.roots.get(r).forged or adminsCanAct(s.roots.get(r).signers, s.roots.get(r).threshold)),
    DEVICES.forall(d => rootChain(s, s.rootPin.get(d)).forall(r =>
      adminsCanAct(s.roots.get(r).signers, s.roots.get(r).threshold))),
  }

  val safety = revocation and writersRead and recoveryVisible and removedPowerless and endedStaysEnded and adminsRemain

  // Reachability probes: each must be violated by simulation, which shows
  // the situation it names occurs (task spec/simulate checks them).
  val noConcurrentGrants = not(s.grants.keys().exists(g => s.grants.keys().exists(h =>
    g != h and s.grants.get(g).term == s.grants.get(h).term and s.grants.get(g).signedBy.intersect(s.stolen) == Set())))
  val noTermHalt = DEVICES.forall(d => s.halted.get(d) == 0)
  val noRootHalt = DEVICES.forall(d => not(s.rootHalted.get(d)))
  val noAdoptionAfterRemoval = DEVICES.forall(d => s.adopted.get(d).forall(a => a.removed == Set()))
  val noReviewedEmergency = DEVICES.forall(d => s.reviewed.get(d).forall(g => s.grants.get(g).base != EMERGENCY))
  val noRecoveryRoot = DEVICES.forall(d => s.reviewedRoots.get(d) == Set())
  // A device follows a Grant signed under an older Root (carried), and a
  // device pins an Anchor of a Grant its Root no longer carries.
  val noCarriedGrant = DEVICES.forall(d => s.followed.get(d).forall(f => s.grants.get(f.grant).root == f.root))
  val noEndedPin = DEVICES.forall(d => active(s, d, anchor(s, s.pin.get(d)).grant))
  // A device saw a write right revoked while the principal kept reading.
  // A fork whose older record lost its tag (found only by a scan).
  val noHiddenFork = not(s.anchors.keys().exists(x => s.untagged.contains(x) and
    s.anchors.keys().exists(y => y != x and anchor(s, y).grant == anchor(s, x).grant and anchor(s, y).seq == anchor(s, x).seq)))
  // A device halted on a fork it saw only through its scan.
  val noScanDetect = not(DEVICES.exists(d => s.halted.get(d) > 0 and s.found.get(d).exists(x => s.untagged.contains(x))))
  val noWriteOnlyRevocation = DEVICES.forall(d => s.revoked.get(d).forall(m =>
    not(isWrite(m)) or not(anchor(s, s.pin.get(d)).members.contains(m - 1))))

  // ---- Examples ----

  // Devices 1 and 2 each appoint a new Authority before seeing the other's
  // Grant: both pick term 2. Device 3 follows one and halts on the other.
  // Two Grants of one term: an Authority that scans before it signs finds
  // the other one and does not issue; a device that saw both halts.
  run concurrentGrantsTest =
    init.then(grant(Set(1), 3, 0, Set())).then(grant(Set(2), 2, 0, Set()))
      .expect(s.grants.get(1).term == 2 and s.grants.get(2).term == 2)
      .then(issueFirst(3, 1)).fail()
  run concurrentGrantAfterIssueTest =
    init.then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1)).then(grant(Set(2), 2, 0, Set()))
      .expect(s.grants.get(2).term == 2)
      .then(accept(3, 1)).then(fetch(3, 2)).then(detect(3, 1)).expect(safety and s.halted.get(3) == 2)
  run concurrentGrantStopsIssueTest =
    init.then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1)).then(grant(Set(2), 2, 0, Set()))
      .then(issueFirst(2, 2)).fail()
  run concurrentGrantStopsRightsTest =
    init.then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1)).then(grant(Set(2), 2, 0, Set()))
      .then(issue(3, Set(4), Set())).fail()

  // A signer that has seen a Grant picks the next term.
  run seenGrantRaisesTermTest =
    init.then(grant(Set(1), 3, 0, Set())).then(grant(Set(1), 2, 0, Set()))
      .expect(s.grants.get(2).term == 3)

  // The Authority removes 4 and device 2 accepts it. A signer whose pin
  // is older hands over from before the removal: device 2 refuses it
  // automatically, and a review cannot bring 4 back either.
  run staleBaseRefusedTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1))
      .then(accept(2, 2)).fail()

  run staleBaseReviewCannotReviveTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1))
      .then(review(2, 2)).fail()

  // Once the new Authority removes 4 as well, a review goes through.
  run staleBaseReviewedTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1)).then(issue(3, Set(4), Set()))
      .then(review(2, 3)).expect(safety and s.pin.get(2) == 3)

  // The new Authority, which never saw the removal, adds 4 again: that is
  // no re-approval, so the review is refused.
  run staleBaseReAddRefusedTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(grant(Set(1), 3, 0, Set())).then(issueFirst(3, 1)).then(issue(3, Set(4), Set()))
      .then(issue(3, Set(), Set(4))).then(review(2, 4)).fail()

  // Losing every device leaves the Recovery Code: it appoints a new
  // Authority whose membership the Root approves; the device reviews it.
  run recoveryCodeTest =
    init.then(lose(1)).then(grant(Set(RECOVERY), 2, EMERGENCY, Set(1, 2)))
      .then(issueFirst(2, 1)).then(review(2, 1))
      .expect(safety and anchor(s, s.pin.get(2)).members == full(Set(1, 2)))

  // An emergency Authority that shows more than the Root approved is refused.
  run emergencyPolicyMustMatchTest =
    init.then(grant(Set(1), 3, EMERGENCY, Set(2, 3))).then(steal(3))
      .then(stolenAnchor(1, EMERGENCY, Set(2, 3, 4)))
      .then(accept(2, 1)).fail()

  // A thief holding only the Recovery Code cannot make a device follow a
  // Grant automatically, even one that names the device's own pin.
  run recoveryThiefNeedsReviewTest =
    init.then(steal(RECOVERY)).then(stolenGrant(Set(RECOVERY), 0, 2, THIEF, 0, Set()))
      .then(stolenAnchor(1, 0, MEMBERS)).then(accept(2, 1)).fail()

  // Nor a Root update that adds the thief's own device key.
  run recoveryThiefRootNeedsReviewTest =
    init.then(steal(RECOVERY)).then(stolenRoot(Set(RECOVERY), Set(THIEF), 0, Set(1, 2, THIEF)))
      .then(acceptRoot(2, 1)).fail()

  // A Root no stolen key can sign for (new signers 1, 2, 7) is not even
  // reviewable: it lacks the new threshold.
  run unsignedRootRefusedTest =
    init.then(steal(RECOVERY)).then(stolenRoot(Set(RECOVERY), Set(RECOVERY), 0, Set(1, 2, NEW_RECOVERY)))
      .then(reviewRoot(2, 1)).fail()

  // A key removed from the Root and put back by its threshold signs again.
  run reinstatedKeyTest =
    init.then(updateRoot(2, Set(2), Set(2), Set(2, RECOVERY), 1)).then(acceptRoot(1, 1)).then(acceptRoot(2, 1))
      .then(updateRoot(2, Set(2), Set(2), Set(1, 2, NEW_RECOVERY), 1)).then(acceptRoot(2, 2)).then(acceptRoot(1, 2))
      .expect(not(s.removedSeen.get(2).contains(1)))
      .then(grant(Set(1), 2, 0, Set())).then(issueFirst(2, 1)).then(accept(2, 1))
      .expect(safety)

  // Device 1 is stolen; device 2 removes it from the Root. The thief signs
  // a Grant with key 1 under the old Root: device 2 refuses it.
  run removedKeyIsPowerlessTest =
    init.then(steal(1)).then(updateRoot(2, Set(2), Set(2), Set(2, RECOVERY), 1))
      .then(acceptRoot(2, 1))
      .then(stolenGrant(Set(1), 0, 3, THIEF, EMERGENCY, Set(2, 4)))
      .then(stolenAnchor(1, EMERGENCY, Set(2, 4)))
      .then(accept(2, 1)).fail()

  // Replacing the Recovery Code needs the old and the new threshold; the
  // other devices follow it.
  run rootRotationTest =
    init.then(updateRoot(1, Set(1), Set(NEW_RECOVERY), Set(1, 2, NEW_RECOVERY), 1))
      .then(acceptRoot(2, 1)).expect(safety and s.removedSeen.get(2) == Set(RECOVERY))

  // Two concurrent Root updates: a device that sees both stops following
  // Root updates until a person picks one.
  run rootForkHaltsTest =
    init.then(updateRoot(1, Set(1), Set(1), Set(1, 2, NEW_RECOVERY), 1))
      .then(updateRoot(2, Set(2), Set(2), Set(2, RECOVERY), 1))
      .then(acceptRoot(3, 1)).then(detectRoot(3, 2))
      .expect(s.rootHalted.get(3)).then(acceptRoot(3, 2)).fail()

  run rootForkReviewedTest =
    init.then(updateRoot(1, Set(1), Set(1), Set(1, 2, NEW_RECOVERY), 1))
      .then(updateRoot(2, Set(2), Set(2), Set(2, RECOVERY), 1))
      .then(acceptRoot(3, 1)).then(detectRoot(3, 2)).then(reviewRoot(3, 2))
      .expect(safety and s.rootPin.get(3) == 2 and s.removedSeen.get(3).contains(1))

  // After a fork halt a person picks a side, never the fork's parent:
  // that would bring back key 1, which Root 1 removed.
  run rootForkNoParentTest =
    init.then(updateRoot(1, Set(1), Set(2), Set(2, RECOVERY), 1))
      .then(updateRoot(2, Set(2), Set(2), Set(2, 3, RECOVERY), 1))
      .then(acceptRoot(3, 1)).then(detectRoot(3, 2)).then(reviewRoot(3, 0)).fail()

  // A sibling whose signatures do not verify does not halt the device.
  run invalidSiblingNoHaltTest =
    init.then(updateRoot(1, Set(1), Set(1), Set(1, 2, NEW_RECOVERY), 1)).then(acceptRoot(2, 1))
      .then(stolenRoot(Set(), Set(), 0, Set(2, NEW_RECOVERY))).then(detectRoot(2, 2)).fail()

  // A restored backup cannot lower the highest term the Authority issued
  // in: after term 3 it issues neither in term 2 nor in term 1 again.
  run backupKeepsTopTermTest =
    init.then(grant(Set(2), 1, 0, Set())).then(grant(Set(2), 1, 0, Set()))
      .then(issueFirst(1, 2)).then(restoreBackup(1)).then(issueFirst(1, 1)).fail()
  run backupKeepsTopTermIssueTest =
    init.then(grant(Set(2), 1, 0, Set())).then(issueFirst(1, 1)).then(restoreBackup(1))
      .then(issue(1, Set(), Set())).fail()

  // A restored backup makes the Authority sign seq 1 twice; a device that
  // pinned one of them halts when it sees the other, until a new term.
  run equivocationHaltsTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set())).then(accept(2, 1))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set()))
      .then(detect(2, 2)).expect(s.halted.get(2) == 1)
      .then(accept(2, 2)).fail()

  // The second push moved the tag: device 3, which pinned the newer
  // record, cannot see the older one until it scans; then it halts. The
  // Authority's own scan stops it issuing again in that term.
  run untaggedForkTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set()))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set()))
      .expect(s.untagged == Set(1) and not(noHiddenFork))
      .then(accept(3, 2)).then(detect(3, 1)).fail()
  run untaggedForkScanTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set()))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set()))
      .then(accept(3, 2)).then(scan(3)).then(detect(3, 1)).expect(s.halted.get(3) == 1)
  // A device still on genesis scans and reports the fork it is on
  // neither side of.
  run untaggedForkGenesisScanTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set()))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set()))
      .then(scan(3)).then(detectFound(3, 1, 2)).expect(s.halted.get(3) == 1)
  run noIssueOverForkTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set()))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set())).then(issue(1, Set(3), Set())).fail()

  run haltEndsWithNewTermTest =
    init.then(saveBackup(1)).then(issue(1, Set(), Set())).then(accept(2, 1))
      .then(restoreBackup(1)).then(issue(1, Set(4), Set())).then(detect(2, 2))
      .then(grant(Set(2), 3, 1, Set())).then(issueFirst(3, 1)).then(accept(2, 3))
      .expect(safety and s.halted.get(2) == 0 and s.pin.get(2) == 3)
      // The old term's fork no longer halts the new term.
      .then(detect(2, 2)).fail()

  // Appointed for terms 2 and 3, an Authority that first issued in term 3
  // never issues in term 2 afterwards.
  run issueFirstKeepsNewestTermTest =
    init.then(grant(Set(1), 3, 0, Set())).then(grant(Set(1), 3, 0, Set()))
      .then(issueFirst(3, 2)).then(issueFirst(3, 1)).fail()

  // A Recovery-only term between the pin and a device-signed term still
  // needs review: the device does not follow the device-signed term.
  run recoveryOnlyOnPathTest =
    init.then(grant(Set(RECOVERY), 2, 0, Set())).then(issueFirst(2, 1)).then(review(2, 1))
      .then(grant(Set(2), 3, 1, Set())).then(issueFirst(3, 2)).then(accept(1, 2)).fail()
  run recoveryOnlyOnPathReviewedTest =
    init.then(grant(Set(RECOVERY), 2, 0, Set())).then(issueFirst(2, 1)).then(review(2, 1))
      .then(grant(Set(2), 3, 1, Set())).then(issueFirst(3, 2)).then(review(1, 2))
      .expect(safety and s.reviewed.get(1).contains(1))

  // An Authority that followed a handover never issues in its old term.
  run noIssueAfterHandoverTest =
    init.then(issue(1, Set(), Set())).then(accept(1, 1)).then(accept(2, 1))
      .then(grant(Set(2), 3, 1, Set())).then(issueFirst(3, 1)).then(accept(1, 2))
      .then(issue(1, Set(), Set())).fail()

  // The old Authority removes 4 after the Grant named its base: the new
  // Authority continues from that later Anchor, and device 2, which saw
  // the removal, follows.
  run firstAnchorAfterBaseTest =
    init.then(grant(Set(1), 3, 0, Set())).then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(issueFirstFrom(3, 1, 1)).then(accept(2, 2))
      .expect(safety and anchor(s, 2).prev == 1 and not(anchor(s, 2).members.contains(41)))

  // Member 4 is removed, the Authority adds 4 back and hands over from
  // there: device 2 follows without counting 4 revoked.
  run reapprovalBeforeHandoverTest =
    init.then(issue(1, Set(4), Set())).then(accept(2, 1))
      .then(issue(1, Set(), Set(4))).then(accept(1, 1)).then(accept(1, 2))
      .then(grant(Set(1), 3, 2, Set())).then(issueFirst(3, 1)).then(accept(2, 3))
      .expect(safety and anchor(s, s.pin.get(2)).members.contains(41))

  // A Root update carries the current Grant: the Authority keeps issuing
  // and devices keep following it under the new Root.
  run carriedGrantStaysActiveTest =
    init.then(updateRoot(1, Set(1), Set(1), Set(1, 2, RECOVERY), 1)).then(acceptRoot(1, 1)).then(acceptRoot(2, 1))
      .expect(active(s, 2, 0) and s.roots.get(1).grants == Set(0))
      .then(issue(1, Set(4), Set())).then(accept(2, 1))
      .expect(safety and not(noCarriedGrant))

  // A Root update that leaves the Grant out ends that Authority: it stops
  // issuing, and a device that moved to the new Root does not follow an
  // Anchor it issued before learning of it.
  run endedAuthorityTest =
    init.then(endAuthority(2, Set(2), Set(2), Set(1, 2, RECOVERY), 1)).then(acceptRoot(2, 1))
      .expect(historical(s, 2, 0) and not(active(s, 2, 0)) and not(noEndedPin))
      .then(issue(1, Set(4), Set())).then(accept(2, 1)).fail()
  run endedAuthorityStopsIssuingTest =
    init.then(endAuthority(2, Set(2), Set(2), Set(1, 2, RECOVERY), 1)).then(acceptRoot(1, 1))
      .then(issue(1, Set(4), Set())).fail()

  // After the Root ended an Authority, a later update by a device still
  // pinned there does not carry it again, and a new Grant under the
  // current Root takes over.
  run endedNotCarriedAgainTest =
    init.then(endAuthority(2, Set(2), Set(2), Set(1, 2, RECOVERY), 1)).then(acceptRoot(1, 1)).then(acceptRoot(2, 1))
      .then(updateRoot(1, Set(1), Set(1), Set(1, 2, RECOVERY), 1)).then(acceptRoot(2, 2))
      .expect(s.roots.get(2).grants == Set() and not(active(s, 2, 0)))
      .then(grant(Set(2), 2, 0, Set())).then(issueFirst(2, 1)).then(accept(2, 1))
      .expect(safety and active(s, 2, 1))

  // A key of the old Root signs a Grant for the old Root after the update:
  // it is historically valid but no Root carries it, so it stays inactive.
  run oldRootKeyGrantInactiveTest =
    init.then(updateRoot(2, Set(2), Set(2), Set(2, NEW_RECOVERY), 1)).then(acceptRoot(2, 1))
      .then(steal(1)).then(stolenGrant(Set(1), 0, 2, THIEF, 0, Set()))
      .expect(historical(s, 2, 1) and not(active(s, 2, 1)))
      .then(stolenAnchor(1, 0, MEMBERS)).then(accept(2, 1)).fail()

  // Revoking only the write right keeps the member reading; a later
  // Anchor that gives the write right back without re-approval on the
  // device's path is still refused after a jump.
  run writeRevokedReadKeptTest =
    init.then(issueRights(1, Set(42), Set())).then(accept(2, 1))
      .expect(safety and anchor(s, 1).members.contains(41) and not(anchor(s, 1).members.contains(42))
        and s.revoked.get(2) == Set(42) and not(noWriteOnlyRevocation))
  // Removing the read right removes the write right with it.
  run readRevokedTakesWriteTest =
    init.then(issueRights(1, Set(41), Set())).then(accept(2, 1))
      .expect(safety and not(anchor(s, 1).members.contains(42)) and s.revoked.get(2) == Set(41, 42))
  // A thief's Anchor that lets someone write without reading is refused.
  run writeWithoutReadRefusedTest =
    init.then(steal(1)).then(stolenAnchor(0, 0, MEMBERS.exclude(Set(21)))).then(accept(2, 1)).fail()

  // Never zero admins: a Root whose device keys alone cannot meet its
  // threshold is refused, whether only codes are left or the threshold
  // counts a code.
  run codeOnlyRootRefusedTest =
    init.then(updateRoot(1, Set(1), Set(RECOVERY, NEW_RECOVERY), Set(RECOVERY, NEW_RECOVERY), 1)).fail()
  run thresholdNeedsCodeRefusedTest =
    init.then(updateRoot(1, Set(1), Set(2, RECOVERY), Set(2, RECOVERY), 2)).fail()
  // A thief's Root that leaves only codes is refused even after review.
  run thiefCodeOnlyRootRefusedTest =
    init.then(steal(RECOVERY)).then(stolenRoot(Set(RECOVERY), Set(RECOVERY), 0, Set(RECOVERY)))
      .then(reviewRoot(2, 1)).fail()
  run adminHandoverKeepsAdminTest =
    init.then(updateRoot(1, Set(1), Set(2), Set(2, RECOVERY), 1)).expect(adminsRemain and safety)

}
