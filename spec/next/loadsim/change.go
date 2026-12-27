package main

// Change is one membership change published in one Anchor.
type Change struct {
	Meter   *Meter
	Objects map[string]int // bytes written per record kind
	Anchor  int            // Anchor record bytes
}

func (c *Change) add(kind string, st *Store, id int64) []int64 {
	if id == 0 {
		return nil
	}
	c.Objects[kind] += st.sizes[id]
	return []int64{id}
}

// apply refreshes the path of leaf (keys.md, Operations), rewrites the
// roster page, the seat pages of the given devices, the path page and the
// indexes, and publishes them in one Anchor with the cards of its newCards
// new devices (README, Placement: an Anchor's root holds the device cards
// it introduced).
func (sc *Scope) apply(leaf int, devices []int64, newLeaf bool, newCards int) *Change {
	c := &Change{Meter: newMeter(), Objects: map[string]int{}}
	var out []int64
	for range newCards {
		out = append(out, c.add("device cards", sc.st, sc.st.object(cardSize))...)
	}
	if newLeaf {
		out = append(out, c.add("leaf", sc.st, sc.writeNode(sc.depth, leaf))...)
	}
	for l, i := sc.depth-1, leaf/arity; l >= 0; l, i = l-1, i/arity {
		out = append(out, c.add("nodes", sc.st, sc.writeNode(l, i))...)
	}
	out = append(out, c.add("roster page", sc.st, sc.rosterPage(leaf))...)
	pages := map[int]bool{}
	for _, d := range devices {
		pages[sc.seatPage(d)] = true
	}
	for p := range pages {
		out = append(out, c.add("seat pages", sc.st, sc.writeSeat(p))...)
	}
	out = append(out, c.add("path page", sc.st, sc.writePath(leaf/subtreeLeaf))...)
	for _, id := range sc.writeIndexes() {
		out = append(out, c.add("indexes", sc.st, id)...)
	}
	seq := len(sc.anchors)
	m := c.Meter
	m.round(func(r *Round) { r.probe(sc.st, sc.anchorName(seq)) }) // read before push
	rec, man := sc.publish(out)
	c.Anchor = rec
	m.round(func(r *Round) { // the blobs and the Anchor record in parallel
		r.used = true
		for _, id := range out {
			r.m.Requests[reqPut]++
			r.m.Up += sc.st.sizes[id]
		}
		r.m.Requests[reqPut]++
		r.m.Up += rec
	})
	m.round(func(r *Round) { // then the manifest, by tag
		r.used = true
		r.m.Requests[reqPut]++
		r.m.Up += man
	})
	return c
}

// AddPerson adds a person with n devices at the first free leaf.
func (sc *Scope) AddPerson(n int) (*Change, int) {
	for leaf, p := range sc.persons {
		if p == nil {
			q := sc.place(leaf, n)
			return sc.apply(leaf, q.devices, true, n), leaf
		}
	}
	panic("scope full")
}

// RemovePerson removes the person at leaf: the leaf goes, its path is
// refreshed.
func (sc *Scope) RemovePerson(leaf int) *Change {
	devices := sc.persons[leaf].devices
	sc.unplace(leaf)
	sc.writeNode(sc.depth, leaf)
	return sc.apply(leaf, devices, false, 0)
}

// RemoveDevice removes one device of the person at leaf: a new person seed
// for the rest, its path refreshed.
func (sc *Scope) RemoveDevice(leaf int) *Change {
	p := sc.persons[leaf]
	gone := p.devices[len(p.devices)-1]
	p.devices = p.devices[:len(p.devices)-1]
	return sc.apply(leaf, []int64{gone}, true, 0)
}

// Cut publishes an Anchor that changes no membership (a daily cut): the
// keys-head is the same, so members fetch only the Anchor.
func (sc *Scope) Cut() {
	sc.publish(nil)
}
