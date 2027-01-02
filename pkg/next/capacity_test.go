//go:build scale

package next_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// A histogram is test instrumentation only. The actual snapshot carries two
// generation numbers and one timestamp, not an event or a timer per file.
const waitDays = int(next.BatchWindow / 86400)

func (d *decade) departure(w *workload) {
	w.revoked = append(w.revoked, d.today)
	w.counts = append(w.counts, 0)
	w.epoch++
	if !d.batch || d.urgent != 0 && (d.churn+1)%d.urgent == 0 {
		d.activate(w)
	} else if w.deadline == 0 {
		w.deadline = d.today + waitDays
	}
}

func (d *decade) activate(w *workload) {
	w.target, w.deadline = w.epoch, 0
	w.stale = inventory - w.counts[w.epoch]
	d.starts++
}

func (d *decade) service() {
	for i := range d.env {
		w := &d.env[i]
		if w.deadline != 0 && w.deadline <= d.today {
			d.activate(w)
			d.checkpoint(w)
		}
	}
}

func (w *workload) replace(i int) {
	old := w.files[i]
	if old == w.epoch {
		return
	}
	if old < w.target {
		w.stale--
	}
	w.counts[old]--
	w.files[i] = w.epoch
	w.counts[w.epoch]++
	if w.counts[w.epoch] == inventory {
		w.target, w.deadline = w.epoch, 0
	}
}

func (d *decade) observe(w *workload) int {
	for w.oldest < w.epoch && w.counts[w.oldest] == 0 {
		w.oldest++
	}
	old := inventory - w.counts[w.epoch]
	if old < w.stale || w.stale < 0 || (old == 0) != (w.oldest == w.epoch) {
		panic("rotation accounting")
	}
	if old != 0 {
		age := d.today - w.revoked[w.oldest] + 1
		d.maxAge = max(d.maxAge, age)
	}
	return old
}

// Stop both turnover and user edits. Every deferred version still counts
// as exposed until it is actually replaced. No special final sweep.
func (d *decade) drain() int {
	for day := range 365 {
		left := 0
		for i := range d.env {
			w := &d.env[i]
			left += inventory - w.counts[w.epoch]
		}
		if left == 0 {
			return day
		}
		d.today = days + day
		d.service()
		for k := range ticks {
			d.tick(k)
		}
	}
	return 365
}

func (d *decade) checkDelay(t *testing.T, absent bool, stale, active int) {
	t.Helper()
	starts, rewrites := d.starts, d.rewrites
	drain := d.drain()
	t.Logf("starts=%d end_active=%d end_deferred=%d oldest_eod_days=%d drain_days=%d extra_MiB=%d",
		starts, active, stale-active, d.maxAge, drain, d.rewrites-rewrites)
	if drain > waitDays+22 || d.maxAge > waitDays+22+outage || !absent && d.maxAge > waitDays+22 {
		t.Fatal("missed modeled deadline plus a complete inventory pass")
	}
	// A concurrent edit still rewrites its page. Across the fixed mixed
	// workload, a majority of pages must be reusable on rights changes.
	if d.savedPages < 128*d.changes || d.savedPages > 256*d.changes {
		t.Fatal("rights-only index churn")
	}
	if d.batch && (starts > 600 || rewrites >= 65000000) {
		t.Fatal("rotation cost regression")
	}
}
