// -*- mode: Bluespec; -*-
//
// A resolver chooses which discarded branches to keep (Control.Kept,
// wsp.MergeKeeping).
//
// Signatures cannot tell two admins removing each other from a removed admin
// forking from an older Control to remove its remover, so Merge discards both
// branches. An admin of every head may instead keep some discarded branches,
// as if they stood; its device keeps the branch it accepted before it saw the
// others (wsp.KeepAccepted). Verifiers accept the plain merge or any such
// choice. The resolver gains nothing it lacks: as an admin of every head it
// could re-approve whoever the plain merge dropped.
module control_choice {
  import control.* from "./control"

  // The heads whose branches Merge discards; only these can be kept.
  pure def discarded(dag: int -> Node, heads: Set[int]): Set[int] = {
    val base = mergeBase(dag, heads)
    heads.filter(h => not(branchStands(dag, heads, h, base)))
  }

  // merge with the branches in keep counted as standing. Like the Go code it
  // takes the union only: no fallback to what every head keeps.
  pure def mergeKeeping(dag: int -> Node, heads: Set[int], keep: Set[int]): MergeResult = {
    val base = mergeBase(dag, heads)
    val b = dag.get(base).content
    val standing = heads.filter(h => keep.contains(h) or branchStands(dag, heads, h, base))
    val effective = heads.map(h => if (standing.contains(h)) dag.get(h).content else b)
    val u = unionJoin(b, effective)
    { ok: joinOK(effective, u), content: u }
  }

  action resolveKeeping(d: Dev): bool = {
    nondet keep = discarded(dag, heads).powerset().oneOf()
    val m = mergeKeeping(dag, heads, keep)
    all {
      nextId < MAX_CONTROLS,
      heads.size() >= 2,
      keep != Set(),
      keep != heads,
      mayResolve(dag, heads, d),
      m.ok,
      dag' = addNode(dag, nextId, heads, d, m.content),
      nextId' = nextId + 1,
      lastAction' = "resolveKeeping",
      lastActor' = d,
    }
  }

  action stepChoice = {
    nondet d = DEVICES.oneOf()
    any { change(d), resolve(d), resolveKeeping(d) }
  }

  // What the choice must not break. revokedChangesNothing is left out on
  // purpose: keeping a discarded branch lets its changes count.
  val choiceSafety: bool = and {
    governed, membersApproved, readersGranted, joinNoWider,
  }

  pure def team(members: Set[str], admins: Set[str]): Content = {
    members: members, admin: admins, member: members, viewer: Set(), editor: Set(), restricted: false, listed: false,
  }

  // alice removes bob; bob, already removed, forks from the older Control and
  // removes alice. carol accepted alice's change first and keeps that branch:
  // alice stays, bob stays out.
  run carolKeepsTheBranchSheSawFirstTest = {
    val g = team(Set("alice", "bob", "carol"), Set("alice", "bob", "carol"))
    val d0 = IDS.mapBy(x => if (x == GENESIS) {
      parents: Set(), height: 0, author: "alice", content: g, anc: Set(GENESIS), approved: g.members, granted: readers(g),
    } else UNUSED)
    val r = team(Set("alice", "carol"), Set("alice", "carol"))
    val f = team(Set("bob", "carol"), Set("bob", "carol"))
    val d1 = addNode(d0, 1, Set(0), "alice", r)
    val d2 = addNode(d1, 2, Set(0), "bob", f)
    val m = mergeKeeping(d2, Set(1, 2), Set(1))
    assert(authorized(g, r, "alice") and authorized(g, f, "bob") and discarded(d2, Set(1, 2)) == Set(1, 2)
      and m.ok and m.content == r and mayResolve(d2, Set(1, 2), "carol"))
  }
}
