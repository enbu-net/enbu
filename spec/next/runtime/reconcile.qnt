// 1 and 2 descend directly from one base, 3 is a concurrent third
// writer, 4 is the reviewed result. The base's two lines are (0,0).
// A different nonzero value on the same line blocks the suggestion.
module reconcile {
  type State = {
    heads: Set[int], seen: Set[int], epoch: int, checked: int,
    left: int, right: int, common: bool, writer: bool, stale: bool,
    resolved: bool, first: int, second: int,
    reviewer: int, target: int, checkedBy: int, checkedTarget: int
  }
  var s: State

  action init = {
    nondet x = Set(0,1,2).oneOf()
    nondet y = Set(0,1,2).oneOf()
    nondet sameBase = Set(true,false).oneOf()
    s' = {heads: Set(), seen: Set(), epoch: 0, checked: -1,
      left: x, right: y, common: sameBase, writer: true, stale: false,
      resolved: false, first: 0, second: 0,
      reviewer: 0, target: 0, checkedBy: -1, checkedTarget: -1}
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
    s.checkedBy == s.reviewer, s.checkedTarget == s.target,
    s.checked == s.epoch, s.writer, s.heads == Set(1,2),
    s' = s.with("heads",s.heads.exclude(Set(1,2)).union(Set(4)))
      .with("resolved",true).with("stale",or {
        s.checked != s.epoch, not(s.writer),
        s.checkedBy != s.reviewer, s.checkedTarget != s.target
      })
  }
  action rotate = s' = s.with("epoch",s.epoch+1).with("writer",not(s.writer))
  action step = {
    nondet i = Set(1,2,3).oneOf()
    any {arrive(i), inspect, accept, rotate, differentReviewer, differentTarget, s'=s}
  }
  val safety = and {
    not(s.stale),
    s.heads.contains(3) == s.seen.contains(3),
    if (s.resolved) and {
      s.common, s.heads.contains(4), s.second == 1,
      s.left == 0 or s.first == s.left, s.right == 0 or s.first == s.right,
      s.heads.intersect(Set(1,2)) == Set()
    } else s.heads == s.seen
  }
  action start = s' = {heads:Set(1,2),seen:Set(1,2),epoch:1,checked:-1,
    left:2,right:0,common:true,writer:true,stale:false,resolved:false,first:0,second:0,
    reviewer:0,target:0,checkedBy:-1,checkedTarget:-1}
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
