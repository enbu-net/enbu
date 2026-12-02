package wsp

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/storage"
	digest "github.com/opencontainers/go-digest"
)

// loadStates is LoadStates on the revisions revs storage listed.
func loadStates(ctx context.Context, store storage.Store, view *ControlView, workspace, resource, scope string, revs, also []digest.Digest) (*StateView, error) {
	l := stateLoader{
		view: view, workspace: workspace, resource: resource, tried: map[digest.Digest]bool{},
		sv: &StateView{Graph: NewGraph(), States: map[digest.Digest]*VerifiedState{}},
	}
	// also names revisions the caller knows exist, such as one it just published
	// that a stale listing may not show yet.
	l.queue = append(append([]digest.Digest(nil), revs...), also...)
	l.listed = make(map[digest.Digest]bool, len(revs))
	for _, d := range revs {
		l.listed[d] = true
	}
	for len(l.queue) > 0 {
		batch, err := l.next()
		if err != nil {
			return nil, err
		}
		batch = l.reuse(batch)
		fetched, err := prefetchHeads(ctx, store, scope, batch)
		if err != nil {
			return nil, err
		}
		for _, rev := range batch {
			if err := l.accept(rev, fetched[rev]); err != nil {
				return nil, err
			}
		}
	}
	for _, d := range l.sv.Graph.Heads() {
		l.sv.Heads = append(l.sv.Heads, l.sv.States[d])
	}
	return l.sv, nil
}

// stateLoader walks a resource's revisions from the listed ones to their
// ancestors, a batch of head fetches at a time.
type stateLoader struct {
	view                *ControlView
	workspace, resource string
	sv                  *StateView
	queue               []digest.Digest
	tried               map[digest.Digest]bool
	listed              map[digest.Digest]bool // what storage lists now
	totalBytes          int
}

// next takes the next batch of revisions not tried yet off the queue.
func (l *stateLoader) next() ([]digest.Digest, error) {
	batch := make([]digest.Digest, 0, headFetches)
	for len(l.queue) > 0 && len(batch) < headFetches {
		rev := l.queue[0]
		l.queue = l.queue[1:]
		if l.tried[rev] {
			continue
		}
		l.tried[rev] = true
		if len(l.tried) > l.view.limits.revisions() {
			return nil, invalid("resource has too many revisions")
		}
		batch = append(batch, rev)
	}
	return batch, nil
}

// accept verifies one fetched head and queues its parents. A head storage
// lost or damaged, or one that does not verify, is skipped.
func (l *stateLoader) accept(rev digest.Digest, f fetchedHead) error {
	if errors.Is(f.err, storage.ErrNotFound) || errors.Is(f.err, storage.ErrCorrupt) {
		l.sv.Unavailable = append(l.sv.Unavailable, rev)
		l.sv.Skipped++
		return nil
	}
	if len(f.head) > l.view.limits.stateBytes()-l.totalBytes {
		return invalid("resource metadata exceeds the read budget")
	}
	l.totalBytes += len(f.head)
	st, err := VerifyRevision(l.view, l.workspace, l.resource, rev, f.head)
	if err != nil {
		l.sv.Skipped++
		return nil //nolint:nilerr // a revision that does not verify carries no authority.
	}
	if l.view.memo != nil {
		l.view.memo.putRevision(st, len(f.head))
	}
	l.add(st)
	return nil
}

func (l *stateLoader) add(st *VerifiedState) {
	l.sv.States[st.Digest] = st
	l.sv.Graph.Add(st.Digest, st.Parents)
	l.queue = append(l.queue, st.Parents...)
}

// reuse takes the revisions of batch this device verified before and storage
// still lists out of it: a revision is named by the digest of its content, so
// it verifies the same way again while the view holds the Control it names.
// One storage no longer lists is fetched, so a deleted revision reads as
// missing. It returns the rest.
func (l *stateLoader) reuse(batch []digest.Digest) []digest.Digest {
	if l.view.memo == nil {
		return batch
	}
	rest := batch[:0:0]
	for _, rev := range batch {
		st, size, ok := l.view.memo.revision(rev)
		if !ok || !l.listed[rev] || st.Workspace != l.workspace || st.Resource != l.resource || size > l.view.limits.stateBytes()-l.totalBytes {
			rest = append(rest, rev)
			continue
		}
		if _, known := l.view.Get(st.Control); !known {
			rest = append(rest, rev)
			continue
		}
		l.totalBytes += size
		l.add(st)
	}
	return rest
}
