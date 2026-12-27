package main

// Device is a member device of one scope: its cache, its pin and its leaf.
type Device struct {
	cache Cache
	pin   int // pinned seq; -1 for a new device
	leaf  int
}

// Mode selects how a device finds and walks Anchors.
type Mode int

const (
	// Spec is the procedure as README.md and keys.md write it: probe
	// seq + 1, double then bisect one probe at a time, and follow skip
	// links one record at a time.
	Spec Mode = iota
	// Batched probes seq + 1 like every sync, then 2^i ahead four doublings
	// per round,
	// narrows the gap 16 ways per round, and fetches every Anchor of the skip path by name in one round
	// (the path's seqs follow from the pin and the newest seq alone).
	Batched
)

// snapshotCache returns a cache holding every object stored so far: what a
// member that was up to date holds (more than it needs, never less).
func snapshotCache(st *Store) Cache {
	c := Cache{}
	for id := range st.sizes {
		c[id] = true
	}
	return c
}

// discover finds the newest seq from the pin by probing names.
func discover(sc *Scope, m *Meter, from int, mode Mode) int {
	exists := func(r *Round, seq int) bool { return r.probe(sc.st, sc.anchorName(seq)) != 0 }
	if mode == Spec {
		found := false
		m.round(func(r *Round) { found = exists(r, from+1) })
		if !found {
			return from
		}
		lo, hi := from+1, 0
		for step := 2; hi == 0; step *= 2 {
			m.round(func(r *Round) {
				if exists(r, from+step) {
					lo = from + step
				} else {
					hi = from + step
				}
			})
		}
		for hi-lo > 1 {
			mid := (lo + hi) / 2
			m.round(func(r *Round) {
				if exists(r, mid) {
					lo = mid
				} else {
					hi = mid
				}
			})
		}
		return lo
	}
	found := false // every sync probes seq + 1; only then the batch below
	m.round(func(r *Round) { found = exists(r, from+1) })
	if !found {
		return from
	}
	lo, hi := from+1, 0
	for i := 1; hi == 0; i += 4 { // four doublings per round: 2, 4, 8, 16; 32 ...
		m.round(func(r *Round) {
			for j := i; j < i+4; j++ {
				if exists(r, from+1<<j) {
					if hi == 0 {
						lo = from + 1<<j
					}
				} else if hi == 0 {
					hi = from + 1<<j
				}
			}
		})
	}
	for hi-lo > 1 {
		step := max(1, (hi-lo)/16)
		m.round(func(r *Round) {
			nlo, nhi := lo, hi
			for s := lo + step; s < hi; s += step {
				if exists(r, s) {
					nlo = s
				} else if nhi == hi {
					nhi = s
				}
			}
			lo, hi = nlo, nhi
		})
	}
	return lo
}

// hops is the skip path from n down to the pin p (keys.md, Catching up):
// at each Anchor the skip that lands lowest but not below p.
func hops(n, p int) []int {
	var out []int
	for a := n; a > p; {
		out = append(out, a)
		d := 1
		for d*2 <= a-p {
			d *= 2
		}
		a -= d
	}
	return out
}

// CatchUp moves the device's pin to the newest Anchor and opens the newest
// data key, counting every request.
func (d *Device) CatchUp(sc *Scope, mode Mode) *Meter {
	m := newMeter()
	n := discover(sc, m, d.pin, mode)
	if n == d.pin {
		return m
	}
	path := hops(n, max(d.pin, 0))
	if d.pin < 0 {
		path = []int{n}
	}
	if mode == Spec {
		for _, seq := range path { // the newest came with its probe's manifest
			m.round(func(r *Round) { r.fetch(sc.st, d.cache, sc.anchors[seq].record) })
		}
	} else {
		m.round(func(r *Round) {
			for _, seq := range path[1:] {
				r.probe(sc.st, sc.anchorName(seq))
			}
		})
		m.round(func(r *Round) {
			for _, seq := range path {
				r.fetch(sc.st, d.cache, sc.anchors[seq].record)
			}
		})
	}
	d.openKeys(sc, m, n)
	d.pin = n
	return m
}

// openKeys climbs from the device's leaf to the newest data key and reads
// its own roster page (keys.md, Catching up, step 3).
func (d *Device) openKeys(sc *Scope, m *Meter, n int) {
	st, c, keys := sc.st, d.cache, sc.anchors[n].keys
	if d.pin >= 0 && sc.anchors[d.pin].keys == keys {
		return
	}
	sub := sc.subRoot()
	m.round(func(r *Round) {
		r.fetch(st, c, keys[3]) // tree root
		r.fetch(st, c, keys[2]) // path index
		r.fetch(st, c, keys[0]) // roster index, opened after the climb
		r.fetch(st, c, keys[1]) // seat index: its leaf may have moved
	})
	// A device with a pin asks for the path of the leaf it had together with
	// its seat page, which confirms the leaf; a new one learns its leaf first.
	seat := sc.seats[sc.seatPage(sc.persons[d.leaf].devices[0])]
	if d.pin < 0 {
		m.round(func(r *Round) { r.fetch(st, c, seat) })
	}
	m.round(func(r *Round) {
		r.fetch(st, c, sc.paths[d.leaf/subtreeLeaf])
		for l := 1; l < sub; l++ { // upper nodes, listed in the path index
			r.fetch(st, c, sc.nodes[l][d.leaf>>(2*(sc.depth-l))])
		}
		r.fetch(st, c, seat)
	})
	m.round(func(r *Round) { // the subtree's nodes on its path, from the path page
		for l := max(sub, 1); l < sc.depth; l++ {
			r.fetch(st, c, sc.nodes[l][d.leaf>>(2*(sc.depth-l))])
		}
	})
	m.round(func(r *Round) { r.fetch(st, c, sc.nodes[sc.depth][d.leaf]) }) // its leaf, from its parent's seal
	m.round(func(r *Round) { r.fetch(st, c, sc.roster[d.leaf/rosterPer]) })
}

// SyncIdle is a sync that finds nothing new: one Root probe, a Grant and an
// Anchor probe per scope, and the Inbox listing of I tags in pages of P.
func SyncIdle(scopes, inbox, page int) *Meter {
	m := newMeter()
	pages := max(1, (inbox+page-1)/page)
	m.round(func(r *Round) {
		r.used = true
		r.m.Requests[reqMiss] += 1 + 2*scopes
		r.list(min(inbox, page))
	})
	for p := 1; p < pages; p++ { // each page names the next (Link header)
		m.round(func(r *Round) { r.list(min(page, inbox-p*page)) })
	}
	return m
}
