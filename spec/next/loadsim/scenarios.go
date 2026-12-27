package main

import "slices"

const devicesEach = 3

// seatsPerPage is the seat page size (keys.md); the -seats flag changes
// it to compare.
var seatsPerPage = 64

// Stat summarizes one operation over several devices.
type Stat struct {
	Requests, Rounds int
	Bytes            int // the average over the sample
	MaxBytes         int
}

func summarize(ms []*Meter, bytes func(*Meter) int) Stat {
	var s Stat
	for _, m := range ms {
		b := bytes(m)
		s.Bytes += b
		s.MaxBytes = max(s.MaxBytes, b)
		s.Requests = max(s.Requests, m.Total())
		s.Rounds = max(s.Rounds, m.Rounds)
	}
	if len(ms) > 0 {
		s.Bytes /= len(ms)
	}
	return s
}

func down(m *Meter) int { return m.Down }

// members picks up to n leaves spread over the occupied ones.
func members(sc *Scope, n int) []int {
	var all []int
	for leaf, p := range sc.persons {
		if p != nil {
			all = append(all, leaf)
		}
	}
	step := max(1, len(all)/n)
	var out []int
	for i := 0; i < len(all); i += step {
		out = append(out, all[i])
	}
	return out
}

// MembershipResult is one row of the membership table.
type MembershipResult struct {
	People, Depth           int
	Add, Remove             *Change
	MemberAdd, MemberRemove Stat
	Anchor                  int
}

// Membership measures one addition and one removal at n people: what the
// Authority writes and what an up-to-date member downloads.
func Membership(n int) MembershipResult {
	st := newStore()
	sc := newScope(st, "s", n, n+1, devicesEach, 1, seatsPerPage)
	res := MembershipResult{People: n, Depth: sc.depth}
	change := func(do func() *Change) (*Change, Stat) {
		var devs []*Device
		for _, leaf := range members(sc, 64) {
			devs = append(devs, &Device{cache: snapshotCache(st), pin: sc.Newest(), leaf: leaf})
		}
		c := do()
		var ms []*Meter
		for _, d := range devs {
			if sc.persons[d.leaf] != nil {
				ms = append(ms, d.CatchUp(sc, Spec))
			}
		}
		return c, summarize(ms, down)
	}
	var leaf int
	res.Add, res.MemberAdd = change(func() *Change { c, l := sc.AddPerson(devicesEach); leaf = l; return c })
	res.Remove, res.MemberRemove = change(func() *Change { return sc.RemovePerson(leaf) })
	res.Anchor = res.Add.Anchor
	return res
}

// BackResult is a device returning after k membership changes.
type BackResult struct {
	K           int
	Spec, Batch *Meter
	Walked      int // Anchors on the skip path
}

// Back measures a device of the first person after k changes (each an
// addition or removal in its own Anchor), both ways. Every rewritten page
// counts as new content, as with k unrelated changes: that the repeated
// addition and removal here restores a seat page is not credited.
func Back(n int, ks []int) []BackResult {
	var out []BackResult
	for _, k := range ks {
		st := newStore()
		sc := newScope(st, "s", n, n+1, devicesEach, 1, seatsPerPage)
		a := &Device{cache: snapshotCache(st), pin: sc.Newest(), leaf: 0}
		b := &Device{cache: snapshotCache(st), pin: sc.Newest(), leaf: 0}
		leaf := -1
		for i := range k {
			if i%2 == 0 {
				_, leaf = sc.AddPerson(devicesEach)
			} else {
				sc.RemovePerson(leaf)
			}
		}
		walked := len(hops(sc.Newest(), a.pin))
		out = append(out, BackResult{K: k, Spec: a.CatchUp(sc, Spec), Batch: b.CatchUp(sc, Batched), Walked: walked})
	}
	return out
}

// Join measures a new device (no pin, empty cache) opening one scope.
func Join(n int) *Meter {
	st := newStore()
	sc := newScope(st, "s", n, n+1, devicesEach, 1, seatsPerPage)
	_, leaf := sc.AddPerson(devicesEach)
	d := &Device{cache: Cache{}, pin: -1, leaf: leaf}
	return d.CatchUp(sc, Spec)
}

// InboxDay is the Inbox after a year of a steady workload with deletions
// limited to perDay.
type InboxDay struct {
	CommitsPerDay, DeletesNeeded, DeleteCap int
	Backlog, Inbox, Pages                   int
}

// Inbox simulates a year of daily cuts in s scopes: every covered Commit
// root, superseded Snapshot root, Coverage root past the horizon and
// finished deletion-plan root is one package-version delete.
func Inbox(commitsPerDay, scopes, deleteCap, page int) InboxDay {
	backlogCommits, backlogOther := 0, 0
	for range 365 {
		backlogCommits += commitsPerDay
		backlogOther += 3 * scopes
		budget := deleteCap
		take := min(budget, backlogOther) // control roots first: they are few
		backlogOther -= take
		budget -= take
		backlogCommits -= min(budget, backlogCommits)
	}
	inbox := commitsPerDay + backlogCommits + 2*scopes // U + D_c + 2S
	return InboxDay{
		CommitsPerDay: commitsPerDay, DeletesNeeded: commitsPerDay + 3*scopes, DeleteCap: deleteCap,
		Backlog: backlogCommits + backlogOther, Inbox: inbox, Pages: (inbox + page - 1) / page,
	}
}

func sortedKeys(m map[string]int) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}
