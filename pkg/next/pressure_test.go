//go:build scale

package next_test

import (
	"bytes"
	"context"
	"math/bits"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// The last four days without the owner and the first three days after
// returning have no writable storage, even for control updates. There is
// no automatic capacity recovery assumption before that external repair.
const (
	offlineStart = 1700
	fullStart    = offlineStart + outage - 4
	fullDays     = 7
)

type pressure struct {
	sustained                                    bool
	held, maxHeld, retries, resubmitted, cleared int
	tickets, maxTickets                          int
	observedControls, changedPolls               int
	scopeRounds, coldRounds, leafReads           int64
}

func (d *decade) hold() {
	// One retry per affected device per day, plus today's newly blocked
	// attempts. Nothing becomes visible and no maintenance write succeeds.
	if d.held > 0 {
		d.put += people
		d.retries += people
	}
	d.full += people * daily
	d.put += people * daily
	d.held += people * daily
	d.maxHeld = max(d.maxHeld, d.held)
}

// Deferred edits are local work. After storage is restored, users review
// them against their current permissions and versions before re-submitting
// up to ten per person per day, on top of the ten fresh writes. This models
// successful manual review, never automatic approval of old drafts.
func (d *decade) publishDay(day int, offline bool) {
	extra := min(d.held, people*daily)
	d.held -= extra
	d.resubmitted += extra
	if d.held == 0 && extra != 0 {
		d.cleared = day - fullStart + 1
	}
	total := people*daily + extra
	tick := 0
	for i := range total {
		d.write(i%people, day)
		if !offline && (i+1)*ticks >= (tick+1)*total {
			d.tick(tick)
			tick++
		}
	}
}

type meterRemote struct {
	*store.Memory
	get, list int
}

func (r *meterRemote) Get(ctx context.Context, k string) ([]byte, error) {
	r.get++
	return r.Memory.Get(ctx, k)
}

func (r *meterRemote) List(ctx context.Context, k string) ([]string, error) {
	r.list++
	return r.Memory.List(ctx, k)
}

type pollSample struct {
	get, list, syncGet, syncList int
	base, perEdit                int
}

// Measure calls at the Remote boundary, including absent probes. A real
// adapter can translate one such call into several billable operations.
func measurePolling(t *testing.T) pollSample {
	t.Helper()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	r := &meterRemote{Memory: f.repo}
	c, err := next.Open(f.ctx, r, b.local, b.keys, next.ID{})
	ok(t, err)
	b.Client = c
	_ = f.status(b)
	r.get, r.list = 0, 0
	_, err = b.Maintain(f.ctx)
	ok(t, err)
	p := pollSample{get: r.get, list: r.list}
	r.get, r.list = 0, 0
	_, err = b.Listing(f.ctx, f.s)
	ok(t, err)
	p.syncGet, p.syncList = r.get, r.list
	raw, err := b.local.Read("journal")
	ok(t, err)
	p.base = len(raw)
	data := make([]byte, 1<<20)
	for _, key := range []string{"first", "second", "third"} {
		_, err = b.Upload(f.ctx, f.s, next.Edit{Name: key}, bytes.NewReader(data))
		ok(t, err)
		after, e := b.local.Read("journal")
		ok(t, e)
		p.perEdit = max(p.perEdit, len(after)-len(raw))
		raw = after
	}
	t.Logf("idle_remote_get=%d list=%d empty_status_get=%d list=%d journal_sample_base=%d max_delta=%d", p.get, p.list, p.syncGet, p.syncList, p.base, p.perEdit)
	if p.get == 0 || p.syncGet == 0 || p.syncList == 0 || p.perEdit <= 0 {
		t.Fatal("missing sample")
	}
	return p
}

func (d *decade) reportPressure(t *testing.T, absent bool, p pollSample) {
	t.Helper()
	t.Logf("sustained_full=%t blocked_new=%d failed_retries=%d held_max=%d reviewed_resubmissions=%d cleared_day_from_start=%d delegated_peak=%d end_tickets=%d", d.sustained, d.full, d.retries, d.maxHeld, d.resubmitted, d.cleared, d.maxTickets, d.tickets)
	if d.sustained {
		if d.full != fullDays*people*daily || d.maxHeld != d.full || d.resubmitted != d.full ||
			d.held != 0 || d.cleared != 2*fullDays || d.retries != (fullDays-1)*people {
			t.Fatal("lost or silently accepted blocked updates")
		}
	} else if d.full != 500 {
		t.Fatal("missing transient quota events")
	}
	if d.tickets != 0 || absent && d.maxTickets < 10000 {
		t.Fatal("delegated cleanup backlog")
	}
	if absent {
		pending := outage * daily
		if d.sustained {
			pending += 3 * daily
		}
		bytesEst := p.base + pending*p.perEdit
		t.Logf("offline_unconfirmed_per_user=%d projected_journal_bytes=%d", pending, bytesEst)
		if pending > 4096 || bytesEst > 96<<20 {
			t.Fatal("modeled per-user journal exceeded")
		}
	}
	d.reportPolling(t, p)
}

type listingState struct {
	warm, changed, accessChanged bool
	changedPages                 [4]uint64
}

// The root can advance several times between polls. Count the union
// of affected leaf partitions, or the full 256 on a new access ID.
// This inventory fits in the 128 MiB display cache for streamed files.
func (d *decade) pollScopes() {
	for i := range d.env {
		w := &d.env[i]
		if !w.changed {
			continue
		}
		d.scopeRounds++
		if !w.warm || w.accessChanged {
			d.coldRounds++
			d.leafReads += 256
		} else {
			for _, mask := range w.changedPages {
				d.leafReads += int64(bits.OnesCount64(mask))
			}
		}
		w.listingState = listingState{warm: true}
	}
}

// Stress case: all participants idle and connected between edits, with
// 250 displays per environment. Compare a global refresh, scoped refresh
// without a cache and scoped refresh with page reuse. Excludes inbox
// replay, ordinary downloads and provider-specific pagination.
func (d *decade) reportPolling(t *testing.T, p pollSample) {
	t.Helper()
	const viewers = people / environments
	polls := int64(days) * ticks * people
	global := int64(d.changedPolls) * people
	visible := d.scopeRounds * viewers
	idle := polls * int64(p.get)
	control := int64(d.controls) * people
	base := d.get + idle + control
	// Include one roster reload per changed access, plus initial load.
	roster := d.coldRounds * viewers
	globalGET := base + global*int64(p.syncGet+256) + roster
	coldGET := base + visible*int64(p.syncGet+256) + roster
	leaves := d.leafReads * viewers
	get := base + visible*int64(p.syncGet) + roster + leaves
	list := d.listing + polls*int64(p.list) + visible*int64(p.syncList)
	if global > polls || visible <= 0 || visible >= global || leaves <= 0 || get >= coldGET || coldGET >= globalGET || list <= d.listing {
		t.Fatal("polling accounting")
	}
	t.Logf("member_polls=%d idle_GET=%d control_GET=%d global_refreshes=%d visible_refreshes=%d cold_rosters=%d warm_leaf_GET=%d", polls, idle, control, global, visible, roster, leaves)
	t.Logf("global_cold_total_GET=%d scoped_cold_total_GET=%d scoped_cached_total_GET=%d scoped_LIST=%d", globalGET, coldGET, get, list)
}
