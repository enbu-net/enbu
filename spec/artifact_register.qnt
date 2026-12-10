// A bounded delivery model. Version IDs stand for (commit, artifact).
// Commit 0 creates A and B, commit 1 edits both, commit 2 deletes A,
// commit 3 resolves the edit/delete pair, and commit 4 races that resolution.
module artifact_register {
  pure val commits = Set(0, 1, 2, 3, 4)
  pure val versions = Map(0 -> Set(0, 10), 1 -> Set(1, 11), 2 -> Set(2), 3 -> Set(3), 4 -> Set(4))
  pure val observed = Map(0 -> Set(), 1 -> Set(0, 10), 2 -> Set(0),
                          3 -> Set(1, 2), 4 -> Set(0))
  var applied: Set[int]
  var live: Set[int]
  var material: Set[int]

  action init = all { applied' = Set(), live' = Set(), material' = Set() }

  pure def produced(cs: Set[int]): Set[int] = cs.map(c => versions.get(c)).flatten()
  pure def retired(cs: Set[int]): Set[int] = cs.map(c => observed.get(c)).flatten()
  action fetch(c: int): bool = all {
    material' = material.union(Set(c)), applied' = applied, live' = live,
  }
  action deliver(c: int): bool = {
    val ready = material.contains(c) and observed.get(c).subseteq(produced(applied))
    if (ready and not(applied.contains(c))) all {
      applied' = applied.union(Set(c)),
      live' = live.exclude(observed.get(c)).union(versions.get(c)),
      material' = material,
    } else all { applied' = applied, live' = live, material' = material }
  }
  action step = {
    nondet c = commits.oneOf()
    any { fetch(c), deliver(c) }
  }
  val safety = applied.subseteq(material) and live == produced(applied).exclude(retired(applied))

  run editDeleteAndLateWriteTest =
    init.then(fetch(0)).then(deliver(0)).then(fetch(1)).then(fetch(2))
      .then(deliver(2)).then(deliver(1)).expect(live == Set(1, 2, 11))
      .then(fetch(3)).then(deliver(3)).then(fetch(4)).then(deliver(4))
      .then(deliver(0)).then(deliver(2)).expect(safety and live == Set(3, 4, 11))

  run dependencyAndAtomicityTest =
    init.then(fetch(1)).then(deliver(1)).then(deliver(0)).expect(live == Set())
      .then(fetch(0)).then(deliver(0)).expect(live == Set(0, 10))
      .then(deliver(1)).expect(safety and live == Set(1, 11))
}
