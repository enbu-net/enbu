//go:build scale

package next

import (
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Capacity envelope, not a transfer benchmark. Every departing reader knew
// the same immutable 1 TiB archive. Keep one unpublished replacement across
// departures, just as beginWork does. Use the production rotation state.
const (
	archiveDays  = 3653
	archiveParts = (1 << 40) / ChunkSize
)

type archiveLoad struct {
	started, done, partial, longest, n, debt int
}

func archiveFile(t *testing.T, v *view) {
	t.Helper()
	d := stream{ID: ID{1}, Key: make([]byte, 32), Generation: v.snap.Rotation.Generation, Size: 1 << 40}
	x, err := d.value("archive")
	if err != nil {
		t.Fatal(err)
	}
	v.live[wire.VersionID{}] = &wire.SnapshotCandidate{Value: x}
}

func archiveRun(t *testing.T, mbps int64, batch bool) archiveLoad {
	t.Helper()
	v := emptyView(Scope{1})
	defer v.close()
	archiveFile(t, v)
	r := &v.snap.Rotation
	// Sequential read, conditional upload and verification read. Bandwidth
	// is the residual available to this one environment, after other work.
	budget := min(int(mbps*1000000*86400/(8*3*ChunkSize)), 720*AutoParts)
	a := archiveLoad{started: -1}
	for day := range archiveDays + 365 {
		now := int64(1700000000) + int64(day)*86400
		if day < archiveDays && a.n < (day+1)*2000/archiveDays {
			when := int64(0)
			if batch {
				when = now
			}
			r.remove(when)
			a.n++
			if a.started < 0 {
				a.started = day
			}
		}
		if day == archiveDays {
			a.debt = a.partial
		}
		v.finishRotation(now)
		if a.started >= 0 {
			a.longest = max(a.longest, day-a.started+1)
		}
		if !r.Active {
			continue
		}
		a.partial += min(budget, archiveParts-a.partial)
		if a.partial == archiveParts {
			archiveFile(t, v)
			v.finishRotation(now)
			a.started, a.partial = -1, 0
			a.done++
		}
	}
	if a.n != 2000 || a.started >= 0 || r.Active || r.Due != 0 || !r.valid() {
		t.Fatal("unfinished archive", a, r)
	}
	return a
}

func TestArchiveChurn(t *testing.T) {
	t.Parallel()
	for _, mbps := range []int64{10, 100, 1000} {
		strict := archiveRun(t, mbps, false)
		grouped := archiveRun(t, mbps, true)
		t.Logf("archive_TiB=1 Mbps=%d departures=2000 passes_including_drain=%d grouped=%d longest_days=%d grouped_longest=%d partial_parts_at_year10=%d grouped_partial=%d",
			mbps, strict.done, grouped.done, strict.longest, grouped.longest, strict.debt, grouped.debt)
		if grouped.done >= strict.done || strict.done > 2000 || grouped.longest > strict.longest+int(BatchWindow/86400) {
			t.Fatal("archive progress discarded or postponed")
		}
	}
}
