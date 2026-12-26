// -*- mode: Bluespec; -*-
// The scope key tree of spec/next/keys.md, symbolically: rLKH (Panjwani,
// TCC 2007) with person keys, taint (Tainted TreeKEM) and devices an admin
// suspends and resumes.
//
// Secrets are opaque ints. A wrap (payload, key) published in storage lets
// anyone who knows the secret `key` learn `payload`. Storage is public to
// everyone who ever had access (GitHub read access is not revoked by the
// protocol), so every wrap ever published counts, and nobody forgets a
// secret. What a party can know is the closure of its own secrets over all
// published wraps. A device's identity secret is -device.
//
// The tree is binary with four leaf slots (the 4-ary tree of keys.md has
// the same rules per level): slots 0..3, node 4 over slots 0 and 1, node 5
// over slots 2 and 3, root 6 over nodes 4 and 5. Persons 1..3 have devices
// 10p + 1 and 10p + 2. Authority devices are 91 and 92. A person joins at
// most once; joining again is a new person (new person key).
//
// MUTANT selects a broken variant that the safety invariant must catch
// (Taskfile spec/next): 0 the specified protocol, 1 no taint rule, 2 the
// root is not refreshed, 3 a join wraps the parent to the new leaf instead
// of refreshing the path, 4 a refreshed node is also wrapped to its own
// previous secret, 5 removing a device keeps the person key, 6 adding or
// resuming a device wraps the person's current key to it without a refresh,
// 7 a device catching up compares approvals with its pin even across a
// reviewed handover, 8 resuming a device keeps its old approval value.
//
// Catching up (keys.md, Catching up after a long sleep): one observer
// device pins the roster (`observe`) and later reads only the current
// roster. For a device it saw revoked it decides by the `approval` value:
// accepted again only if the current roster lists it active with another
// value than its baseline (the pin, or the first Anchor of the newest
// reviewed handover it crossed). The ghost `reapproved` replays every
// Anchor instead; `catchUp` requires both to agree.
module next_keys_core {
  const MUTANT: int

  type State = {
    slots: int -> int,        // slot -> person, or NONE
    leaf: int -> int,         // slot -> person secret, or NONE
    node: int -> int,         // 4, 5, 6 -> node secret
    wraps: Set[(int, int)],   // (payload, key), every wrap ever published
    madeBy: int -> int,       // secret -> Authority device that drew it
    gen: int -> Set[int],     // Authority device -> secrets it drew
    status: int -> int,       // device -> 0 never added, 1 active, 2 suspended, 3 removed
    synced: int -> int,       // device -> generation it last derived
    auth: int,
    distrusted: Set[int],
    roots: List[int],         // root secret per generation
    joined: int -> int,       // person -> generation it joined, or NONE
    unseen: int -> Set[int],  // ghost: device -> generations it must never open
    pausedAt: int -> int,     // ghost: device -> generation its suspension made, or NONE
    resumed: bool,            // ghost for the probe
    next: int,
    approval: int -> int,     // device -> approval value in the current roster, or NONE
    watching: bool,           // the observer has pinned
    pinStatus: int -> int,    // the observer's pinned roster: device -> status
    pinApproval: int -> int,  //   and approval value
    baseApproval: int -> int, // approvals at the observer's baseline (pin or reviewed handover)
    reapproved: Set[int],     // ghost: devices explicitly (re)approved after that baseline
    crossed: bool,            // ghost for the probe: a reviewed handover after the pin
  }

  pure val NONE = -1000
  pure val PERSONS = Set(1, 2, 3)
  pure val SLOTS = Set(0, 1, 2, 3)
  pure val AUTHS = Set(91, 92)
  pure val MAX_GEN = 9
  pure def devicesOf(p: int): Set[int] = Set(10 * p + 1, 10 * p + 2)
  pure val DEVICES = PERSONS.map(p => devicesOf(p)).flatten()
  pure def personOf(d: int): int = d / 10
  pure def parent(slot: int): int = if (slot < 2) 4 else 5
  pure def leavesOf(n: int): Set[int] = if (n == 4) Set(0, 1) else Set(2, 3)

  var s: State

  // ---- Knowledge ----

  pure def close(start: Set[int], ws: Set[(int, int)]): Set[int] =
    1.to(6).fold(start, (k, _) => k.union(ws.filter(w => k.contains(w._2)).map(w => w._1)))

  pure def knowsDevice(st: State, d: int): Set[int] = close(Set(-d), st.wraps)
  pure def knowsAuth(st: State, a: int): Set[int] = close(st.gen.get(a).union(Set(-a)), st.wraps)
  pure def root(st: State): int = st.node.get(6)
  pure def generation(st: State): int = st.roots.length() - 1
  pure def slotOf(st: State, p: int): int =
    SLOTS.fold(NONE, (acc, sl) => if (st.slots.get(sl) == p) sl else acc)
  pure def inTree(st: State, p: int): bool = slotOf(st, p) != NONE
  pure def active(st: State, d: int): bool = st.status.get(d) == 1

  // The wraps of the current tree alone: person keys to active devices,
  // nodes to their present children, the root to both nodes.
  pure def currentWraps(st: State): Set[(int, int)] =
    SLOTS.filter(sl => st.slots.get(sl) != NONE)
      .map(sl => devicesOf(st.slots.get(sl)).filter(d => active(st, d)).map(d => (st.leaf.get(sl), -d)))
      .flatten()
      .union(Set(4, 5).map(n => leavesOf(n).filter(sl => st.slots.get(sl) != NONE)
        .map(sl => (st.node.get(n), st.leaf.get(sl)))).flatten())
      .union(Set((st.node.get(6), st.node.get(4)), (st.node.get(6), st.node.get(5))))

  // ---- Changes, all made by the current Authority ----

  // Draw a secret.
  pure def draw(st: State, a: int): (State, int) =
    (st.with("next", st.next + 1)
       .with("madeBy", st.madeBy.put(st.next, a))
       .with("gen", st.gen.put(a, st.gen.get(a).union(Set(st.next)))), st.next)

  // New person key for the person in `slot`, wrapped to its active devices.
  pure def newLeaf(st: State, slot: int): State =
    val r = draw(st, st.auth)
    val st1 = r._1
    val sec = r._2
    val p = st1.slots.get(slot)
    st1.with("leaf", st1.leaf.put(slot, sec))
       .with("wraps", st1.wraps.union(devicesOf(p).filter(d => active(st1, d)).map(d => (sec, -d))))

  // A fresh secret for inner node n, wrapped to its present children's
  // current secrets.
  pure def refreshNode(st: State, n: int): State =
    val r = draw(st, st.auth)
    val st1 = r._1
    val ns = r._2
    val kids = leavesOf(n).filter(sl => st1.slots.get(sl) != NONE).map(sl => (ns, st1.leaf.get(sl)))
    val self = if (MUTANT == 4) Set((ns, st1.node.get(n))) else Set()
    st1.with("node", st1.node.put(n, ns)).with("wraps", st1.wraps.union(kids).union(self))

  // A fresh root over both inner nodes' current secrets: one new
  // generation, as one Anchor publishes one tree.
  pure def newRoot(st: State): State =
    val r = draw(st, st.auth)
    val st1 = r._1
    val rs = if (MUTANT == 2) st.node.get(6) else r._2
    st1.with("node", st1.node.put(6, rs))
       .with("wraps", st1.wraps.union(Set((rs, st1.node.get(4)), (rs, st1.node.get(5)))))
       .with("roots", st1.roots.append(rs))

  // Refresh path(slot): its inner node, then the root.
  pure def refresh(st: State, slot: int): State = newRoot(refreshNode(st, parent(slot)))

  // Everything again: every person key, every inner node and the root
  // (taint rule), still one generation.
  pure def refreshAll(st: State): State =
    val st1 = SLOTS.filter(sl => st.slots.get(sl) != NONE).fold(st, (acc, sl) => newLeaf(acc, sl))
    newRoot(refreshNode(refreshNode(st1, 4), 5))

  pure def withRoots(st: State, k: int): bool = generation(st) < k

  // An explicit (re)approval of device d by the Authority: a new random
  // approval value (modelled as a fresh int) in the roster.
  pure def approve(st: State, d: int): State =
    st.with("approval", st.approval.put(d, st.next)).with("next", st.next + 1)
      .with("reapproved", if (st.watching) st.reapproved.union(Set(d)) else st.reapproved)

  action addPerson(p: int, slot: int): bool = all {
    withRoots(s, MAX_GEN),
    s.joined.get(p) == NONE,
    s.slots.get(slot) == NONE,
    val st1 = s.with("slots", s.slots.put(slot, p))
                .with("status", s.status.put(10 * p + 1, 1))
    val st2 = newLeaf(st1, slot)
    val st3 = if (MUTANT == 3)
      // MLS-style shortcut: hand the new leaf the current parent secret
      st2.with("wraps", st2.wraps.union(Set((st2.node.get(parent(slot)), st2.leaf.get(slot)))))
         .with("roots", st2.roots.append(st2.node.get(6)))
    else refresh(st2, slot)
    s' = approve(st3, 10 * p + 1).with("joined", st3.joined.put(p, generation(st3)))
            .with("unseen", st3.unseen.put(10 * p + 1, 0.to(generation(st3) - 1)))
  }

  // A new device joins its person (an admin approved its enrollment, or a
  // suspended one comes back): new person key for every active device of
  // the person, path refreshed, so the device opens nothing from before.
  pure def admitDevice(st: State, d: int): State =
    val slot = slotOf(st, personOf(d))
    val st1 = st.with("status", st.status.put(d, 1))
    if (MUTANT == 6) st1.with("wraps", st1.wraps.union(Set((st1.leaf.get(slot), -d))))
    else refresh(newLeaf(st1, slot), slot)

  action addDevice(d: int): bool = all {
    withRoots(s, MAX_GEN), s.status.get(d) == 0, inTree(s, personOf(d)),
    val st1 = approve(admitDevice(s, d), d)
    s' = st1.with("unseen", st1.unseen.put(d, 0.to(generation(st1) - 1))),
  }

  // Remove or suspend devices (lost, removed, or suspended by an admin), all
  // in one Anchor: each affected person gets a new person key or, with no
  // active device left, leaves the tree; each affected inner node is made
  // again once, and the root once, so the Anchor is one generation.
  pure def dropDevices(st: State, ds: Set[int], next_status: int): State =
    val slots = ds.map(d => slotOf(st, personOf(d)))
    val st0 = st.with("status", ds.fold(st.status, (m, d) => m.put(d, next_status)))
    val st1 = st0.with("pausedAt", ds.fold(st0.pausedAt, (m, d) => m.put(d, if (next_status == 2) generation(st) + 1 else NONE)))
    val st2 = slots.fold(st1, (acc, slot) =>
      if (devicesOf(acc.slots.get(slot)).exists(o => active(acc, o)))
        if (MUTANT == 5) acc else newLeaf(acc, slot)
      else
        acc.with("slots", acc.slots.put(slot, NONE)).with("leaf", acc.leaf.put(slot, NONE)))
    newRoot(slots.map(sl => parent(sl)).fold(st2, (acc, n) => refreshNode(acc, n)))

  pure def dropDevice(st: State, d: int, next_status: int): State = dropDevices(st, Set(d), next_status)

  action removeDevice(d: int): bool = all {
    withRoots(s, MAX_GEN), active(s, d), inTree(s, personOf(d)),
    s' = dropDevice(s, d, 3),
  }

  action removePerson(p: int): bool = all {
    withRoots(s, MAX_GEN), inTree(s, p),
    val slot = slotOf(s, p)
    val st1 = s.with("status", devicesOf(p).fold(s.status, (m, d) => m.put(d, 3)))
               .with("slots", s.slots.put(slot, NONE)).with("leaf", s.leaf.put(slot, NONE))
    s' = refresh(st1, slot)
  }

  // An admin suspends idle devices by hand, any number in one Anchor.
  action suspend(ds: Set[int]): bool = all {
    withRoots(s, MAX_GEN), ds.size() > 0,
    ds.forall(d => active(s, d) and inTree(s, personOf(d))),
    s' = dropDevices(s, ds, 2),
  }

  // An admin approves a suspended device's resume request. Either way the
  // person gets a new person key and the path is refreshed: if the person
  // still has a leaf, as for a new device; if it left the tree with its
  // last device, in a free slot. The device opens only the current root,
  // nothing from while it was paused.
  action resume(d: int, free: int): bool = all {
    withRoots(s, MAX_GEN), s.status.get(d) == 2,
    val p = personOf(d)
    val st0 = s.with("resumed", true)
    val st1a = if (inTree(s, p)) admitDevice(st0, d)
      else refresh(newLeaf(st0.with("status", st0.status.put(d, 1)).with("slots", st0.slots.put(free, p)), free), free)
    val st1 = if (MUTANT == 8) st1a.with("reapproved", if (s.watching) st1a.reapproved.union(Set(d)) else st1a.reapproved)
      else approve(st1a, d)
    all {
      inTree(s, p) or s.slots.get(free) == NONE,
      s' = st1.with("unseen", st1.unseen.put(d, st1.unseen.get(d).union(s.pausedAt.get(d).to(generation(st1) - 1))))
              .with("pausedAt", st1.pausedAt.put(d, NONE)),
    },
  }

  // An active device syncs: it derives the current data key from the
  // current tree alone.
  action sync(d: int): bool = all {
    active(s, d), inTree(s, personOf(d)),
    s' = s.with("synced", s.synced.put(d, generation(s))),
  }

  // The Authority device is replaced because it is no longer trusted: the
  // new one makes again every secret the old one made.
  action distrust: bool = all {
    withRoots(s, MAX_GEN), s.distrusted.size() == 0,
    val b = if (s.auth == 91) 92 else 91
    val st1 = s.with("distrusted", s.distrusted.union(Set(s.auth))).with("auth", b)
    s' = if (MUTANT == 1) st1 else refreshAll(st1),
  }

  // The observer pins the current roster (and later goes to sleep).
  action observe: bool = all {
    not(s.watching),
    s' = s.with("watching", true).with("pinStatus", s.status).with("pinApproval", s.approval)
          .with("baseApproval", s.approval).with("reapproved", Set()),
  }

  // A handover with no verified path from the observer's pin (its base
  // skips the pin), which the observer follows only after review. A
  // Recovery-only Grant whose base descends from the pin is reviewed too,
  // but its path is verified, so it is not this action: the pin stays the
  // baseline and the path's re-approvals count. The new Authority
  // carries the roster; with `redraw` it also draws new approval values for
  // everyone it lists, which is an addition "on the way" and re-approves
  // nobody (README, Trust plane). Approvals after this first Anchor count.
  action reviewedHandover(redraw: bool): bool = all {
    s.watching,
    val listed = DEVICES.filter(d => s.status.get(d) == 1 or s.status.get(d) == 2)
    val st1 = if (redraw) listed.fold(s, (acc, d) => acc.with("approval", acc.approval.put(d, acc.next)).with("next", acc.next + 1))
      else s
    s' = st1.with("baseApproval", st1.approval).with("reapproved", Set()).with("crossed", true),
  }

  action idle: bool = s' = s

  action init = s' = {
    slots: SLOTS.mapBy(_ => NONE), leaf: SLOTS.mapBy(_ => NONE),
    node: Map(4 -> 1, 5 -> 2, 6 -> 3),
    wraps: Set((3, 1), (3, 2)),
    madeBy: Map(1 -> 91, 2 -> 91, 3 -> 91),
    gen: Map(91 -> Set(1, 2, 3), 92 -> Set()),
    status: DEVICES.mapBy(_ => 0), synced: DEVICES.mapBy(_ => NONE),
    auth: 91, distrusted: Set(), roots: [3],
    joined: PERSONS.mapBy(_ => NONE), resumed: false, next: 4,
    unseen: DEVICES.mapBy(_ => Set()), pausedAt: DEVICES.mapBy(_ => NONE),
    approval: DEVICES.mapBy(_ => NONE), watching: false,
    pinStatus: DEVICES.mapBy(_ => 0), pinApproval: DEVICES.mapBy(_ => NONE),
    baseApproval: DEVICES.mapBy(_ => NONE), reapproved: Set(), crossed: false,
  }

  action step = any {
    nondet p = PERSONS.oneOf()
    nondet sl = SLOTS.oneOf()
    addPerson(p, sl),
    nondet d = DEVICES.oneOf()
    addDevice(d),
    nondet d = DEVICES.oneOf()
    nondet free = SLOTS.oneOf()
    any { removeDevice(d), resume(d, free), sync(d) },
    nondet ds = DEVICES.powerset().oneOf()
    suspend(ds),
    nondet p = PERSONS.oneOf()
    removePerson(p),
    distrust,
    observe,
    nondet redraw = Bool.oneOf()
    reviewedHandover(redraw),
    idle,
  }

  // ---- Properties ----

  // Nobody without current access can open the current root (and so the
  // data key): removed and suspended devices, devices never added, and a
  // distrusted Authority device, each with every wrap ever published.
  val secrecy: bool =
    DEVICES.forall(d => (active(s, d) and inTree(s, personOf(d))) or not(knowsDevice(s, d).contains(root(s))))
    and s.distrusted.forall(a => not(knowsAuth(s, a).contains(root(s))))

  // A device never opens a root from before it was added or from while
  // it was suspended (current access aside).
  val noPastForJoiner: bool =
    DEVICES.forall(d => s.unseen.get(d).forall(i => s.roots[i] == root(s) or not(knowsDevice(s, d).contains(s.roots[i]))))

  // No current secret was made by a distrusted Authority device.
  val untainted: bool =
    Set(4, 5, 6).map(n => s.node.get(n)).union(SLOTS.filter(sl => s.slots.get(sl) != NONE).map(sl => s.leaf.get(sl)))
      .forall(x => not(s.distrusted.contains(s.madeBy.get(x))))

  // The current tree is published, and it alone gets every active device
  // to the current root, however many generations it missed.
  val presentSuffices: bool =
    val cur = currentWraps(s)
    cur.subseteq(s.wraps) and
    DEVICES.forall(d => not(active(s, d) and inTree(s, personOf(d))) or close(Set(-d), cur).contains(root(s)))

  // The observer saw these devices revoked (suspended or removed) at its pin.
  pure def revokedAtPin(st: State): Set[int] =
    DEVICES.filter(d => st.pinStatus.get(d) == 2 or st.pinStatus.get(d) == 3)

  // Catching up from the current roster alone (keys.md) accepts a device
  // the observer saw revoked exactly when replaying every Anchor would: an
  // explicit re-approval after its baseline.
  pure def skipAccepts(st: State, d: int): bool =
    active(st, d) and st.approval.get(d) != (if (MUTANT == 7) st.pinApproval else st.baseApproval).get(d)
  pure def replayAccepts(st: State, d: int): bool = active(st, d) and st.reapproved.contains(d)
  val catchUp: bool =
    not(s.watching) or revokedAtPin(s).forall(d => skipAccepts(s, d) == replayAccepts(s, d))

  val safety: bool = secrecy and noPastForJoiner and untainted and presentSuffices and catchUp

  // ---- Probes: situations the exploration must reach ----

  // A device that missed three or more generations derives the root again.
  val noSleeperBack: bool =
    not(DEVICES.exists(d => active(s, d) and inTree(s, personOf(d)) and s.synced.get(d) != NONE
      and s.synced.get(d) + 3 <= generation(s)))
  val noResume: bool = not(s.resumed)
  val noDistrust: bool = s.distrusted.size() == 0 or generation(s) < 4
  val noSuspended: bool = not(DEVICES.exists(d => s.status.get(d) == 2))
  // A device the observer saw suspended is resumed after a reviewed handover.
  val noCrossedResume: bool = not(s.crossed and revokedAtPin(s).exists(d => replayAccepts(s, d)))
}

module next_keys { import next_keys_core(MUTANT = 0).* }
module next_keys_noTaint { import next_keys_core(MUTANT = 1).* }
module next_keys_keepRoot { import next_keys_core(MUTANT = 2).* }
module next_keys_joinShortcut { import next_keys_core(MUTANT = 3).* }
module next_keys_selfWrap { import next_keys_core(MUTANT = 4).* }
module next_keys_keepPersonKey { import next_keys_core(MUTANT = 5).* }
module next_keys_reuseSeed { import next_keys_core(MUTANT = 6).* }
module next_keys_pinApproval { import next_keys_core(MUTANT = 7).* }
module next_keys_keepApproval { import next_keys_core(MUTANT = 8).* }

// Examples of the specified protocol (quint test --main next_keys_test).
module next_keys_test {
  import next_keys_core(MUTANT = 0).*

  // Removing one of a person's two devices: the removed device opens no
  // new secret, the other one still reaches the root.
  run removeDeviceTest =
    init.then(addPerson(1, 0)).then(addDevice(12)).then(addPerson(2, 1)).then(removeDevice(11))
      .expect(safety and not(knowsDevice(s, 11).contains(root(s))) and knowsDevice(s, 12).contains(root(s)))

  // A device that missed three generations gets to the root from the
  // current tree alone.
  run sleeperTest =
    init.then(addPerson(1, 0)).then(sync(11)).then(addPerson(2, 1)).then(addPerson(3, 2)).then(removePerson(2))
      .expect(safety and s.synced.get(11) + 3 <= generation(s) and close(Set(-11), currentWraps(s)).contains(root(s)))

  // An admin suspends an idle device and later resumes it.
  run suspendTest =
    init.then(addPerson(1, 0)).then(addPerson(2, 2)).then(suspend(Set(11)))
      .expect(safety and s.status.get(11) == 2 and not(knowsDevice(s, 11).contains(root(s))))
      .then(resume(11, 0)).expect(safety and knowsDevice(s, 11).contains(root(s)))

  // Both of a person's devices are paused, so it leaves the tree; an
  // admin resumes one, which gets a fresh leaf and only the current root.
  run dormantPersonTest =
    init.then(addPerson(1, 0)).then(addDevice(12)).then(addPerson(2, 2)).then(addDevice(22)).then(suspend(Set(11, 12, 21, 22)))
      .expect(safety and not(inTree(s, 1)) and not(inTree(s, 2))
        and DEVICES.forall(d => s.status.get(d) != 1))
      .then(resume(11, 1))
      .expect(safety and inTree(s, 1) and knowsDevice(s, 11).contains(root(s))
        and not(knowsDevice(s, 11).contains(s.roots[generation(s) - 1])))

  // Several devices suspended together are one Anchor: one generation.
  run batchSuspendTest =
    init.then(addPerson(1, 0)).then(addDevice(12)).then(addPerson(2, 2)).then(addDevice(22))
      .expect(generation(s) == 4).then(suspend(Set(11, 12, 21))).expect(generation(s) == 5)
      .expect(safety and s.status.get(11) == 2 and s.status.get(12) == 2 and not(inTree(s, 1))
        and s.status.get(21) == 2 and s.status.get(22) == 1 and inTree(s, 2))

  // A distrusted Authority device knows nothing current after the new one
  // made everything again.
  run distrustTest =
    init.then(addPerson(1, 0)).then(addPerson(2, 3))
      .expect(generation(s) == 2).then(distrust)
      .expect(safety and generation(s) == 3 and not(knowsAuth(s, 91).contains(root(s))))

  // A device added to an existing person, or resumed after a pause, opens
  // no root from before (MUTANT 6 fails these).
  run addDeviceTest =
    init.then(addPerson(1, 0)).then(addPerson(2, 1)).then(addDevice(12))
      .expect(safety and not(knowsDevice(s, 12).contains(s.roots[2])) and knowsDevice(s, 12).contains(root(s)))

  run resumeGapTest =
    init.then(addPerson(1, 0)).then(addDevice(12)).then(suspend(Set(12))).then(addPerson(2, 1)).then(resume(12, 0))
      .expect(safety and not(knowsDevice(s, 12).contains(s.roots[3])) and not(knowsDevice(s, 12).contains(s.roots[4]))
        and knowsDevice(s, 12).contains(root(s)))

  // A device the observer saw suspended comes back: after a resume it is
  // accepted again from the current roster alone; a reviewed handover that
  // redraws every approval value re-approves nobody, and only a resume
  // after it counts (MUTANT 7 fails the second, MUTANT 8 the first).
  run catchUpTest =
    init.then(addPerson(1, 0)).then(addDevice(12)).then(suspend(Set(12))).then(observe)
      .then(addPerson(2, 1)).then(resume(12, 0))
      .expect(safety and skipAccepts(s, 12) and replayAccepts(s, 12))

  run reviewedCatchUpTest =
    init.then(addPerson(1, 0)).then(addDevice(12)).then(suspend(Set(12))).then(observe)
      .then(resume(12, 0)).then(reviewedHandover(true))
      .expect(safety and not(skipAccepts(s, 12)))
      .then(suspend(Set(12))).then(resume(12, 0))
      .expect(safety and skipAccepts(s, 12))

  // A person who joins later cannot open earlier roots.
  run joinTest =
    init.then(addPerson(1, 0)).then(addPerson(2, 1))
      .expect(safety and not(knowsDevice(s, 21).contains(s.roots[1])) and knowsDevice(s, 11).contains(s.roots[1]))
}
