// A bounded display history, independent of the data plane's Coverage,
// and a retry frontier over one fixed discovery order. Terms and sequence
// numbers project to an increasing cut number. The first rekey admits two
// ordinary readers. We model possession of audience keys and individually
// delivered summary copies, not cryptography, byte counts, or revocation.
// An undecoded dependency is FETCHING, not BAD. A Commit names the Anchor
// it was made under; one that names an older Anchor than the current one
// when it is verified (made before a cut, or found or verified after it) is
// LATE: resolved for the frontier, never accepted directly (README, Late
// edits); only its republished import under the current Anchor can enter a
// page.
module next_display_history {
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
    // Reader 1 is Authority; readers 2 and 3 join at the first key change.
    readerKeys: int -> Set[int],
    shares: int -> Set[Page],
    sourceAudience: int -> int,    // ghost accepted-Anchor generation by cut
    cutNumber: int,
    current: List[Page],
    previous: List[Page],
    heldPages: Set[Page],
    publishedPages: List[Page],
    truncated: bool,
    names: int -> int,             // Commit -> the Anchor (cut number) it names
  }

  pure val COMMITS = 1.to(5)
  pure val READERS = Set(1, 2, 3)
  pure val AUTHORITY = 1
  pure val UNSEEN = 0
  pure val FETCHING = 1
  pure val ACCEPTED = 2
  pure val BAD = 3
  pure val LATE = 4
  pure val MAX_PAGES = 2
  pure val MAX_GROUPS = 2

  var s: State

  action init = s' = {
    status: COMMITS.mapBy(_ => UNSEEN), frontier: 0, bodies: Set(),
    accepted: Set(), acceptedDeletes: Set(), mayRetire: Set(),
    covered: Set(), generation: 0, cutNumber: 0,
    readerKeys: Map(1 -> Set(0), 2 -> Set(), 3 -> Set()),
    shares: READERS.mapBy(_ => Set()), sourceAudience: Map(),
    current: [], previous: [], heldPages: Set(), publishedPages: [], truncated: false,
    names: COMMITS.mapBy(_ => -1),
  }

  // Discover a Commit that names Anchor `a` (the current one or an older).
  action discoverNaming(c: int, a: int): bool = all {
    s.status.get(c) == UNSEEN, 0 <= a, a <= s.cutNumber,
    s' = s.with("status", s.status.set(c, FETCHING)).with("bodies", s.bodies.union(Set(c)))
      .with("names", s.names.set(c, a)),
  }

  action discover(c: int): bool = discoverNaming(c, s.cutNumber)

  action verifyAs(c: int, deleting: bool): bool = all {
    s.status.get(c) == FETCHING,
    if (s.names.get(c) == s.cutNumber)
      s' = s.with("status", s.status.set(c, ACCEPTED)).with("accepted", s.accepted.union(Set(c)))
        .with("acceptedDeletes", if (deleting) s.acceptedDeletes.union(Set(c)) else s.acceptedDeletes)
    else
      s' = s.with("status", s.status.set(c, LATE)),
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
      Set(ACCEPTED, BAD, LATE).contains(s.status.get(position)),
      s' = s.with("frontier", position),
    }
  }

  pure def pageAt(st: State): Page = {
    val groups = st.accepted.filter(c => st.accepted.filter(other => other > c).size() < MAX_GROUPS)
    { cut: st.cutNumber + 1, generation: st.generation, groups: groups,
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
    val page = pageAt(s)
    val audienceKeys = if (rotate) READERS.mapBy(d => s.readerKeys.get(d).union(Set(seal))) else s.readerKeys
    val nextIndex = if (nonempty) s.current.append(page) else s.current
    s' = s.with("cutNumber", s.cutNumber + 1).with("generation", seal)
      .with("readerKeys", audienceKeys)
      .with("sourceAudience", if (nonempty) s.sourceAudience.put(page.cut, s.generation) else s.sourceAudience)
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

  pure def ordinaryHistory(st: State, d: int): Set[Page] =
    pageSets(st.current).intersect(st.heldPages).filter(page => st.readerKeys.get(d).contains(page.generation))

  pure def display(st: State, d: int): Set[Page] = ordinaryHistory(st, d).union(st.shares.get(d))

  // This models a current Authority approving and delivering an individual
  // page summary, not handing over the accepted Anchor's key.
  action grantPage(page: Page, d: int): bool = all {
    ordinaryHistory(s, AUTHORITY).contains(page),
    s.readerKeys.get(d).contains(s.generation),
    not(s.shares.get(d).contains(page)),
    s' = s.with("shares", s.shares.set(d, s.shares.get(d).union(Set(page)))),
  }

  action step: bool = any {
    nondet c = COMMITS.oneOf()
    nondet deleting = Set(false, true).oneOf()
    nondet older = 0.to(s.cutNumber).oneOf()
    any { discover(c), discoverNaming(c, older), verifyAs(c, deleting), quarantine(c), pruneBody(c) },
    nondet rotate = Set(false, true).oneOf()
    cut(rotate),
    nondet page = s.heldPages.oneOf()
    nondet recipient = READERS.oneOf()
    any { retirePage(page), grantPage(page, recipient) },
    advance,
  }

  val boundedAndCarried =
    s.current == suffix(s.publishedPages) and s.truncated == (s.publishedPages.length() > MAX_PAGES)
  val retained = pageSets(s.current).union(pageSets(s.previous)).subseteq(s.heldPages)
  val truthful = pageSets(s.publishedPages).forall(p =>
    p.groups.subseteq(s.covered) and p.groups.size() <= MAX_GROUPS and p.deletes.subseteq(p.groups))
  val safeFrontier = COMMITS.filter(c => c <= s.frontier).forall(c =>
    Set(ACCEPTED, BAD, LATE).contains(s.status.get(c)))
  // Only Commits under the current Anchor are accepted; a late one never
  // reaches a page or the deletable set by itself.
  val lateNotAccepted = s.accepted.forall(c => s.names.get(c) == s.cutNumber)
    and COMMITS.filter(c => s.status.get(c) == LATE).forall(c => not(s.covered.contains(c)) and not(s.mayRetire.contains(c)))
  val unfinishedNotLost = COMMITS.filter(c => s.status.get(c) == FETCHING).forall(c =>
    s.bodies.contains(c) and not(s.covered.contains(c)))
  val admissionDoesNotGrantHistory = READERS.forall(d => ordinaryHistory(s, d).forall(page =>
    s.readerKeys.get(d).contains(s.sourceAudience.get(page.cut))))
  val grantDoesNotGrantOtherHistory = READERS.forall(d =>
    display(s, d).exclude(s.shares.get(d)).forall(page =>
      s.readerKeys.get(d).contains(s.sourceAudience.get(page.cut))))
  val safety = and {
    boundedAndCarried, retained, truthful, safeFrontier, unfinishedNotLost, lateNotAccepted,
    admissionDoesNotGrantHistory, grantDoesNotGrantOtherHistory,
  }

  run summaryOutlivesBodyTest = init
    .then(discover(1)).then(verifyAs(1, true)).then(cut(false)).then(pruneBody(1))
    .then(cut(false))
    .expect(not(s.bodies.contains(1)) and display(s, AUTHORITY).exists(p => p.deletes.contains(1)))

  run pendingStopsFrontierTest = init
    .then(discover(1)).then(discover(2)).then(verify(2)).then(cut(false))
    .expect(s.frontier == 0 and s.status.get(1) == FETCHING and s.bodies.contains(1))
    .then(advance.fail())

  run retryResumesFrontierTest = init
    .then(discover(1)).then(discover(2)).then(verify(2)).then(cut(false))
    .then(verify(1)).then(advance).then(advance)
    .expect(s.frontier == 2 and not(s.covered.contains(1)) and s.status.get(1) == LATE)
    .then(cut(false)).expect(not(s.covered.contains(1)) and not(s.mayRetire.contains(1)))

  // A Commit made under Anchor 0 but found only after the cut is late too.
  run foundAfterCutTest = init
    .then(discover(2)).then(verify(2)).then(cut(false))
    .then(discoverNaming(1, 0)).then(verify(1))
    .expect(s.status.get(1) == LATE and not(s.accepted.contains(1)))
    .then(cut(false)).expect(not(s.covered.contains(1)) and safety)

  run invalidDoesNotEnterHistoryTest = init
    .then(discover(1)).then(quarantine(1)).then(advance).then(cut(false))
    .expect(s.frontier == 1 and s.current.length() == 0 and s.bodies.contains(1))

  run joinDoesNotShareClosingCutTest = init
    .then(discover(1)).then(verify(1)).then(cut(false))
    .expect(display(s, AUTHORITY).size() == 1 and display(s, 2).size() == 0)
    .then(discover(2)).then(verifyAs(2, true)).then(cut(true))
    .expect(display(s, 2).size() == 0 and display(s, 3).size() == 0 and
      display(s, AUTHORITY).exists(p => p.deletes.contains(2)))
    .then(discover(3)).then(verify(3)).then(cut(false))
    .expect(display(s, 2).size() == 1 and display(s, 2).exists(p => p.groups.contains(3)) and
      not(display(s, 2).exists(p => p.deletes.contains(2))) and display(s, AUTHORITY).size() == 2)

  run grantRequiresAdmissionTest = init
    .then(discover(1)).then(verify(1)).then(cut(false))
    .then(grantPage(s.current[0], 2).fail())

  run grantSharesOnePageWithOneReaderTest = init
    .then(discover(1)).then(verify(1)).then(cut(false))
    .then(discover(2)).then(verifyAs(2, true)).then(cut(true))
    .then(grantPage(s.current[1], 2))
    .expect(s.readerKeys.get(2) == Set(1) and display(s, 2).size() == 1 and
      display(s, 2).exists(p => p.deletes.contains(2)) and
      display(s, 3).size() == 0 and display(s, AUTHORITY).size() == 2)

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
