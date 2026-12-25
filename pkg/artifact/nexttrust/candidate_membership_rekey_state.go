package nexttrust

import (
	"crypto/sha512"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const candidateMembershipRekeyLimit = 4096

type candidatePendingRekey struct {
	version nextwire.VersionID
	chunks  []nextwire.ObjectID
}

// This private live receipt tracks only exact ciphertext identities and
// one-way commitments to high-entropy random material DEKs. No raw key,
// plaintext, content hash, or key commitment is written to the pin/outbox.
type candidateMembershipRekeyState struct {
	total      int
	remaining  []candidatePendingRekey
	usedKeys   map[[48]byte]bool
	usedChunks map[nextwire.ObjectID]bool
}
type CandidateMembershipRekeyProgress struct{ Total, Remaining int }

func (s *candidateMembershipRekeyState) pending() bool { return s != nil && len(s.remaining) > 0 }
func (s *candidateMembershipRekeyState) valid() bool {
	if s == nil {
		return true
	}
	if s.total < 0 || s.total > candidateMembershipRekeyLimit || len(s.remaining) > s.total || len(s.usedKeys) > 2*s.total || len(s.usedChunks) > 2*candidateMembershipRekeyLimit {
		return false
	}
	count := 0
	for i, p := range s.remaining {
		if p.version == (nextwire.VersionID{}) || len(p.chunks) == 0 || len(p.chunks) > candidateMembershipRekeyLimit-count {
			return false
		}
		if i > 0 && replayCompareVersion(s.remaining[i-1].version, p.version) >= 0 {
			return false
		}
		count += len(p.chunks)
		for _, id := range p.chunks {
			if !s.usedChunks[id] {
				return false
			}
		}
	}
	return true
}
func (s *candidateMembershipRekeyState) clone() *candidateMembershipRekeyState {
	if s == nil {
		return nil
	}
	out := &candidateMembershipRekeyState{total: s.total, remaining: make([]candidatePendingRekey, len(s.remaining)), usedKeys: maps.Clone(s.usedKeys), usedChunks: maps.Clone(s.usedChunks)}
	for i, p := range s.remaining {
		out.remaining[i] = candidatePendingRekey{version: p.version, chunks: slices.Clone(p.chunks)}
	}
	return out
}
func candidateInitialMembershipRekey(s *candidateAuthenticatedSnapshot) (*candidateMembershipRekeyState, error) {
	out := &candidateMembershipRekeyState{usedKeys: make(map[[48]byte]bool), usedChunks: make(map[nextwire.ObjectID]bool)}
	remaining := candidateMembershipRekeyLimit
	for i := range s.candidates {
		v := &s.candidates[i]
		if v.Previous != nil {
			return nil, ErrHandoverUnsupported
		}
		if v.Value == nil || v.Value.Material.Blob == nil {
			continue
		}
		blob := v.Value.Material.Blob
		if len(blob.DEK) != 32 || len(blob.Chunks) == 0 || len(blob.Chunks) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(blob.Chunks)
		out.remaining = append(out.remaining, candidatePendingRekey{version: v.Version, chunks: slices.Clone(blob.Chunks)})
		out.usedKeys[sha512.Sum384(blob.DEK)] = true
		for _, id := range blob.Chunks {
			out.usedChunks[id] = true
		}
	}
	out.total = len(out.remaining)
	if !out.valid() {
		return nil, ErrCandidateMembershipTransition
	}
	return out, nil
}
func (s *candidateMembershipRekeyState) checkSnapshot(snap *candidateAuthenticatedSnapshot) error {
	if s == nil {
		return nil
	}
	if !s.valid() {
		return artifact.ErrInvalid
	}
	for _, p := range s.remaining {
		v := candidateFindVersion(snap.candidates, p.version)
		if v == nil || v.Value == nil || v.Value.Material.Blob == nil || !slices.Equal(p.chunks, v.Value.Material.Blob.Chunks) || !s.usedKeys[sha512.Sum384(v.Value.Material.Blob.DEK)] {
			return ErrCandidateMembershipTransition
		}
	}
	return nil
}
func (s *candidateMembershipRekeyState) selectVersions(ids []nextwire.VersionID) error {
	if !s.pending() || len(ids) == 0 || len(ids) > len(s.remaining) {
		return ErrHandoverUnsupported
	}
	selected := make(map[nextwire.VersionID]bool, len(ids))
	for _, id := range ids {
		if selected[id] {
			return artifact.ErrInvalid
		}
		selected[id] = true
		i, ok := slices.BinarySearchFunc(s.remaining, id, func(p candidatePendingRekey, v nextwire.VersionID) int { return replayCompareVersion(p.version, v) })
		if !ok || i >= len(s.remaining) {
			return ErrCandidateMembershipTransition
		}
	}
	return nil
}
func (s *candidateMembershipRekeyState) replace(id nextwire.VersionID, old, next *nextwire.BlobMaterial) error {
	if !candidateRekeyRepresentation(old, next) {
		return ErrCandidateMembershipTransition
	}
	i, ok := slices.BinarySearchFunc(s.remaining, id, func(p candidatePendingRekey, v nextwire.VersionID) int { return replayCompareVersion(p.version, v) })
	if !ok || !slices.Equal(s.remaining[i].chunks, old.Chunks) {
		return ErrCandidateMembershipTransition
	}
	key := sha512.Sum384(next.DEK)
	if s.usedKeys[key] {
		return ErrCandidateMembershipTransition
	}
	for _, chunk := range next.Chunks {
		if s.usedChunks[chunk] {
			return ErrCandidateMembershipTransition
		}
	}
	s.usedKeys[key] = true
	for _, chunk := range next.Chunks {
		s.usedChunks[chunk] = true
	}
	s.remaining = slices.Delete(s.remaining, i, i+1)
	if !s.valid() {
		return nextwire.ErrPayloadBudget
	}
	return nil
}
