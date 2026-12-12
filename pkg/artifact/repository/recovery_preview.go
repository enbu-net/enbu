package repository

import (
	"context"
	"errors"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// RecoveryEdit summarizes one verified edit without exposing its bytes.
// A conflict means that a concurrent candidate would survive publication.
type RecoveryEdit struct {
	ID          artifact.ID
	Name        string
	Deleted     bool
	Size        uint64
	Conflict    bool
	MissingBase bool
}

// PreviewRecovery checks all material of the selected Commit without
// re-encrypting, staging or publishing it. Ordinary listings use InspectRecovery.
func (w *Workspace) PreviewRecovery(ctx context.Context, from storage.Store, device artifact.Digest, identity agefile.Identity, id artifact.Digest) ([]RecoveryEdit, error) {
	_, changes, err := w.verifiedRecovery(ctx, from, device, identity, id)
	if err != nil {
		return nil, err
	}
	edits := make([]RecoveryEdit, len(changes.Edits))
	for i := range changes.Edits {
		e := &changes.Edits[i]
		item := &edits[i]
		item.ID = e.Artifact
		item.Deleted = e.Value == nil
		if e.Value != nil {
			item.Name = e.Value.Metadata.Name
			item.Size = e.Value.Material.Identity().Size
		}
		if err := w.resolveRecoveryParents(e); err != nil {
			if !errors.Is(err, artifact.ErrDependency) {
				return nil, err
			}
			item.MissingBase = true
			continue
		}
		if item.Deleted {
			item.Name = w.deletedName(e.Observed)
		}
		for _, head := range w.register.Heads(e.Artifact) {
			if !slices.Contains(e.Observed, head) {
				item.Conflict = true
				break
			}
		}
	}
	return edits, nil
}

// A deletion has no name of its own. Show an inherited name only if the
// retained observations identify one unambiguously.
func (w *Workspace) deletedName(observed []artifact.Version) string {
	var name string
	for _, parent := range observed {
		value := w.values[parent]
		if value == nil || name != "" && name != value.Metadata.Name {
			return ""
		}
		name = value.Metadata.Name
	}
	return name
}
