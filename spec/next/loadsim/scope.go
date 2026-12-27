package main

import "fmt"

const (
	arity       = 4
	rosterPer   = 64 // persons per roster page
	subtreeLeaf = 64 // leaves under one path page
)

// Person is a member of a scope: a leaf position and its active devices.
type Person struct {
	leaf    int
	devices []int64 // device seeds, used to place seats
}

// Scope is one scope's current membership records and its Anchor chain, as
// the Authority holds them.
type Scope struct {
	st       *Store
	name     string
	depth    int
	persons  []*Person // by leaf position; nil = vacant
	count    [][]int   // persons under node (level, index)
	nodes    [][]int64 // object IDs; level depth holds the leaves
	roster   []int64   // roster pages
	seats    []int64   // seat pages
	paths    []int64   // path pages, one per 64-leaf subtree
	idx      [4]int64  // roster, seat, path index, tree root
	codes    int       // Recovery Code keys sealed to
	seatPer  int       // seats per seat page
	anchors  []Anchor
	devCount int
}

// Anchor is a published Anchor: its tag's manifest, its record and the
// keys-head it carries (the four index objects).
type Anchor struct {
	manifest, record int64
	keys             [4]int64
}

func depthFor(n int) int {
	d, c := 1, arity
	for c < n {
		d++
		c *= arity
	}
	return max(d, 2)
}

// newScope builds a scope of n persons with devicesEach devices, all in
// genesis (unmetered), with capacity for maxN persons.
func newScope(st *Store, name string, n, maxN, devicesEach, codes, seatPer int) *Scope {
	sc := &Scope{st: st, name: name, depth: depthFor(maxN), codes: codes, seatPer: seatPer}
	capacity := 1
	sc.count = make([][]int, sc.depth+1)
	sc.nodes = make([][]int64, sc.depth+1)
	for l := 0; l <= sc.depth; l++ {
		sc.count[l] = make([]int, capacity)
		sc.nodes[l] = make([]int64, capacity)
		capacity *= arity
	}
	sc.persons = make([]*Person, capacity/arity)
	sc.roster = make([]int64, (len(sc.persons)+rosterPer-1)/rosterPer)
	sc.paths = make([]int64, (len(sc.persons)+subtreeLeaf-1)/subtreeLeaf)
	sc.seats = make([]int64, max(1, (maxN*devicesEach+seatPer-1)/seatPer))
	for i := 0; i < n; i++ {
		sc.place(i, devicesEach)
	}
	sc.rebuildAll()
	sc.publish(nil)
	return sc
}

func (sc *Scope) place(leaf, devices int) *Person {
	p := &Person{leaf: leaf}
	for range devices {
		sc.devCount++
		p.devices = append(p.devices, int64(sc.devCount)*2654435761)
	}
	sc.persons[leaf] = p
	for l, i := sc.depth, leaf; l >= 0; l, i = l-1, i/arity {
		sc.count[l][i]++
	}
	return p
}

func (sc *Scope) unplace(leaf int) {
	for l, i := sc.depth, leaf; l >= 0; l, i = l-1, i/arity {
		sc.count[l][i]--
	}
	sc.persons[leaf] = nil
}

func (sc *Scope) present(l, i int) int {
	n := 0
	for k := range arity {
		if sc.count[l+1][i*arity+k] > 0 {
			n++
		}
	}
	return n
}

// writeNode makes node (l, i) again and returns its new object ID.
func (sc *Scope) writeNode(l, i int) int64 {
	if l == sc.depth {
		p := sc.persons[i]
		if p == nil {
			sc.nodes[l][i] = 0
			return 0
		}
		sc.nodes[l][i] = sc.st.object(leafSize(len(p.devices)))
		return sc.nodes[l][i]
	}
	if sc.count[l][i] == 0 {
		sc.nodes[l][i] = 0
		return 0
	}
	sc.nodes[l][i] = sc.st.object(nodeSize(sc.present(l, i), l == 0))
	return sc.nodes[l][i]
}

func (sc *Scope) seatPage(device int64) int { return int(uint64(device) % uint64(len(sc.seats))) }

func (sc *Scope) rosterPage(leaf int) int64 {
	p := leaf / rosterPer
	n := 0
	for i := p * rosterPer; i < min(len(sc.persons), (p+1)*rosterPer); i++ {
		if sc.persons[i] != nil {
			n++
		}
	}
	sc.roster[p] = sc.st.object(rosterPageSize(n, 3))
	return sc.roster[p]
}

func (sc *Scope) writeSeat(p int) int64 {
	n := 0
	for _, q := range sc.persons {
		if q == nil {
			continue
		}
		for _, d := range q.devices {
			if sc.seatPage(d) == p {
				n++
			}
		}
	}
	sc.seats[p] = sc.st.object(20 + n*seatSize)
	return sc.seats[p]
}

// subtree levels: the 64-leaf subtree's root is at depth-3.
func (sc *Scope) subRoot() int { return max(0, sc.depth-3) }

func (sc *Scope) writePath(s int) int64 {
	refs := 0
	for l := sc.subRoot(); l < sc.depth; l++ {
		width := 1 << (2 * (l - sc.subRoot()))
		for i := s * width; i < (s+1)*width && i < len(sc.nodes[l]); i++ {
			if sc.nodes[l][i] != 0 {
				refs++
			}
		}
	}
	sc.paths[s] = sc.st.object(8 + refs*packRef)
	return sc.paths[s]
}

func (sc *Scope) writeIndexes() []int64 {
	upper := 0
	for l := 1; l < sc.subRoot(); l++ {
		for _, id := range sc.nodes[l] {
			if id != 0 {
				upper++
			}
		}
	}
	sc.idx = [4]int64{
		sc.st.object(8 + nonEmpty(sc.roster, func(p int) bool { return sc.occupied(p*rosterPer, rosterPer) })*rosterRef),
		sc.st.object(8 + len(sc.seats)*seatRef),
		sc.st.object(8 + upper*packRef + nonEmpty(sc.paths, func(p int) bool { return sc.occupied(p*subtreeLeaf, subtreeLeaf) })*packRef),
		sc.nodes[0][0],
	}
	return sc.idx[:3]
}

func (sc *Scope) rebuildAll() {
	for l := sc.depth; l >= 0; l-- {
		for i := range sc.nodes[l] {
			sc.writeNode(l, i)
		}
	}
	for p := range sc.roster {
		sc.rosterPage(p * rosterPer)
	}
	for p := range sc.seats {
		sc.writeSeat(p)
	}
	for s := range sc.paths {
		sc.writePath(s)
	}
	sc.writeIndexes()
}

// publish writes the Anchor for the current state; objects is what the
// Authority uploads with it (nil in genesis). It returns the Anchor's
// record and manifest sizes.
func (sc *Scope) publish(objects []int64) (record, manifest int) {
	seq := len(sc.anchors)
	record = anchorSize(skipCount(seq), sc.codes)
	manifest = manifestSize(len(objects) + 1)
	a := Anchor{record: sc.st.object(record), manifest: sc.st.object(manifest), keys: sc.idx}
	sc.anchors = append(sc.anchors, a)
	sc.st.tags[sc.anchorName(seq)] = a.manifest
	return record, manifest
}

func (sc *Scope) anchorName(seq int) string { return fmt.Sprintf("a-%s-1-%d", sc.name, seq) }

// Newest is the newest seq.
func (sc *Scope) Newest() int { return len(sc.anchors) - 1 }

func (sc *Scope) occupied(from, n int) bool {
	for i := from; i < min(len(sc.persons), from+n); i++ {
		if sc.persons[i] != nil {
			return true
		}
	}
	return false
}

func nonEmpty(pages []int64, used func(int) bool) int {
	n := 0
	for p := range pages {
		if used(p) {
			n++
		}
	}
	return n
}
