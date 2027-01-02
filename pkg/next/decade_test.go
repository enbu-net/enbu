//go:build scale

package next_test

import (
	"math/rand/v2"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// Deterministic discrete-event capacity test, not a network benchmark.
// 500k pre-existing 1 MiB files. Every successful edit replaces one.
// One maintenance tick per 30 seconds while the owner is connected.
// No manual cut/prune/rekey anywhere. Each person writes in two spaces,
// reads one more and has no access to the fourth.
const (
	days         = 3653
	people       = 1000
	daily        = 10
	environments = 4
	inventory    = 125000
	ticks        = 2880
	outage       = 183
)

type actor struct {
	writer, second, reader, absent int
}

type workload struct {
	listingState
	touched                           [4]uint64
	dirty                             int
	files                             [inventory]int
	epoch, cursor, stale, inbox, peak int
	target, deadline, oldest          int
	counts, revoked                   []int
}

type decade struct {
	pressure
	throughput                                                           int
	today, maxAge, savedPages, starts, urgent                            int
	batch                                                                bool
	interval                                                             int
	users                                                                [people]actor
	env                                                                  [environments]workload
	random                                                               *rand.Rand
	edits, changes, churn, disconnects, cancelled, full                  int
	rotations, rewrites, controls, queued, highWater, oldPeak, peakStale int
	deletes, put, get, listing, oldParts                                 int64
	prior                                                                [30]int64
}

// A fixed integer mixer distributes names over the 256 expected
// partitions for 125k descriptors. The real index uses a keyed route.
func (w *workload) touch(index int) {
	p := ((uint64(index) * 2654435761) >> 24) & 255
	bit := uint64(1) << (p % 64)
	if w.touched[p/64]&bit == 0 {
		w.dirty++
		w.touched[p/64] |= bit
	}
}

func (d *decade) changeAccess(w *workload) {
	w.accessChanged = true
	w.dirty = 256
	d.put++
	d.get++
	d.queued++
	d.checkpoint(w)
}

func (d *decade) checkpoint(w *workload) {
	w.changed = true
	for i := range w.touched {
		w.changedPages[i] |= w.touched[i]
	}
	d.controls++
	// Events and displaced parts, old snapshot, retirement marker.
	d.queued += 2*w.inbox + 2 + w.dirty
	if d.controls%64 == 0 {
		d.queued += 63
	}
	d.put += int64(w.dirty)
	d.get += int64(256 + w.dirty + 2*w.inbox)
	w.touched = [4]uint64{}
	w.dirty = 0
	d.oldParts += int64(w.inbox)
	w.inbox = 0
	d.put += 3
	d.get += 3
}

func (d *decade) removeAndReplace() {
	a := &d.users[d.churn%people]
	for _, s := range []int{a.writer, a.second, a.reader} {
		w := &d.env[s]
		d.changeAccess(w)
		d.departure(w)
		d.rotations++
		d.changeAccess(w)
	}
	// A replacement has its own fresh device and a new assignment.
	*a = actor{a.absent, a.writer, a.second, a.reader}
	d.churn++
}

func (d *decade) roles() {
	a := &d.users[d.random.IntN(people)]
	for _, scope := range []int{a.writer, a.reader} {
		w := &d.env[scope]
		// Only the encrypted roster and pages touched by pending edits.
		w.accessChanged = true
		d.savedPages += 256 - w.dirty
		d.put++
		d.get += 2
		d.queued++
		d.checkpoint(w)
	}
	a.writer, a.reader = a.reader, a.writer
	d.changes += 2
}

func (d *decade) write(person, day int) {
	a := d.users[person]
	s := a.writer
	if d.random.IntN(2) == 1 {
		s = a.second
	}
	if s == a.reader || s == a.absent {
		panic("invalid assignment")
	}
	w := &d.env[s]
	// A failed attempt does not satisfy the ten successful writes.
	if d.random.IntN(100) == 0 {
		d.cancelled++
		d.put++
		d.get++
		// The writer cannot delete chunks. The signed handoff also
		// needs a PUT and exact readback, and remains until serviced.
		d.put++
		d.get++
		d.tickets++
		d.maxTickets = max(d.maxTickets, d.tickets)
	}
	if d.random.IntN(50) == 0 {
		d.disconnects++
		d.get++
	}
	if !d.sustained && day == 1850 && d.full < 500 {
		d.full++
		d.put++
	}
	index := d.random.IntN(inventory)
	w.touch(index)
	w.replace(index)
	d.edits++
	w.inbox++
	w.peak = max(w.peak, w.inbox)
	d.listing += 2
	// Fresh ordinals have no probe. Count part + signed edit readbacks
	// and two prefix queries. Account for GUI polling separately.
	d.put += 2
	d.get += 2
}

func (d *decade) tick(seq int) {
	limit := next.AutoDeletes
	d.listing++ // owner cancellation inbox
	if d.tickets > 0 {
		// At most one receipt per tick. Confirmed part, uncertain
		// ordinal and receipt, plus the ticket and scope checks.
		d.tickets--
		d.deletes += 3
		d.get += 3
		d.listing += 2
		limit -= 3
	}
	n := min(limit, d.queued)
	d.queued -= n
	d.deletes += int64(n)
	w := &d.env[seq%environments]
	written := 0
	if seq/environments%d.interval == 0 {
		written = min(w.stale, d.throughput)
	}
	for range written {
		for w.files[w.cursor] >= w.target {
			w.cursor = (w.cursor + 1) % inventory
		}
		w.touch(w.cursor)
		w.replace(w.cursor)
		w.cursor = (w.cursor + 1) % inventory
	}
	if written > 0 {
		d.rewrites += written
		d.queued += written
		d.put += int64(written)
		d.get += int64(written) * 2
		d.oldParts += int64(written)
	}
	if written > 0 || w.inbox >= next.CutThreshold {
		d.checkpoint(w)
	}
	d.highWater = max(d.highWater, d.queued)
	if d.observedControls != d.controls {
		d.observedControls = d.controls
		d.changedPolls++
		d.pollScopes()
	}
}

func (d *decade) day(day int, offline bool) {
	d.today = day
	full := d.sustained && day >= fullStart && day < fullStart+fullDays
	if !offline && !full {
		d.service()
		for d.churn < (day+1)*2000/days {
			d.removeAndReplace()
		}
		for d.changes < 2*(day+1) {
			d.roles()
		}
	}
	if full {
		d.hold()
	} else {
		d.publishDay(day, offline)
	}
	sum := 0
	for i := range d.env {
		sum += d.observe(&d.env[i])
	}
	d.peakStale = max(d.peakStale, sum)
	d.prior[day%30] = d.oldParts
	d.oldParts = 0
	var retained int64
	for _, n := range d.prior {
		retained += n
	}
	d.oldPeak = max(d.oldPeak, int(retained))
}

func TestDecadeWorkload(t *testing.T) {
	t.Parallel()
	sample := measurePolling(t)
	for _, scenario := range []struct {
		absent, batch, sustained     bool
		interval, throughput, urgent int
	}{
		{false, false, false, 15, 128, 0}, {false, false, false, 1, 8, 0},
		{false, false, false, 1, next.AutoParts, 0}, {true, false, false, 1, next.AutoParts, 0},
		{true, false, false, 1, 8, 0}, {true, false, true, 1, 8, 0},
		{false, true, false, 1, 8, 0}, {false, true, false, 1, next.AutoParts, 0},
		{true, true, false, 1, 8, 0}, {false, true, false, 1, 8, 200},
	} {
		absent := scenario.absent
		d := &decade{interval: scenario.interval, throughput: scenario.throughput, random: rand.New(rand.NewPCG(73, 2026))}
		d.batch, d.urgent, d.sustained = scenario.batch, scenario.urgent, scenario.sustained
		for i := range d.env {
			d.env[i].counts = []int{inventory}
		}
		for i := range d.users {
			n := i % environments
			d.users[i] = actor{n, (n + 1) % 4, (n + 2) % 4, (n + 3) % 4}
		}
		for day := range days {
			d.day(day, absent && day >= offlineStart && day < offlineStart+outage)
		}
		d.reportPressure(t, absent, sample)
		d.report(t, absent)
	}
}

func (d *decade) report(t *testing.T, absent bool) {
	t.Helper()
	peak, total, stale, active := 0, 0, 0, 0
	for i := range d.env {
		w := &d.env[i]
		peak = max(peak, w.peak)
		total += w.inbox
		active += w.stale
		stale += inventory - w.counts[w.epoch]
	}
	t.Logf("interval=%d parts_per_tick=%d grouped=%t urgent_every=%d", d.interval, d.throughput, d.batch, d.urgent)
	if !d.batch && d.throughput == next.AutoParts && stale != 0 {
		t.Fatal("ideal bandwidth did not catch up")
	}
	t.Logf("owner_offline_183d=%t accepted=%d churn=%d rotations=%d role_changes=%d disconnect=%d cancel=%d full=%d", absent, d.edits, d.churn, d.rotations, d.changes, d.disconnects, d.cancelled, d.full)
	t.Logf("unchanged_page_writes_avoided=%d", d.savedPages)
	t.Logf("max_inbox=%d max_delete_debt=%d max_stale_eod=%d end_inbox=%d end_stale=%d end_delete=%d", peak, d.highWater, d.peakStale, total, stale, d.queued)
	t.Logf("rekey_MiB=%d checkpoints=%d retained_boundaries=%d estimated_PUT=%d GET=%d LIST=%d deleted_objects=%d peak_30d_noncurrent_MiB=%d", d.rewrites, d.controls, d.controls/64, d.put, d.get, d.listing, d.deletes, d.oldPeak)
	if d.edits != 36530000 || d.churn != 2000 || d.changes != 2*days || d.rotations != 6000 || total >= environments*(next.CutThreshold+20) || d.queued > 4096 {
		t.Fatal("accounting or catch-up failed")
	}
	if absent && peak <= 1<<17 || !absent && peak > next.CutThreshold+100 {
		t.Fatal("unrealistic inbox")
	}
	d.checkDelay(t, absent, stale, active)
}
