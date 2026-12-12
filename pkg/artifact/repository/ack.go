package repository

import "github.com/enbu-net/enbu/pkg/artifact"

// ConfirmedDeletion distinguishes an accepted tombstone from a version
// whose material is missing or was retired by a checkpoint.
func (w *Workspace) ConfirmedDeletion(v artifact.Version) bool {
	value, present := w.values[v]
	return !w.preview && present && value == nil && w.register.Known(v)
}

func (w *Workspace) Proofs() []artifact.Proof         { return w.register.Proofs() }
func (w *Workspace) Imported(id artifact.Digest) bool { return w.register.Imported(id) }
func (w *Workspace) ImportedCommit(id artifact.Digest) (artifact.Digest, bool) {
	return w.register.ImportedCommit(id)
}
func (w *Workspace) AcceptedCommit(id artifact.Digest) bool { return w.register.Applied(id) }
