package next

import (
	"context"
	"math"
	"slices"
	"testing"

	"pgregory.net/rapid"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/clock"
)

func UseClockForTest(c *Client, now clock.Clock) { c.clock = now }

// Insert only a *confirmed descriptor*. No body is materialized. The test
// remote counts body operations and a download would fail with ErrAbsent.
func LargeDescriptorForTest(ctx context.Context, c *Client, s Scope, size uint64) error {
	return c.update(ctx, s, func(v *view) error {
		const name = "archive"
		d := c.fresh(v, name)
		defer clear(d.Key)
		d.Size, d.Sum = size, hash([]byte(name))
		value, err := d.value(name)
		if err != nil {
			return err
		}
		k := wire.VersionID{Artifact: fileID(s, name), Commit: wire.StatementID(d.ID)}
		v.live[k] = &wire.SnapshotCandidate{Version: k, Author: c.id, Value: value}
		v.names[k.Artifact] = name
		return nil
	})
}

func TestRotationLimits(t *testing.T) {
	t.Parallel()
	for _, r := range []rotation{
		{Generation: 1}, {Minimum: 1}, {Due: 1}, {Active: true}, {Generation: math.MaxUint64, Minimum: math.MaxUint64},
		{Generation: 1, Minimum: 1, Due: BatchWindow + 1}, {Generation: 1, Due: -1},
	} {
		if r.valid() {
			t.Fatal("accepted inconsistent rotation", r)
		}
	}
	for _, now := range []int64{-1, 0, math.MaxInt64} {
		r := rotation{}
		r.remove(now)
		if !r.valid() || !r.Active || r.Due != 0 {
			t.Fatal("unsafe deadline", r)
		}
	}
	v := seedIndex(t, 2)
	defer v.close()
	for _, x := range v.live {
		d, err := descriptor(x.Value)
		if err != nil {
			t.Fatal(err)
		}
		d.Size = math.MaxUint64
		x.Value, err = d.value(x.Value.Metadata.Name)
		clear(d.Key)
		if err != nil {
			t.Fatal(err)
		}
	}
	v.snap.Rotation.remove(1)
	if _, p := v.files(); p.Bytes != "36893488147419103230" || p.Bytes != p.DeferredBytes {
		t.Fatal("byte total overflow", p)
	}
}

// A reference queue remembers a promise per departure. The implementation
// uses constant-size state. Steps can also fold an update into a new upload.
func TestPropertyRotationObligations(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		v := emptyView(Scope{1})
		defer v.close()
		r := &v.snap.Rotation
		now := int64(1700000000)
		var file, gen, required uint64
		var promises []int64
		for _, op := range rapid.SliceOfN(rapid.IntRange(0, 6), 1, 100).Draw(t, "schedule") {
			switch op {
			case 0, 1:
				gen++
				promises = append(promises, now+BatchWindow)
				r.remove(now)
			case 2:
				gen++
				required = gen
				promises = nil
				r.remove(0)
			case 3:
				now += 86400 * 13
			case 4:
				now -= 86400 * 5
			case 5:
				file = gen
			case 6:
				if len(promises) > 0 {
					r.start()
					required = gen
					promises = nil
				}
			}
			if len(promises) > 0 && (now >= promises[0] || now < promises[0]-BatchWindow) || file == gen {
				required = gen
				promises = nil
			}
			x, err := (&stream{Key: make([]byte, 32), ID: ID{5}, Generation: file}).value("x")
			if err != nil {
				t.Fatal(err)
			}
			v.live[wire.VersionID{}] = &wire.SnapshotCandidate{Value: x}
			v.finishRotation(now)
			var due int64
			if len(promises) > 0 {
				due = promises[0]
			}
			if !r.valid() || r.Minimum != required || r.Generation != gen || r.Active != (file < required) || r.Due != due {
				t.Fatalf("file=%d want floor=%d gen=%d due=%d got=%+v", file, required, gen, due, r)
			}
		}
	})
}

func SeedPagesForTest(t *testing.T, ctx context.Context, c *Client, s Scope) error {
	t.Helper()
	return c.update(ctx, s, func(v *view) error {
		index := seedIndexForScope(t, 4200, v.scope)
		for k, x := range index.live {
			x.Author = c.id
			v.live[k], v.names[k.Artifact] = x, index.names[k.Artifact]
		}
		return nil
	})
}

func RosterForTest(t *testing.T, c *Client, s Scope) ID {
	t.Helper()
	v, err := c.readRoot(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	defer v.close()
	raw, err := readID(t.Context(), c.remote, accessPrefix, v.access)
	if err != nil {
		t.Fatal(err)
	}
	var a access
	if err = artifact.DecodeBounded(raw, &a, maxFrame); err != nil {
		t.Fatal(err)
	}
	b, err := artifact.EncodeBounded(a.Wraps, maxFrame)
	if err != nil {
		t.Fatal(err)
	}
	return hash(b)
}

func TestRotationSelectionBound(t *testing.T) {
	t.Parallel()
	v := seedIndex(t, 4200)
	defer v.close()
	v.snap.Rotation = rotation{Minimum: 5, Generation: 7, Due: BatchWindow + 1, Active: true}
	var all []rewriteTarget
	for k, x := range v.live {
		d, err := descriptor(x.Value)
		if err != nil {
			t.Fatal(err)
		}
		d.Generation = uint64(k.Commit[0] % 8)
		x.Value, err = d.value(x.Value.Metadata.Name)
		clear(d.Key)
		if err != nil {
			t.Fatal(err)
		}
		if d.Generation < 5 {
			all = append(all, rewriteTarget{k, d.Generation})
		}
	}
	slices.SortFunc(all, oldestFirst)
	for _, n := range []int{1, 2, 8, 256, 4096} {
		batch := v.rewrites(n)
		if cap(batch) > 2*n || !slices.Equal(batch, all[:min(n, len(all))]) {
			t.Fatal("selection changed priority or exceeded budget", n)
		}
	}
}
