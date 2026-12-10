// One scope, two key epochs, one joining reader and one offline writer.
// The initial live set includes an edit/delete conflict. The offline edit
// is outside the administrator's cut. Each ID stands for private material.
module artifact_epoch {
  pure val oldObjects = Set(0, 1, 2, 3)
  pure val oldLive = Set(2, 3)
  var baseline: Set[int]
  var receipts: Set[int]
  var active: bool
  var oldAvailable: Set[int]
  var granted: bool
  var joinKeys: Set[int]
  var offlineDirty: bool
  var imported: bool

  action init = all {
    baseline' = Set(), receipts' = Set(), active' = false, oldAvailable' = oldObjects,
    granted' = false, joinKeys' = Set(), offlineDirty' = true, imported' = false,
  }

  // A prepared page is durable before its link can activate the cut.
  action prepare(i: int): bool = all {
    not(active), baseline' = if (oldLive.contains(i)) baseline.union(Set(i)) else baseline,
    receipts' = receipts.union(Set(i)), active' = active, oldAvailable' = oldAvailable,
    granted' = granted, joinKeys' = joinKeys, offlineDirty' = offlineDirty, imported' = imported,
  }

  action activate = all {
    not(active), baseline == oldLive, receipts == oldObjects,
    active' = true, joinKeys' = Set(1), baseline' = baseline, receipts' = receipts,
    oldAvailable' = oldAvailable, granted' = granted, offlineDirty' = offlineDirty, imported' = imported,
  }

  action grantHistory = all {
    active, granted' = true, joinKeys' = joinKeys.union(Set(0)), active' = active,
    baseline' = baseline, receipts' = receipts, oldAvailable' = oldAvailable,
    offlineDirty' = offlineDirty, imported' = imported,
  }

  action prune(i: int): bool = all {
    active, receipts.contains(i), oldAvailable' = oldAvailable.exclude(Set(i)),
    baseline' = baseline, receipts' = receipts, active' = active,
    granted' = granted, joinKeys' = joinKeys, offlineDirty' = offlineDirty, imported' = imported,
  }

  // An authorized writer confirms the recovery preview with its original base.
  action importOffline = all {
    active, receipts.contains(0), offlineDirty, imported' = true, offlineDirty' = false,
    oldAvailable' = oldAvailable, baseline' = baseline, receipts' = receipts,
    active' = active, granted' = granted, joinKeys' = joinKeys,
  }

  action stutter = all {
    baseline' = baseline, receipts' = receipts, active' = active, oldAvailable' = oldAvailable,
    granted' = granted, joinKeys' = joinKeys, offlineDirty' = offlineDirty, imported' = imported,
  }

  action step = {
    nondet i = oldObjects.oneOf()
    any { prepare(i), activate, grantHistory, prune(i), importOffline, stutter }
  }

  val safety = and {
    joinKeys.contains(0) == granted,
    joinKeys.contains(1) == active,
    active implies (baseline == oldLive and receipts == oldObjects),
    oldAvailable != oldObjects implies active,
    offlineDirty != imported,
    imported implies (active and receipts.contains(0)),
  }

  run currentOnlyAndOfflineRecoveryTest =
    init.then(prepare(0)).then(prepare(1)).then(prepare(2)).then(prepare(3))
      .then(activate).expect(safety and joinKeys == Set(1) and baseline == Set(2, 3))
      .then(prune(0)).then(prune(1)).expect(offlineDirty and not(oldAvailable.contains(0)))
      .then(importOffline).expect(safety and imported)
      .then(grantHistory).expect(safety and joinKeys == Set(0, 1))
}
