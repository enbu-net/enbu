// -*- mode: Bluespec; -*-
//
// The workspace Control DAG of pkg/wsp, as a state machine for bounded model
// checking with Apalache (spec/README.md maps it to the Go code).
//
// Modelled:
//   - Controls with parents, height, author and content. Content is the
//     principals, the workspace roles (admin, member), and one environment:
//     whether the Control lists it, its roles (viewer, editor) and whether it
//     carries the "restricted" label. An environment a Control does not list
//     has no roles and no label, and the policy answers for it as for any
//     unlisted one (policy.UnlistedEnv): its members read and write it.
//   - The default policy (pkg/policy/default.rego) as plain predicates.
//   - authorizeChild: the parent's policy allows every action the diff needs,
//     the child still decides (someone may change the policy) and
//     CheckWidening holds, for the environment listed or not. A change that
//     lists the environment is judged by the parent's roster plus the
//     environment and the roles the change gives on it (authorizationRoster).
//   - Fork resolution: mayResolve on every head and the Merge of
//     control_merge.go (branch discarding, union, intersection, checkJoin).
//   - Any principal of a Control publishing any child of it the policy
//     accepts, honest or not: LoadControl accepts a child of any verified
//     Control, so a stale device, or a device removed since, publishes alike.
//     A device that sees every head joins them, as app.openControl does.
//
// Abstracted away: signatures and digests (an id stands for a digest; the
// merge base breaks height ties by the smaller id instead of the smaller
// digest), recipients (no operation changes a principal's key), device names,
// policy changes, more than one environment, and compactions.
module control {
  // ---------------------------------------------------------------- types

  type Dev = str

  type Content = {
    members: Set[Dev],
    admin: Set[Dev],    // workspace role "admin"
    member: Set[Dev],   // workspace role "member"
    viewer: Set[Dev],   // environment role "viewer"
    editor: Set[Dev],   // environment role "editor"
    restricted: bool,   // the environment's "restricted" label
    listed: bool,       // whether the Control lists the environment (Control.Envs)
  }

  type Node = {
    parents: Set[int],
    height: int,
    author: Dev,
    content: Content,
    anc: Set[int],        // ancestors, the node included
    // Ghost fields for the properties, not part of a Control:
    approved: Set[Dev],   // devices an admin approved on some path from genesis
    granted: Set[Dev],    // devices a reader let read on some path from genesis
  }

  type MergeResult = { ok: bool, content: Content }

  // ------------------------------------------------------------ constants

  pure val DEVICES: Set[Dev] = Set("a", "b", "c")
  pure val GENESIS: int = 0

  // The bound: how many Controls may exist, genesis included. Four steps
  // publish at most four more; `task spec/bmc` and `task spec/simulate` check
  // a copy bounded at one per step they take.
  pure val MAX_CONTROLS: int = 5

  pure val EMPTY: Content = {
    members: Set(), admin: Set(), member: Set(), viewer: Set(), editor: Set(), restricted: false, listed: false,
  }

  // Every id the model may use. The DAG is a function over all of them from
  // the start, since Apalache prefers a fixed domain; the ids below nextId
  // exist.
  pure val IDS: Set[int] = 0.to(MAX_CONTROLS - 1)
  pure val UNUSED: Node = {
    parents: Set(), height: 0, author: "", content: EMPTY, anc: Set(), approved: Set(), granted: Set(),
  }

  // --------------------------------------------------------------- policy

  pure def isAdmin(c: Content, d: Dev): bool = c.members.contains(d) and c.admin.contains(d)

  pure def reads(c: Content, d: Dev): bool =
    c.members.contains(d) and (
      (not(c.restricted) and c.member.contains(d)) or c.viewer.contains(d) or c.editor.contains(d)
    )

  pure def writes(c: Content, d: Dev): bool =
    c.members.contains(d) and ((not(c.restricted) and c.member.contains(d)) or c.editor.contains(d))

  pure def readers(c: Content): Set[Dev] = c.members.filter(d => reads(c, d))

  // The holders of policy.change in the default policy.
  pure def admins(c: Content): Set[Dev] = c.members.filter(d => isAdmin(c, d))

  // Whether d holds in o every role it holds in b.
  pure def keepsRoles(b: Content, o: Content, d: Dev): bool = and {
    b.admin.contains(d) implies o.admin.contains(d),
    b.member.contains(d) implies o.member.contains(d),
    b.viewer.contains(d) implies o.viewer.contains(d),
    b.editor.contains(d) implies o.editor.contains(d),
  }

  // Validate, validateRoster and decideControl: role bindings name
  // principals, and someone may change the policy.
  pure def decides(c: Content): bool = and {
    c.members != Set(),
    c.admin.subseteq(c.members),
    c.member.subseteq(c.members),
    c.viewer.subseteq(c.members),
    c.editor.subseteq(c.members),
    // Roles and labels belong to an environment the Control lists.
    c.listed or (c.viewer == Set() and c.editor == Set() and not(c.restricted)),
    admins(c) != Set(),
  }

  // A role set changed, apart from bindings dropped with their device, which
  // need only the removal (requiredActions).
  pure def roleChanged(p: Set[Dev], c: Set[Dev], kept: Set[Dev]): bool =
    c.exclude(p) != Set() or p.exclude(c).intersect(kept) != Set()

  // authorizeChild under the default policy: requiredActions, allow_change,
  // decideControl and CheckWidening.
  pure def authorized(p: Content, c: Content, a: Dev): bool = {
    val created = not(p.listed) and c.listed
    val purged = p.listed and not(c.listed)
    // authorizationRoster: the parent's roster, plus the environment the
    // change lists and the roles it gives the parent's principals on it.
    val r = if (created) {
      ...p, listed: true, restricted: c.restricted,
      viewer: c.viewer.intersect(p.members), editor: c.editor.intersect(p.members),
    } else p
    val membersChanged = c.members != p.members
    val wsChanged = roleChanged(p.admin, c.admin, c.members) or roleChanged(p.member, c.member, c.members)
    // Roles dropped with their environment need only the purge.
    val envChanged = not(purged) and
      (roleChanged(p.viewer, c.viewer, c.members) or roleChanged(p.editor, c.editor, c.members))
    val labelChanged = not(purged) and c.restricted != p.restricted
    and {
      p.members.contains(a),
      membersChanged or wsChanged or envChanged or labelChanged or created or purged,
      decides(c),
      // member.approve, member.remove, workspace role.assign/unassign
      (membersChanged or wsChanged) implies isAdmin(p, a),
      // env.create: a member or an admin
      created implies (p.member.contains(a) or p.admin.contains(a)),
      // env.purge: an admin who writes it
      purged implies (isAdmin(p, a) and writes(p, a)),
      // role.assign/unassign of the environment's roles: an admin who reads it
      envChanged implies (isAdmin(r, a) and reads(r, a)),
      // env.configure: an admin who writes it
      labelChanged implies (isAdmin(r, a) and writes(r, a)),
      // CheckWidening: a new reader needs a signer who read before, whether
      // the environment was listed or not. Checking it only for an
      // environment both Controls list breaks readersGranted: an admin who
      // is not a member gives itself the member role, or lists the
      // environment with a role for itself (spec/README.md).
      readers(c).exclude(readers(p)) != Set() implies reads(p, a),
    }
  }

  // ---------------------------------------------------------------- merge

  // mergeBase: the highest common ancestor, the smallest id among equals.
  pure def mergeBase(dag: int -> Node, heads: Set[int]): int = {
    val common = heads.fold(IDS, (acc, h) => acc.intersect(dag.get(h).anc))
    val best = common.filter(x => common.forall(y =>
      dag.get(y).height < dag.get(x).height or (dag.get(y).height == dag.get(x).height and x <= y)))
    best.fold(-1, (_acc, x) => x)
  }

  // branchStands: a branch holding a Control whose author another head
  // removed, or stripped of a role it had in the base, does not count.
  pure def branchStands(dag: int -> Node, heads: Set[int], h: int, base: int): bool = {
    val b = dag.get(base).content
    dag.get(h).anc.exclude(dag.get(base).anc).forall(x => {
      val author = dag.get(x).author
      not(b.members.contains(author)) or heads.exclude(Set(h)).forall(o => {
        val oc = dag.get(o).content
        oc.members.contains(author) and keepsRoles(b, oc, author)
      })
    })
  }

  // What the base has stays only if every head keeps it; what it lacks is
  // added if any head added it.
  pure def join3(base: Set[Dev], hs: Set[Set[Dev]]): Set[Dev] = {
    val kept = hs.fold(base, (acc, h) => acc.intersect(h))
    val added = hs.fold(Set(), (acc, h) => acc.union(h.exclude(base)))
    kept.union(added)
  }

  pure def meet(hs: Set[Set[Dev]]): Set[Dev] =
    hs.fold(Set(), (acc, h) => acc.union(h)).filter(d => hs.forall(h => h.contains(d)))

  // tidy: role bindings follow their principal and their environment.
  pure def tidy(c: Content): Content = {
    ...c,
    admin: c.admin.intersect(c.members),
    member: c.member.intersect(c.members),
    viewer: if (c.listed) c.viewer.intersect(c.members) else Set(),
    editor: if (c.listed) c.editor.intersect(c.members) else Set(),
    restricted: c.listed and c.restricted,
  }

  // union of control_merge.go over the standing branches.
  pure def unionJoin(b: Content, hs: Set[Content]): Content = tidy({
    members: join3(b.members, hs.map(h => h.members)),
    admin: join3(b.admin, hs.map(h => h.admin)),
    member: join3(b.member, hs.map(h => h.member)),
    viewer: join3(b.viewer, hs.map(h => h.viewer)),
    editor: join3(b.editor, hs.map(h => h.editor)),
    restricted: if (b.restricted) hs.forall(h => h.restricted) else hs.exists(h => h.restricted),
    // mergeEnv: an environment of the base stays unless a branch purged it;
    // one a branch listed is added.
    listed: if (b.listed) hs.forall(h => h.listed) else hs.exists(h => h.listed),
  })

  // intersection of control_merge.go: what every head keeps.
  pure def intersectJoin(hs: Set[Content]): Content = tidy({
    members: meet(hs.map(h => h.members)),
    admin: meet(hs.map(h => h.admin)),
    member: meet(hs.map(h => h.member)),
    viewer: meet(hs.map(h => h.viewer)),
    editor: meet(hs.map(h => h.editor)),
    restricted: hs.forall(h => h.restricted),
    listed: hs.forall(h => h.listed),
  })

  // checkJoin: the join decides and lets nobody read what no head allows,
  // the environment listed or not.
  pure def joinOK(hs: Set[Content], m: Content): bool = and {
    decides(m),
    readers(m).forall(d => hs.exists(h => reads(h, d))),
  }

  // Merge of control_merge.go.
  pure def merge(dag: int -> Node, heads: Set[int]): MergeResult = {
    val base = mergeBase(dag, heads)
    val b = dag.get(base).content
    val standing = heads.filter(h => branchStands(dag, heads, h, base))
    val effective = heads.map(h => if (standing.contains(h)) dag.get(h).content else b)
    val u = unionJoin(b, effective)
    // Without the union, keep what every counting branch keeps: the standing
    // heads and the base for each discarded one, or every head when none
    // stands, so a discarded branch removes nobody while one stands.
    val counting = if (standing != Set()) effective else heads.map(h => dag.get(h).content)
    val i = intersectJoin(counting)
    if (standing != Set() and joinOK(effective, u)) { ok: true, content: u }
    else if (joinOK(counting, i)) { ok: true, content: i }
    else { ok: false, content: i }
  }

  // mayResolve: whoever may change the policy of every head.
  pure def mayResolve(dag: int -> Node, heads: Set[int], d: Dev): bool =
    heads.forall(h => isAdmin(dag.get(h).content, d))

  // ---------------------------------------------------------------- state

  var dag: int -> Node
  var nextId: int
  // The last step, for counterexamples and ITF traces.
  var lastAction: str
  var lastActor: Dev

  pure def headsOf(dag: int -> Node, ids: Set[int]): Set[int] =
    ids.filter(x => ids.forall(y => not(dag.get(y).parents.contains(x))))

  // The Controls that exist.
  val live: Set[int] = IDS.filter(x => x < nextId)

  val heads: Set[int] = headsOf(dag, live)

  action init = {
    nondet founder = DEVICES.oneOf()
    nondet gm = DEVICES.powerset().oneOf()
    nondet ga = DEVICES.powerset().oneOf()
    nondet gmr = DEVICES.powerset().oneOf()
    nondet gv = DEVICES.powerset().oneOf()
    nondet ge = DEVICES.powerset().oneOf()
    nondet gr = Set(true, false).oneOf()
    nondet gl = Set(true, false).oneOf()
    val g = { members: gm, admin: ga, member: gmr, viewer: gv, editor: ge, restricted: gr, listed: gl }
    all {
      decides(g),
      isAdmin(g, founder),
      dag' = IDS.mapBy(x => if (x == GENESIS) {
        parents: Set(), height: 0, author: founder, content: g, anc: Set(GENESIS),
        approved: g.members, granted: readers(g),
      } else UNUSED),
      nextId' = 1,
      lastAction' = "init",
      lastActor' = founder,
    }
  }

  pure def addNode(dag: int -> Node, id: int, parents: Set[int], author: Dev, c: Content): int -> Node = {
    val height = parents.fold(0, (acc, p) => if (dag.get(p).height > acc) dag.get(p).height else acc) + 1
    val anc = parents.fold(Set(id), (acc, p) => acc.union(dag.get(p).anc))
    val approved = parents.fold(Set(), (acc, p) => acc.union(dag.get(p).approved))
    val granted = parents.fold(Set(), (acc, p) => acc.union(dag.get(p).granted))
    // A single parent's admin approves whoever the child adds, and a reader
    // of the parent lets whoever the child adds read; a join adds neither.
    val single = parents.size() == 1
    val p = dag.get(parents.fold(-1, (_acc, x) => x)).content
    val approvedNow = if (single and isAdmin(p, author)) c.members.exclude(p.members) else Set()
    val grantedNow = if (single and reads(p, author)) readers(c).exclude(readers(p)) else Set()
    dag.set(id, {
      parents: parents, height: height, author: author, content: c, anc: anc,
      approved: approved.union(approvedNow), granted: granted.union(grantedNow),
    })
  }

  // A principal of some Control publishes a child of it that its policy
  // accepts (VerifyChild with one parent). The parent need not be a head.
  action change(d: Dev): bool = {
    nondet p = live.oneOf()
    nondet cm = DEVICES.powerset().oneOf()
    nondet ca = DEVICES.powerset().oneOf()
    nondet cmr = DEVICES.powerset().oneOf()
    nondet cv = DEVICES.powerset().oneOf()
    nondet ce = DEVICES.powerset().oneOf()
    nondet cr = Set(true, false).oneOf()
    nondet cl = Set(true, false).oneOf()
    val c = { members: cm, admin: ca, member: cmr, viewer: cv, editor: ce, restricted: cr, listed: cl }
    all {
      nextId < MAX_CONTROLS,
      authorized(dag.get(p).content, c, d),
      dag' = addNode(dag, nextId, Set(p), d, c),
      nextId' = nextId + 1,
      lastAction' = "change",
      lastActor' = d,
    }
  }

  // ResolveFork: a device that sees every head and may change the policy of
  // each publishes their merge (VerifyChild with several parents).
  action resolve(d: Dev): bool = {
    val m = merge(dag, heads)
    all {
      nextId < MAX_CONTROLS,
      heads.size() >= 2,
      mayResolve(dag, heads, d),
      m.ok,
      dag' = addNode(dag, nextId, heads, d, m.content),
      nextId' = nextId + 1,
      lastAction' = "resolve",
      lastActor' = d,
    }
  }

  action step = {
    nondet d = DEVICES.oneOf()
    any { change(d), resolve(d) }
  }

  // ----------------------------------------------------------- properties

  pure def isJoin(dag: int -> Node, x: int): bool = dag.get(x).parents.size() >= 2

  // Every Control still has someone who may change its policy.
  val governed: bool = live.forall(x => decides(dag.get(x).content))

  // Nobody is a principal without an admin's approval on some path from
  // genesis; a join never brings anyone in by itself.
  val membersApproved: bool = live.forall(x => dag.get(x).content.members.subseteq(dag.get(x).approved))

  // Nobody reads the environment unless a device that already read it let
  // them, on some path from genesis.
  val readersGranted: bool = live.forall(x => readers(dag.get(x).content).subseteq(dag.get(x).granted))

  // A join never lets anyone read, be an admin or be a principal where no
  // head allowed it.
  val joinNoWider: bool = live.forall(x => isJoin(dag, x) implies {
    val m = dag.get(x).content
    val ps = dag.get(x).parents
    and {
      readers(m).forall(d => ps.exists(p => reads(dag.get(p).content, d))),
      admins(m).forall(d => ps.exists(p => isAdmin(dag.get(p).content, d))),
      m.members.forall(d => ps.exists(p => dag.get(p).content.members.contains(d))),
    }
  })

  // A removal on a branch that stands wins: a principal or admin of the base
  // that a standing head removed is not in the join.
  val removalWins: bool = live.forall(x => isJoin(dag, x) implies {
    val ps = dag.get(x).parents
    val base = mergeBase(dag, ps)
    val b = dag.get(base).content
    val m = dag.get(x).content
    val standing = ps.filter(p => branchStands(dag, ps, p, base))
    and {
      b.members.forall(d => standing.exists(p => not(dag.get(p).content.members.contains(d))) implies not(m.members.contains(d))),
      b.admin.forall(d => standing.exists(p => not(dag.get(p).content.admin.contains(d))) implies not(m.admin.contains(d))),
    }
  })

  // Whatever join x adds to its base or takes away from it comes from a
  // branch that stands: a device removed, or stripped of a base role, on one
  // branch changes nothing through a concurrent branch, even one it forks
  // from an older Control after its removal.
  def revokedChangesNothingAt(x: int): bool = {
    val ps = dag.get(x).parents
    val base = mergeBase(dag, ps)
    val b = dag.get(base).content
    val m = dag.get(x).content
    val kept = ps.filter(p => branchStands(dag, ps, p, base)).map(p => dag.get(p).content)
    and {
      m.members.exclude(b.members).forall(d => kept.exists(c => c.members.contains(d))),
      m.admin.exclude(b.admin).forall(d => kept.exists(c => c.admin.contains(d))),
      readers(m).exclude(readers(b)).forall(d => kept.exists(c => reads(c, d))),
      b.members.exclude(m.members).forall(d => kept.exists(c => not(c.members.contains(d)))),
      b.admin.intersect(m.members).exclude(m.admin).forall(d => kept.exists(c => not(c.admin.contains(d)))),
    }
  }

  def someBranchStands(x: int): bool = {
    val ps = dag.get(x).parents
    val base = mergeBase(dag, ps)
    ps.exists(p => branchStands(dag, ps, p, base))
  }

  // The guarantee holds while some branch stands.
  val revokedChangesNothing: bool =
    live.forall(x => (isJoin(dag, x) and someBranchStands(x)) implies revokedChangesNothingAt(x))

  // The Merge doc claims it also when the branches discard each other. Then
  // the merge keeps what every head keeps, so a removed admin's late fork
  // removes whoever it removed there. Not part of safety; see spec/README.md.
  val revokedChangesNothingEvenMutual: bool =
    live.forall(x => isJoin(dag, x) implies revokedChangesNothingAt(x))

  val safety: bool = and {
    governed, membersApproved, readersGranted, joinNoWider, removalWins, revokedChangesNothing,
  }

  // The workspace never locks for good: whenever storage is forked, some
  // device may join the heads and the merge succeeds. When this fails every
  // device stops with control_forked, and nothing it can publish helps.
  val forkResolvable: bool =
    heads.size() >= 2 implies (merge(dag, heads).ok and DEVICES.exists(d => mayResolve(dag, heads, d)))
}
