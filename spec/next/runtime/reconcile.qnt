// 1 and 2 descend directly from one base, 3 is a concurrent third
// writer, 4 is the reviewed result. The base's two lines are (0,0).
// A different nonzero value on the same line blocks the suggestion.
//
// MUTANT selects a broken variant that `safety` must catch:
//   1 another reviewer can accept the same proposal
//   2 it can be accepted for another file set
//   3 it can be accepted after the audience changed
//   4 it can be accepted after a third version arrived, replacing that too
module reconcile_core {
  const MUTANT: int

  type State = {
    heads: Set[int], seen: Set[int], epoch: int, checked: int,
    left: int, right: int, common: bool, writer: bool,
    resolved: bool, first: int, second: int,
    reviewer: int, target: int, checkedBy: int, checkedTarget: int,
    // Who accepted, for which file set and audience.
    byWhom: int, forTarget: int, at: int
  }
  var s: State

  action init = {
    nondet x = Set(0,1,2).oneOf()
    nondet y = Set(0,1,2).oneOf()
    nondet sameBase = Set(true,false).oneOf()
    s' = {heads: Set(), seen: Set(), epoch: 0, checked: -1,
      left: x, right: y, common: sameBase, writer: true,
      resolved: false, first: 0, second: 0,
      reviewer: 0, target: 0, checkedBy: -1, checkedTarget: -1, byWhom: -1, forTarget: -1, at: -1}
  }

  action arrive(i: int): bool = all {
    not(s.seen.contains(i)),
    s' = s.with("heads",s.heads.union(Set(i))).with("seen",s.seen.union(Set(i)))
  }
  // left changes the first line. right changes the first and sets
  // the second to 1. Zero denotes an unchanged first line.
  action inspect = all {
    s.heads == Set(1,2), s.common, s.writer,
    s.left == 0 or s.right == 0 or s.left == s.right,
    s' = s.with("checked",s.epoch)
      .with("checkedBy",s.reviewer).with("checkedTarget",s.target)
      .with("first",if (s.left == 0) s.right else s.left).with("second",1)
  }
  // Equal proposed bytes do not authorize another reviewer or file set.
  // Hold the lines and abstract head numbers constant across these changes.
  action differentReviewer = s' = s.with("reviewer",1 - s.reviewer)
  action differentTarget = s' = s.with("target",1 - s.target)
  action accept = all {
    s.checked >= 0, not(s.resolved),
    s.checkedBy == s.reviewer or MUTANT == 1, s.checkedTarget == s.target or MUTANT == 2,
    s.checked == s.epoch and s.writer or MUTANT == 3,
    s.heads == Set(1,2) or MUTANT == 4 and s.heads == Set(1,2,3),
    s' = s.with("heads",if (MUTANT == 4) Set(4) else s.heads.exclude(Set(1,2)).union(Set(4)))
      .with("resolved",true).with("byWhom",s.reviewer).with("forTarget",s.target).with("at",s.epoch)
  }
  action rotate = s' = s.with("epoch",s.epoch+1).with("writer",not(s.writer))
  action step = {
    nondet i = Set(1,2,3).oneOf()
    any {arrive(i), inspect, accept, rotate, differentReviewer, differentTarget, s'=s}
  }
  val safety = and {
    s.heads.contains(3) == s.seen.contains(3),
    if (s.resolved) and {
      s.byWhom == s.checkedBy, s.forTarget == s.checkedTarget, s.at == s.checked,
      s.common, s.heads.contains(4), s.second == 1,
      s.left == 0 or s.first == s.left, s.right == 0 or s.first == s.right,
      s.heads.intersect(Set(1,2)) == Set()
    } else s.heads == s.seen
  }

  // ---- Reachability probes (must be violated) ----
  val noAcceptance = not(s.resolved)
  val noThirdBesideResult = not(s.heads == Set(3,4))
}

module reconcile {
  import reconcile_core(MUTANT = 0).*

  action start = s' = {heads:Set(1,2),seen:Set(1,2),epoch:1,checked:-1,
    left:2,right:0,common:true,writer:true,resolved:false,first:0,second:0,
    reviewer:0,target:0,checkedBy:-1,checkedTarget:-1,byWhom:-1,forTarget:-1,at:-1}
  run otherReviewerTest = start.then(inspect).then(differentReviewer).then(accept).fail()
  run otherTargetTest = start.then(inspect).then(differentTarget).then(accept).fail()
  run inspectedAgainTest = start.then(inspect).then(differentTarget).then(differentReviewer)
    .then(inspect).then(accept).expect(safety and s.resolved)
  run delayedTest = start.then(inspect).then(accept).then(arrive(3))
    .expect(safety and s.heads == Set(3,4))
  run thirdTest = start.then(inspect).then(arrive(3)).then(accept).fail()
  run revokedTest = start.then(inspect).then(rotate).then(rotate).then(accept).fail()
  run overlapTest = start.then(s' = s.with("right",1)).then(inspect).fail()
  run unknownBaseTest = start.then(s' = s.with("common",false)).then(inspect).fail()
}
module reconcile_anyReviewer { import reconcile_core(MUTANT = 1).* }
module reconcile_anyTarget { import reconcile_core(MUTANT = 2).* }
module reconcile_anyAudience { import reconcile_core(MUTANT = 3).* }
module reconcile_dropThird { import reconcile_core(MUTANT = 4).* }
