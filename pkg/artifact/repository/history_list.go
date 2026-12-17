package repository

import (
	"context"
	"errors"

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
	if !w.controls.canRead(w.epoch.Scope, device) {
		return nil, artifact.ErrAuthority
	}
	lookup := historyLookup{workspace: w, device: device, identity: identity, epochs: make(map[artifact.Digest]*Epoch)}
	versions, err := w.register.Versions(id)
	if err != nil {
		return nil, err
	}
	out := []HistoryEntry{}
	for _, v := range versions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		current := w.register.Live(v)
		value := w.values[v]
		// Only current candidates can be exported from the checkpoint.
		// A superseded checkpoint value cannot substitute for its original.
		if !current {
			var err error
			value, err = lookup.load(ctx, v)
			if archivedHistoryUnavailable(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		row := HistoryEntry{Commit: v.Commit, Current: current, Deleted: value == nil}
		if value != nil {
			row.Name = value.Metadata.Name
		}
		out = append(out, row)
	}
	return out, nil
}

type historyLookup struct {
	workspace *Workspace
	device    artifact.Digest
	identity  agefile.Identity
	epochs    map[artifact.Digest]*Epoch
}

// A receipt alone does not establish that the historical bytes still exist
// or that the active device may access them. Use the same authority and
// metadata checks as historical export before exposing a row.
func (l *historyLookup) load(ctx context.Context, v artifact.Version) (*artifact.Artifact, error) {
	w := l.workspace
	_, header, err := w.verifiedHeader(ctx, w.repo.Store, v.Commit)
	if err != nil {
		return nil, err
	}
	epoch, known := l.epochs[header.Keys]
	if !known {
		epoch, err = w.historicalEpoch(ctx, l.device, header.Keys, l.identity)
		if err != nil && !archivedHistoryUnavailable(err) {
			return nil, err
		}
		l.epochs[header.Keys] = epoch
	}
	if epoch == nil {
		return nil, artifact.ErrAuthority
	}
	changes, err := epoch.readChanges(ctx, w.repo.Store, header, verification{metadataOnly: true})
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

func archivedHistoryUnavailable(err error) bool {
	return errors.Is(err, artifact.ErrAuthority) || errors.Is(err, storage.ErrNotFound)
}
