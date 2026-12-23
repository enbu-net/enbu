package repository

import (
	"context"
	"errors"
	"sync"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// HistoryEntry describes verified metadata, not the availability of material.
// Current is true for every live candidate, including concurrent tombstones.
type HistoryEntry struct {
	Commit  artifact.Digest
	Name    string
	Current bool
	Deleted bool
}

// History enumerates one Artifact's accepted versions, successors first. It
// returns only entries readable in the active view or through an earlier
// epoch that this device can open. It does not load the material's blob tree.
func (w *Workspace) History(ctx context.Context, id artifact.ID, device artifact.Digest, identity agefile.Identity) ([]HistoryEntry, error) {
	return w.history(ctx, id, device, identity, storage.PrefersParallelReads(w.repo.Store))
}

func (w *Workspace) history(ctx context.Context, id artifact.ID, device artifact.Digest, identity agefile.Identity, parallel bool) ([]HistoryEntry, error) {
	if !w.controls.canRead(w.epoch.Scope, device) {
		return nil, artifact.ErrAuthority
	}
	lookup := historyLookup{workspace: w, device: device, identity: identity, epochs: make(map[artifact.Digest]*Epoch)}
	versions, err := w.register.Versions(id)
	if err != nil {
		return nil, err
	}
	out := []HistoryEntry{}
	width := 1
	if parallel {
		width = 2
	}
	for start := 0; start < len(versions); start += width {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch := versions[start:min(start+width, len(versions))]
		reads := lookup.headers(ctx, batch)
		payloads := lookup.payloads(ctx, batch, reads)
		for i, v := range batch {
			row, err := lookup.row(ctx, v, payloads[i])
			if archivedHistoryUnavailable(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out = append(out, row)
		}
	}
	return out, nil
}

type historyLookup struct {
	workspace *Workspace
	device    artifact.Digest
	identity  agefile.Identity
	epochs    map[artifact.Digest]*Epoch
}

// Read only the signed headers of two already accepted archived versions.
// Verification, epoch opening and metadata decryption stay on the caller's
// serial path. Live candidates do not need a request.
type historyRead struct {
	wire []byte
	err  error
}

func (l *historyLookup) headers(ctx context.Context, versions []artifact.Version) [2]historyRead {
	var reads [2]historyRead
	w := l.workspace
	read := func(i int) {
		reads[i].wire, reads[i].err = w.repo.Store.FetchHead(ctx, storage.ArtifactCommit, address(versions[i].Commit))
	}
	if len(versions) == 2 && !w.register.Live(versions[0]) && !w.register.Live(versions[1]) {
		var wg sync.WaitGroup
		for i := range versions {
			wg.Go(func() { read(i) })
		}
		wg.Wait()
		return reads
	}
	for i, v := range versions {
		if !w.register.Live(v) {
			read(i)
		}
	}
	return reads
}

// Prepared entries carry checked headers; ciphertext is prefetched only
// for two archived versions whose common epoch the device can open.
type historyPayload struct {
	epoch  *Epoch
	header *Commit
	read   historyRead
}

func (l *historyLookup) payloads(ctx context.Context, versions []artifact.Version, headers [2]historyRead) [2]historyPayload {
	var payloads [2]historyPayload
	w := l.workspace
	for i, v := range versions {
		if w.register.Live(v) {
			continue
		}
		if headers[i].err != nil {
			payloads[i].read.err = headers[i].err
			continue
		}
		payloads[i].header, payloads[i].read.err = verifyCommit(headers[i].wire, v.Commit, w.epoch.Workspace, w.epoch.Scope, w.controls.commitWriter)
	}
	first, second := payloads[0].header, payloads[1].header
	if ctx.Err() != nil || payloads[0].read.err != nil || payloads[1].read.err != nil || first == nil || second == nil || first.Keys != second.Keys {
		return payloads
	}
	// Different epochs stay serial: an earlier failing payload must not
	// cause an extra identity operation for a later, distinct epoch.
	epoch, err := l.epochFor(ctx, first)
	if err != nil {
		// Both verified headers name this same epoch. An unavailable
		// epoch omits both rows; a fatal error still aborts at the first.
		payloads[0].read.err = err
		payloads[1].read.err = err
		return payloads
	}
	var wg sync.WaitGroup
	for i := range payloads {
		wg.Go(func() {
			p := &payloads[i]
			p.epoch = epoch
			p.read.wire, p.read.err = w.repo.Store.FetchHead(ctx, storage.ArtifactChanges, address(p.header.Payload))
		})
	}
	wg.Wait()
	return payloads
}

func (l *historyLookup) row(ctx context.Context, v artifact.Version, payload historyPayload) (HistoryEntry, error) {
	if err := ctx.Err(); err != nil {
		return HistoryEntry{}, err
	}
	w := l.workspace
	current := w.register.Live(v)
	value := w.values[v]
	// Only current candidates can be exported from the checkpoint.
	// A superseded checkpoint value cannot substitute for its original.
	if !current {
		var err error
		value, err = l.load(ctx, v, payload)
		if err != nil {
			return HistoryEntry{}, err
		}
	}
	row := HistoryEntry{Commit: v.Commit, Current: current, Deleted: value == nil}
	if value != nil {
		row.Name = value.Metadata.Name
	}
	return row, nil
}

// Open each authorized historical epoch at most once per listing.
func (l *historyLookup) epochFor(ctx context.Context, header *Commit) (*Epoch, error) {
	w := l.workspace
	epoch, known := l.epochs[header.Keys]
	if !known {
		var err error
		epoch, err = w.historicalEpoch(ctx, l.device, header.Keys, l.identity)
		if err != nil && !archivedHistoryUnavailable(err) {
			return nil, err
		}
		l.epochs[header.Keys] = epoch
	}
	if epoch == nil {
		return nil, artifact.ErrAuthority
	}
	if epoch.Identity == nil || header.Workspace != epoch.Workspace || header.Scope != epoch.Scope || header.Keys != epoch.Keys {
		return nil, artifact.ErrInvalid
	}
	return epoch, nil
}

// A receipt alone does not establish that the historical bytes still exist
// or that the active device may access them. Use the same authority and
// metadata checks as historical export before exposing a row.
func (l *historyLookup) load(ctx context.Context, v artifact.Version, p historyPayload) (*artifact.Artifact, error) {
	if p.read.err != nil {
		return nil, p.read.err
	}
	if p.header == nil {
		return nil, artifact.ErrInvalid
	}
	changes, err := l.readPayload(ctx, p)
	if err != nil {
		return nil, err
	}
	for i := range changes.Edits {
		e := &changes.Edits[i]
		if e.Artifact == v.Artifact {
			return e.Value, nil
		}
	}
	return nil, artifact.ErrInvalid
}

func (l *historyLookup) readPayload(ctx context.Context, p historyPayload) (*artifact.Changes, error) {
	if p.epoch != nil {
		return p.decode()
	}
	epoch, err := l.epochFor(ctx, p.header)
	if err != nil {
		return nil, err
	}
	return epoch.readChanges(ctx, l.workspace.repo.Store, p.header, verification{metadataOnly: true})
}

func (p historyPayload) decode() (*artifact.Changes, error) {
	var changes artifact.Changes
	if err := p.epoch.openWire(storage.ArtifactChanges, p.header.Payload, p.read.wire, &changes); err != nil {
		return nil, err
	}
	if err := changes.Validate(); err != nil {
		return nil, err
	}
	return &changes, nil
}

func archivedHistoryUnavailable(err error) bool {
	return errors.Is(err, artifact.ErrAuthority) || errors.Is(err, storage.ErrNotFound)
}
