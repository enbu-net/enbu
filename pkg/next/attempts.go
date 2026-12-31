package next

import (
	"context"
	"errors"
	"slices"
)

// Reading a slot as absent does not cancel a request already sent to
// storage. Remember our signed controls until another control takes their
// slot, so a late arrival is neither a fork nor an unknown publication.
const (
	maxAttempts   = 256
	maxCompleting = 8192
)

type attempt struct {
	_          struct{} `cbor:",toarray"`
	Number     uint64
	Control    ID
	Completing []ID
}

// withdraw turns the unconfirmed proposal into a remembered attempt. The
// limits only drop evidence that saves work. Deletion of replaced streams
// waits for every attempt and always rereads the current snapshot.
func (st *journal) withdraw(number uint64) {
	a := attempt{Number: number, Control: hash(st.Proposal), Completing: st.Completing}
	total := len(a.Completing)
	for _, old := range st.Attempts {
		total += len(old.Completing)
	}
	if total > maxCompleting {
		a.Completing = nil
	}
	st.Attempts = append(slices.Clone(st.Attempts), a)
	if extra := len(st.Attempts) - maxAttempts; extra > 0 {
		st.Attempts = slices.Delete(st.Attempts, 0, extra)
	}
	st.Proposal, st.Completing = nil, nil
}

// land settles attempts against a control on the verified chain. A signed
// boundary also lists every control of the slots it replaced.
func (st *journal) land(h *control, raw []byte) {
	if len(st.Attempts) == 0 {
		return
	}
	id := hash(raw)
	var kept []attempt
	for _, a := range st.Attempts {
		switch {
		case a.Control == id || slices.Contains(h.Batch, a.Control):
			st.Completing = append(slices.Clone(st.Completing), a.Completing...)
		case a.Number > h.Number:
			kept = append(kept, a)
		}
	}
	st.Attempts = kept
}

func (st *journal) attempted(raw []byte) bool {
	id := hash(raw)
	return slices.ContainsFunc(st.Attempts, func(a attempt) bool { return a.Control == id })
}

// A re-encrypted stream may be named by a control we tried to publish.
type usage byte

const (
	unusedStream usage = iota
	liveStream
	unknownStream
)

// usage never treats a missing answer as permission to delete. The guards
// map holds one verified answer per environment for a single sweep.
func (c *Client) usage(ctx context.Context, d *discard, guards map[Scope]map[string]bool) (usage, error) {
	if len(c.state.Attempts) != 0 || c.state.Proposal != nil {
		return unknownStream, nil
	}
	keep, ok := guards[d.Scope]
	if !ok {
		var err error
		keep, err = c.protected(ctx, d.Scope)
		if errors.Is(err, ErrFork) || ctx.Err() != nil {
			return unknownStream, errors.Join(err, ctx.Err())
		}
		if err != nil {
			keep = nil
		}
		guards[d.Scope] = keep
	}
	switch {
	case keep == nil:
		return unknownStream, nil
	case keep[prefix(d.Scope, d.Stream)]:
		return liveStream, nil
	default:
		return unusedStream, nil
	}
}
