package app

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/config"
)

const ArtifactDescriptor = config.FileName

func ReadArtifactLocation(path string) (ArtifactLocation, error) {
	var loc ArtifactLocation
	f, err := os.Open(path)
	if err != nil {
		return loc, err
	}
	defer f.Close()
	const limit = 16 << 10
	r := &io.LimitedReader{R: f, N: limit + 1}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&loc); err != nil {
		return loc, err
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) || r.N == 0 {
		return loc, artifact.ErrInvalid
	}
	_, _, err = loc.addresses()
	return loc, err
}

func (a *App) ArtifactLocation() (loc ArtifactLocation, err error) {
	defer normalizeError(&err)
	return ReadArtifactLocation(filepath.Join(a.RepositoryDir, ArtifactDescriptor))
}

// Selection binds each action to the descriptor seen when opening the screen.
func (l ArtifactLocation) Selection() string {
	hash := sha512.New384()
	// The trailing fields have fixed widths after addresses validation.
	for _, part := range []string{l.Storage, l.Workspace, l.Scope, l.Genesis} {
		hash.Write([]byte(part))
	}
	sum := hash.Sum(nil)
	return hex.EncodeToString(sum)
}

type ArtifactPanel struct {
	Files      []ArtifactRow       `json:"files"`
	Outbox     int                 `json:"outbox"`
	Pending    int                 `json:"pending"`
	Recovery   []string            `json:"recovery"`
	Management *ArtifactManagement `json:"management,omitempty"`
	// HistoryNearLimit is set once the workspace has used ReceiptWarning
	// percent of the file updates a key change can carry.
	HistoryNearLimit bool `json:"historyNearLimit,omitempty"`
}

type ArtifactManagement struct {
	Control string `json:"control"`
	State   string `json:"state"`
}
type ArtifactRow struct {
	Candidates []ArtifactCandidateSummary `json:"candidates"`
	ID         string                     `json:"id"`
	Path       string                     `json:"path"`
	State      string                     `json:"state"`
	Versions   int                        `json:"versions"`
	Base       []string                   `json:"base,omitempty"`
	Mode       string                     `json:"mode,omitempty"`
}

func (a *App) ArtifactPanel(ctx context.Context, l ArtifactLocation) (result ArtifactPanel, err error) {
	defer normalizeError(&err)
	q, err := a.ArtifactQuery(ctx, l)
	if err != nil {
		return ArtifactPanel{}, err
	}
	result = ArtifactPanel{
		Outbox: len(q.Outbox), Pending: len(q.Pending), Recovery: q.Recovery,
		Files: []ArtifactRow{}, Management: q.management, HistoryNearLimit: q.History.Warning,
	}
	rows := map[string]int{}
	for i := range q.Files {
		f := &q.Files[i]
		id := hex.EncodeToString(f.ID[:])
		rows[id] = len(result.Files)
		row := ArtifactRow{ID: id, Path: f.Path, State: f.State, Mode: f.Metadata.Mode, Candidates: []ArtifactCandidateSummary{}}
		for _, commit := range f.Base {
			row.Base = append(row.Base, hex.EncodeToString(commit[:]))
		}
		result.Files = append(result.Files, row)
	}
	for _, v := range q.Artifacts {
		idx, ok := rows[v.ID]
		if !ok {
			idx = len(result.Files)
			result.Files = append(result.Files, ArtifactRow{ID: v.ID, State: "remote"})
		}
		row := &result.Files[idx]
		row.Candidates = v.Candidates
		for _, candidate := range v.Candidates {
			if candidate.Metadata != nil {
				if !ok && row.Versions == 0 {
					row.Path = candidate.Metadata.Name
				}
				if !ok && row.Path != candidate.Metadata.Name {
					row.Path = ""
				}
				row.Versions++
			}
		}
		if !ok && row.Versions == 0 {
			result.Files = result.Files[:idx]
		}
	}
	return result, nil
}
func (a *App) TrackArtifactPath(ctx context.Context, l ArtifactLocation, path string) (err error) {
	defer normalizeError(&err)
	_, err = a.ArtifactTrack(ctx, l, path, artifact.Metadata{})
	return err
}

func (a *App) RecoverArtifactCommit(ctx context.Context, l ArtifactLocation, commit string) (err error) {
	defer normalizeError(&err)
	var id artifact.Digest
	raw, err := hex.DecodeString(commit)
	if err != nil || len(raw) != len(id) {
		return artifact.ErrInvalid
	}
	copy(id[:], raw)
	_, err = a.ArtifactRecover(ctx, l, id)
	return err
}
