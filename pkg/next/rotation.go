package next

import (
	"context"
	"math"
	"math/big"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// BatchWindow is the maximum delay before scheduling, in seconds on the
// owner's clock. It is neither a deletion guarantee nor a completion SLA.
const BatchWindow int64 = 30 * 86400

// Minimum is the non-deferrable floor. Future uploads always use Generation.
// A new ordinary departure cannot postpone earlier work or reset its clock.
type rotation struct {
	_          struct{} `cbor:",toarray"`
	Generation uint64
	Minimum    uint64
	Due        int64
	Active     bool
}

func (r *rotation) valid() bool {
	return r.Generation < math.MaxUint64 && r.Minimum <= r.Generation &&
		(!r.Active || r.Minimum > 0) && (r.Due == 0 && r.Minimum == r.Generation ||
		r.Due > BatchWindow && r.Minimum < r.Generation)
}

func (r *rotation) due(now int64) bool {
	return r.Due != 0 && (now >= r.Due || now < r.Due-BatchWindow)
}

func (r *rotation) start() {
	r.Minimum, r.Due, r.Active = r.Generation, 0, true
}

func (r *rotation) remove(now int64) {
	r.Generation++
	switch {
	case now <= 0 || now > math.MaxInt64-BatchWindow || r.due(now):
		r.start()
	case r.Due == 0:
		r.Due = now + BatchWindow
	}
}

// Protection counts immutable streamed file versions, including competing
// candidates. Exact byte totals are decimal strings for JSON consumers.
type Protection struct {
	Versions      int    `json:"versions"`
	Bytes         string `json:"bytes"`
	Active        int    `json:"active"`
	ActiveBytes   string `json:"activeBytes"`
	Deferred      int    `json:"deferred"`
	Retained      int    `json:"retained"`
	DeferredBytes string `json:"deferredBytes"`
	Due           int64  `json:"due"`
}

type protectionTally struct {
	p                             Protection
	total, active, deferred, size big.Int
}

// Called while listing files, to avoid decoding every descriptor twice.
func (t *protectionTally) add(d *stream, r *rotation) {
	t.p.Versions++
	t.total.Add(&t.total, t.size.SetUint64(d.Size))
	switch {
	case d.Generation < r.Minimum:
		t.p.Active++
		t.active.Add(&t.active, &t.size)
	case d.Generation < r.Generation:
		t.p.Deferred++
		t.deferred.Add(&t.deferred, &t.size)
	}
}

func (t *protectionTally) result(v *view) Protection {
	r := v.snap.Rotation
	p := t.p
	p.Due = r.Due
	if r.Due != 0 {
		for id, prior := range v.snap.History {
			x, _ := prior.value(v.scope, id)
			if older(x, r.Generation) {
				p.Retained++
			}
			wipe(x)
		}
	}
	p.Bytes, p.ActiveBytes, p.DeferredBytes = t.total.String(), t.active.String(), t.deferred.String()
	return p
}

func (v *view) finishRotation(now int64) {
	r := &v.snap.Rotation
	if r.due(now) {
		r.start()
	}
	if !r.Active && r.Due == 0 {
		return
	}
	// Preserve normal undo during the waiting window. Once the floor
	// rises, no superseded stream may survive below it in the snapshot.
	waiting := false
	for id, p := range v.snap.History {
		x, _ := p.value(v.scope, id)
		if older(x, r.Minimum) {
			v.evict(id, p)
		} else if older(x, r.Generation) {
			waiting = true
		}
		wipe(x)
	}
	r.Active = false
	for _, x := range v.live {
		d, _ := descriptor(x.Value)
		if d == nil {
			continue
		}
		clear(d.Key)
		if d.Generation < r.Minimum {
			r.Active = true
			return
		}
		waiting = waiting || d.Generation < r.Generation
		if waiting && r.Minimum == 0 {
			return
		}
	}
	if !waiting {
		r.Minimum, r.Due = r.Generation, 0
	}
}

func older(x *wire.ArtifactValue, generation uint64) bool {
	d, _ := descriptor(x)
	if d == nil {
		return false
	}
	clear(d.Key)
	return d.Generation < generation
}

func (v *view) confirmAnchor(expected ID) error {
	if expected == (ID{}) || expected != v.anchor {
		return ErrConflict
	}
	if v.pending != 0 || v.invalid != 0 {
		return ErrIncomplete
	}
	return nil
}

// Offboard is only for planned departures with storage access independently
// withdrawn. Previously disclosed keys still open unchanged old ciphertext.
// Use SetRole or EmergencyRemove for lost or potentially compromised devices.
func (c *Client) Offboard(ctx context.Context, s Scope, expected ID, id DeviceID, from Role) error {
	if !validRole(from) {
		return ErrDenied
	}
	return c.update(ctx, s, func(v *view) error {
		if err := v.confirmAnchor(expected); err != nil {
			return err
		}
		if m := v.members[id]; m == nil || m.Role != from {
			return ErrConflict
		}
		delete(v.members, id)
		v.rotate(false)
		v.closeAdmissions = true
		v.snap.Rotation.remove(c.clock.Now().Unix())
		return nil
	})
}

// StartRekey raises the floor now. The owner can then resume the same
// bounded work with Maintain or RekeyStep, even after a restart.
func (c *Client) StartRekey(ctx context.Context, s Scope, expected ID) error {
	return c.update(ctx, s, func(v *view) error {
		if err := v.confirmAnchor(expected); err != nil {
			return err
		}
		if v.snap.Rotation.Due == 0 {
			return ErrMissing
		}
		v.snap.Rotation.start()
		return nil
	})
}
