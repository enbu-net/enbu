// A bounded display history, independent of the data plane's Coverage,
// and a retry frontier over one fixed discovery order. Terms and sequence
// numbers project to an increasing cut number. Crypto, packed byte counts,
// and backend failures are outside this model; a generation models the key
// needed to open a page, and an undecoded dependency is FETCHING, not BAD.
module next_history {
  type Page = { cut: int, generation: int, groups: Set[int], deletes: Set[int], omitted: int }
  type State = {
    status: int -> int,
    frontier: int,
    bodies: Set[int],
    accepted: Set[int],
    acceptedDeletes: Set[int],
    mayRetire: Set[int],
    // The full covered/page histories are ghost state, only for invariants.
    covered: Set[int],
    generation: int,
    cutNumber: int,
    current: List[Page],
    previous: List[Page],
    heldPages: Set[Page],
    publishedPages: List[Page],
    truncated: bool,
  }

  pure val COMMITS = 1.to(5)
  pure val UNSEEN = 0
  pure val FETCHING = 1
  pure val ACCEPTED = 2
  pure val BAD = 3
  pure val MAX_PAGES = 2
  pure val MAX_GROUPS = 2

  var s: State

  action init = s' = {
    status: COMMITS.mapBy(_ => UNSEEN), frontier: 0, bodies: Set(),
    accepted: Set(), acceptedDeletes: Set(), mayRetire: Set(),
    covered: Set(), generation: 0, cutNumber: 0,
    current: [], previous: [], heldPages: Set(), publishedPages: [], truncated: false,
  }

  action discover(c: int): bool = all {
    s.status.get(c) == UNSEEN,
    s' = s.with("status", s.status.set(c, FETCHING)).with("bodies", s.bodies.union(Set(c))),
  }

  action verifyAs(c: int, deleting: bool): bool = all {
    s.status.get(c) == FETCHING,
    s' = s.with("status", s.status.set(c, ACCEPTED)).with("accepted", s.accepted.union(Set(c)))
      .with("acceptedDeletes", if (deleting) s.acceptedDeletes.union(Set(c)) else s.acceptedDeletes),
  }

  action verify(c: int): bool = verifyAs(c, false)

  action quarantine(c: int): bool = all {
    s.status.get(c) == FETCHING,
    s' = s.with("status", s.status.set(c, BAD)),
  }

  // Merely discovering a record does not complete its position. Later
  // independent records may verify while the frontier stays behind it.
  action advance: bool = {
    val position = if (s.frontier < COMMITS.size()) s.frontier + 1 else COMMITS.size()
    all {
      position > s.frontier,
      Set(ACCEPTED, BAD).contains(s.status.get(position)),
      s' = s.with("frontier", position),
    }
  }

  pure def pageAt(st: State, generation: int): Page = {
    val groups = st.accepted.filter(c => st.accepted.filter(other => other > c).size() < MAX_GROUPS)
    { cut: st.cutNumber + 1, generation: generation, groups: groups,
      deletes: groups.intersect(st.acceptedDeletes),
      omitted: st.accepted.size() - groups.size() }
  }
  pure def suffix(pages: List[Page]): List[Page] =
    if (pages.length() <= MAX_PAGES) pages else pages.slice(pages.length() - MAX_PAGES, pages.length())

  // The new Snapshot root holds its own references. A key change never
  // rewraps an old page. Empty cuts, including handover, carry the index.
  action cut(rotate: bool): bool = {
    val nonempty = s.accepted.size() != 0
    val seal = if (rotate) s.generation + 1 else s.generation
    val page = pageAt(s, seal)
    val nextIndex = if (nonempty) s.current.append(page) else s.current
    s' = s.with("cutNumber", s.cutNumber + 1).with("generation", seal)
      .with("previous", s.current).with("current", suffix(nextIndex))
      .with("truncated", s.truncated or nextIndex.length() > MAX_PAGES)
      .with("heldPages", if (nonempty) s.heldPages.union(Set(page)) else s.heldPages)
      .with("publishedPages", if (nonempty) s.publishedPages.append(page) else s.publishedPages)
      .with("mayRetire", s.mayRetire.union(s.accepted))
      .with("covered", s.covered.union(s.accepted))
      .with("accepted", Set()).with("acceptedDeletes", Set())
  }

  // The model abstracts the data-plane deletion plan to eligible source
  // bodies. Real pruning also checks live material and exact Coverage.
  action pruneBody(c: int): bool = all {
    s.mayRetire.contains(c), s.bodies.contains(c),
    s' = s.with("bodies", s.bodies.exclude(Set(c))).with("mayRetire", s.mayRetire.exclude(Set(c))),
  }

  pure def pageSets(pages: List[Page]): Set[Page] = pages.foldl(Set(), (ss, p) => ss.union(Set(p)))

  action retirePage(page: Page): bool = all {
    s.heldPages.contains(page),
    not(pageSets(s.current).union(pageSets(s.previous)).contains(page)),
    s' = s.with("heldPages", s.heldPages.exclude(Set(page))),
  }

  pure def display(st: State, haveKeys: Set[int]): Set[Page] =
    pageSets(st.current).intersect(st.heldPages).filter(page => haveKeys.contains(page.generation))

  action step: bool = any {
    nondet c = COMMITS.oneOf()
    nondet deleting = Set(false, true).oneOf()
    any { discover(c), verifyAs(c, deleting), quarantine(c), pruneBody(c) },
    nondet rotate = Set(false, true).oneOf()
    cut(rotate),
    nondet page = s.heldPages.oneOf()
    retirePage(page),
    advance,
  }

  val boundedAndCarried =
    s.current == suffix(s.publishedPages) and s.truncated == (s.publishedPages.length() > MAX_PAGES)
  val retained = pageSets(s.current).union(pageSets(s.previous)).subseteq(s.heldPages)
  val truthful = pageSets(s.publishedPages).forall(p =>
    p.groups.subseteq(s.covered) and p.groups.size() <= MAX_GROUPS and p.deletes.subseteq(p.groups))
  val safeFrontier = COMMITS.filter(c => c <= s.frontier).forall(c =>
    Set(ACCEPTED, BAD).contains(s.status.get(c)))
  val unfinishedNotLost = COMMITS.filter(c => s.status.get(c) == FETCHING).forall(c =>
    s.bodies.contains(c) and not(s.covered.contains(c)))
  val safety = boundedAndCarried and retained and truthful and safeFrontier and unfinishedNotLost

  run summaryOutlivesBodyTest = init
    .then(discover(1)).then(verifyAs(1, true)).then(cut(false)).then(pruneBody(1))
    .then(cut(false))
    .expect(not(s.bodies.contains(1)) and display(s, Set(0)).exists(p => p.deletes.contains(1)))

  run pendingStopsFrontierTest = init
    .then(discover(1)).then(discover(2)).then(verify(2)).then(cut(false))
    .expect(s.frontier == 0 and s.status.get(1) == FETCHING and s.bodies.contains(1))
    .then(advance.fail())

  run retryResumesFrontierTest = init
    .then(discover(1)).then(discover(2)).then(verify(2)).then(cut(false))
    .then(verify(1)).then(advance).then(advance)
    .expect(s.frontier == 2 and not(s.covered.contains(1)))

  run invalidDoesNotEnterHistoryTest = init
    .then(discover(1)).then(quarantine(1)).then(advance).then(cut(false))
    .expect(s.frontier == 1 and s.current.length() == 0 and s.bodies.contains(1))

  run rotationDoesNotShareOldPageTest = init
    .then(discover(1)).then(verify(1)).then(cut(false))
    .then(discover(2)).then(verify(2)).then(cut(true))
    .expect(display(s, Set(1)).size() == 1 and display(s, Set(0, 1)).size() == 2)

  run windowTruncationTest = init
    .then(discover(1)).then(verify(1)).then(cut(false))
    .then(discover(2)).then(verify(2)).then(cut(false))
    .then(discover(3)).then(verify(3)).then(cut(false))
    .expect(s.truncated and s.current.length() == 2 and s.previous[0].groups == Set(1))
    .then(cut(false))
    .then(retirePage(s.publishedPages[0]))
    .expect(s.heldPages.size() == 2 and retained)

  run wholeGroupsAndOmissionTest = init
    .then(discover(1)).then(verify(1)).then(discover(2)).then(verify(2))
    .then(discover(3)).then(verify(3)).then(cut(false))
    .expect(s.current[0].groups == Set(2, 3) and s.current[0].omitted == 1 and s.covered.size() == 3)
}
