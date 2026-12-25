package nexttrust

import (
	"context"
	"crypto/sha512"
	"errors"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type CandidateFixtureMaterialMode uint8

const (
	CandidateMaterialFull CandidateFixtureMaterialMode = iota + 1
	CandidateMaterialRange
)

type CandidateFixtureMaterialSource uint8

const (
	CandidateMaterialReplayRoot CandidateFixtureMaterialSource = iota
	CandidateMaterialSuccessorRoot
)

type CandidateFixtureMaterialRequest struct {
	Version        nextwire.VersionID
	Mode           CandidateFixtureMaterialMode
	Source         CandidateFixtureMaterialSource
	Offset, Length uint64 // range only; both zero for full
}
type CandidateFixtureMaterialBudget struct {
	MaxRequests                int
	MaxChunks, MaxFetchedBytes uint64
	MaxPackBytes               int
}

// Digest is SHA-384 of exactly VerifiedBytes. Full mode also checks the
// blob's declared full plaintext digest; a range never claims that.
type CandidateFixtureMaterialObservation struct {
	Version                                         nextwire.VersionID
	Source                                          CandidateFixtureMaterialSource
	Mode                                            CandidateFixtureMaterialMode
	VerifiedBytes, FetchedChunks, FetchedChunkBytes uint64
	Digest                                          artifact.Digest
}

var ErrCandidateMaterialUnavailable = errors.New("candidate fixture selected live material unavailable")
var ErrCandidateMaterialDigest = errors.New("candidate fixture full material SHA384 mismatch")

type candidateMaterialContext struct {
	reader  candidateObjectReader
	input   *CandidateFixtureInput
	base    *candidateAuthenticatedSnapshot
	core    *replayCoreResult
	records []*replayRecord
	cut     *AnchorProof
	budget  CandidateFixtureMaterialBudget
}
type candidateMaterialSource struct {
	value   *nextwire.ArtifactValue
	anchor  *AnchorProof
	locator *CandidateFixtureLocator
}

func (c *candidateMaterialContext) read(ctx context.Context) ([]CandidateFixtureMaterialObservation, error) {
	if len(c.input.MaterialReads) > c.budget.MaxRequests {
		return nil, nextwire.ErrPayloadBudget
	}
	sources := make(map[nextwire.StatementID]int, len(c.records))
	for i, r := range c.records {
		if _, ok := sources[r.ref.Statement]; !ok {
			sources[r.ref.Statement] = i
		}
	}
	out := make([]CandidateFixtureMaterialObservation, 0, len(c.input.MaterialReads))
	for i := range c.input.MaterialReads {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req := &c.input.MaterialReads[i]
		src, err := c.selectSource(req, sources)
		if err != nil {
			return nil, err
		}
		got, err := c.readSelected(ctx, req, src)
		if err != nil {
			return nil, err
		}
		out = append(out, *got)
	}
	return out, nil
}
func candidateFindVersion(candidates []nextwire.SnapshotCandidate, v nextwire.VersionID) *nextwire.SnapshotCandidate {
	i := sort.Search(len(candidates), func(i int) bool { return replayCompareVersion(candidates[i].Version, v) >= 0 })
	if i < len(candidates) && candidates[i].Version == v {
		return &candidates[i]
	}
	return nil
}
func (c *candidateMaterialContext) selectSource(req *CandidateFixtureMaterialRequest, byStatement map[nextwire.StatementID]int) (*candidateMaterialSource, error) {
	selected := candidateFindVersion(c.core.live, req.Version)
	if selected == nil || selected.Value == nil {
		return nil, ErrCandidateMaterialUnavailable
	}
	if req.Source == CandidateMaterialSuccessorRoot {
		if c.cut == nil || c.input.Cut == nil {
			return nil, ErrCandidateMaterialUnavailable
		}
		return &candidateMaterialSource{value: selected.Value, anchor: c.cut, locator: &c.input.Cut.Snapshot}, nil
	}
	if req.Source != CandidateMaterialReplayRoot {
		return nil, artifact.ErrInvalid
	}
	if candidateFindVersion(c.base.candidates, req.Version) != nil {
		return &candidateMaterialSource{value: selected.Value, anchor: c.core.anchor, locator: &c.input.Snapshot}, nil
	}
	i, ok := byStatement[req.Version.Commit]
	if !ok {
		return nil, ErrCandidateMaterialUnavailable
	}
	loc := &c.input.Commits[i]
	if c.records[i].ref != loc.Owner {
		return nil, ErrReference
	}
	// The first checked representation is the one used by the pure replay.
	// Never search another duplicate representation or unrelated root.
	return &candidateMaterialSource{value: selected.Value, anchor: c.core.anchor, locator: loc}, nil
}
func candidateMaterialRange(req *CandidateFixtureMaterialRequest, size uint64) (offset, length uint64, err error) {
	switch req.Mode {
	case CandidateMaterialFull:
		if req.Offset == 0 && req.Length == 0 {
			return 0, size, nil
		}
	case CandidateMaterialRange:
		if req.Length > 0 && req.Offset < size && req.Length <= size-req.Offset {
			return req.Offset, req.Length, nil
		}
	}
	return 0, 0, artifact.ErrInvalid
}
func (c *candidateMaterialContext) readSelected(ctx context.Context, req *CandidateFixtureMaterialRequest, src *candidateMaterialSource) (*CandidateFixtureMaterialObservation, error) {
	mat := &src.value.Material
	out := &CandidateFixtureMaterialObservation{Mode: req.Mode, Source: req.Source, Version: req.Version}
	if mat.Blob == nil {
		offset, length, err := candidateMaterialRange(req, uint64(len(mat.Inline)))
		if err != nil {
			return nil, err
		}
		out.Digest = artifact.Digest(sha512.Sum384(mat.Inline[offset : offset+length]))
		out.VerifiedBytes = length
		return out, nil
	}
	return c.readBlob(ctx, req, src, out)
}
