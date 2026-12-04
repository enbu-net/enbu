// -*- mode: Bluespec; -*-
//
// The examples of pkg/wsp/control_merge_test.go on the model: the same
// histories must merge to the same Controls in the model and in Go.
module control_test {
  import control.* from "./control"

  // Principals with the member role, some of them admins, as withPeople in
  // pkg/wsp/actor_test.go.
  pure def people(members: Set[str], admins: Set[str]): Content = {
    members: members, admin: admins, member: members, viewer: Set(), editor: Set(), restricted: false, listed: false,
  }

  pure def genesisDag(c: Content, founder: str): int -> Node =
    IDS.mapBy(x => if (x == GENESIS) {
      parents: Set(), height: 0, author: founder, content: c, anc: Set(GENESIS),
      approved: c.members, granted: readers(c),
    } else UNUSED)

  // child adds a single-parent Control and requires the parent's policy to
  // accept it, as d.child in the Go tests.
  // A Control the policy refuses is recorded with the author "refused", which
  // accepted() reports.
  pure def child(dag: int -> Node, id: int, parent: int, author: str, c: Content): int -> Node =
    if (authorized(dag.get(parent).content, c, author)) addNode(dag, id, Set(parent), author, c)
    else dag.set(id, { ...UNUSED, author: "refused" })

  pure def accepted(dag: int -> Node): bool = IDS.forall(x => dag.get(x).author != "refused")

  pure def sameContent(a: Content, b: Content): bool = a == b

  // TestMergeKeepsConcurrentApprovals
  run keepsConcurrentApprovalsTest = {
    val d0 = genesisDag(people(Set("alice", "bob"), Set("alice", "bob")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice", "bob", "carol"), Set("alice", "bob")))
    val d2 = child(d1, 2, 0, "bob", people(Set("alice", "bob", "dave"), Set("alice", "bob")))
    val m = merge(d2, Set(1, 2))
    assert(accepted(d2) and m.ok and sameContent(m.content, people(Set("alice", "bob", "carol", "dave"), Set("alice", "bob"))))
  }

  // TestMergeDiscardsTheBranchOfARemovedAdmin
  run discardsTheBranchOfARemovedAdminTest = {
    val d0 = genesisDag(people(Set("alice", "bob"), Set("alice", "bob")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice", "carol"), Set("alice")))
    val d2 = child(d1, 2, 1, "alice", people(Set("alice", "carol"), Set("alice", "carol")))
    // bob forks from the older Control after its removal and adds mallory.
    val d3 = child(d2, 3, 0, "bob", people(Set("alice", "bob", "mallory"), Set("alice", "bob", "mallory")))
    val m = merge(d3, Set(2, 3))
    assert(accepted(d3) and m.ok and sameContent(m.content, people(Set("alice", "carol"), Set("alice", "carol"))))
  }

  // TestMergeOfARemovedAdminRemovingItsRemover: nobody is left, so the fork
  // cannot be joined.
  run removedAdminRemovingItsRemoverTest = {
    val d0 = genesisDag(people(Set("alice", "bob"), Set("alice", "bob")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice", "carol"), Set("alice", "carol")))
    val d2 = child(d1, 2, 0, "bob", people(Set("bob", "mallory"), Set("bob", "mallory")))
    assert(accepted(d2) and not(merge(d2, Set(1, 2)).ok))
  }

  // TestMergeOfMutualRemovalKeepsTheIntersection
  run mutualRemovalKeepsTheIntersectionTest = {
    val d0 = genesisDag(people(Set("alice", "bob", "carol"), Set("alice", "bob", "carol")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice", "carol", "dave"), Set("alice", "carol")))
    val d2 = child(d1, 2, 0, "bob", people(Set("bob", "carol"), Set("bob", "carol")))
    val m = merge(d2, Set(1, 2))
    assert(accepted(d2) and m.ok and sameContent(m.content, people(Set("carol"), Set("carol"))) and mayResolve(d2, Set(1, 2), "carol"))
  }

  // TestMergeKeepsChangesOfAnAdminRemovedOnItsOwnBranch
  run keepsChangesOfAnAdminRemovedOnItsOwnBranchTest = {
    val d0 = genesisDag(people(Set("alice", "bob"), Set("alice", "bob")), "alice")
    val d1 = child(d0, 1, 0, "bob", people(Set("alice", "bob", "carol"), Set("alice", "bob")))
    val d2 = child(d1, 2, 1, "alice", people(Set("alice", "carol"), Set("alice")))
    val d3 = child(d2, 3, 0, "alice", people(Set("alice", "bob", "dave", "erin"), Set("alice", "bob")))
    val m = merge(d3, Set(2, 3))
    assert(accepted(d3) and m.ok and sameContent(m.content, people(Set("alice", "carol", "dave", "erin"), Set("alice"))))
  }

  // TestMergeFailsWithoutAnAdmin
  run failsWithoutAnAdminTest = {
    val d0 = genesisDag(people(Set("alice", "bob"), Set("alice", "bob")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice", "bob"), Set("bob")))
    val d2 = child(d1, 2, 0, "bob", people(Set("alice", "bob"), Set("alice")))
    assert(accepted(d2) and not(merge(d2, Set(1, 2)).ok))
  }

  // The counterexample the model checker found for
  // revokedChangesNothingEvenMutual: alice removes bob; bob, already
  // removed, forks from the older Control and removes alice. Both branches
  // are discarded, the merge keeps what both heads keep, and carol, an admin
  // of both heads, joins them: bob took alice out after its own removal.
  run removedAdminTakesItsRemoverOutTest = {
    val d0 = genesisDag(people(Set("alice", "bob", "carol"), Set("alice", "bob", "carol")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice", "carol"), Set("alice", "carol")))
    val d2 = child(d1, 2, 0, "bob", people(Set("bob", "carol"), Set("bob", "carol")))
    val m = merge(d2, Set(1, 2))
    assert(accepted(d2) and m.ok and not(m.content.members.contains("alice")))
  }

  // The counterexample for forkResolvable: two admins remove each other and
  // nobody is an admin of both heads, so no device can ever join them.
  run mutualRemovalLocksTheWorkspaceTest = {
    val d0 = genesisDag(people(Set("alice", "bob"), Set("alice", "bob")), "alice")
    val d1 = child(d0, 1, 0, "alice", people(Set("alice"), Set("alice")))
    val d2 = child(d1, 2, 0, "bob", people(Set("bob"), Set("bob")))
    assert(accepted(d2) and Set("alice", "bob").forall(d => not(mayResolve(d2, Set(1, 2), d))))
  }

  // A discarded branch removes nobody while another stands, even when the
  // union does not decide: a lifts the label and removes c, a also adds
  // erin, whom the union would let read though no head does, and c, removed,
  // forks to remove bob. The join keeps what the standing heads and the base
  // keep, so bob stays (TestMergeFallbackIgnoresADiscardedBranch).
  run discardedBranchRemovesNobodyWhenTheUnionFailsTest = {
    val g = { ...people(Set("alice", "bob", "carol"), Set("alice", "carol")), editor: Set("alice"), restricted: true, listed: true }
    val d0 = genesisDag(g, "alice")
    val d1 = child(d0, 1, 0, "alice", { ...g, members: Set("alice", "bob"), admin: Set("alice"), member: Set("alice", "bob"), restricted: false })
    val d2 = child(d1, 2, 0, "alice", { ...g, members: Set("alice", "bob", "carol", "erin"), member: Set("alice", "bob", "carol", "erin") })
    val d3 = child(d2, 3, 0, "carol", { ...g, members: Set("alice", "carol"), member: Set("alice", "carol") })
    val m = merge(d3, Set(1, 2, 3))
    val effective = Set(d3.get(1).content, d3.get(2).content, g)
    assert(accepted(d3) and not(joinOK(effective, unionJoin(g, effective)))
      and m.ok and m.content.members == Set("alice", "bob"))
  }
}
