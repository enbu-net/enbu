package app

import (
	"context"
	"encoding/hex"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
)

// ArtifactHistoryList is a metadata-only view, not an export guarantee.
type ArtifactHistoryList struct {
	ID       string                   `json:"id"`
	Versions []ArtifactHistoryVersion `json:"versions"`
	Pending  int                      `json:"pending"`
}

// ArtifactHistoryVersion identifies an accepted edit. Export is "current"
// for normal export, "history" for --history, and absent for a deletion.
type ArtifactHistoryVersion struct {
	Commit  string `json:"commit"`
	Name    string `json:"name,omitempty"`
	Export  string `json:"export,omitempty"`
	Current bool   `json:"current"`
	Deleted bool   `json:"deleted"`
}

func (a *App) ArtifactHistory(ctx context.Context, where ArtifactLocation, id artifact.ID) (result ArtifactHistoryList, err error) {
	defer normalizeError(&err)
	// History must check retained originals on the backend; cached preview
	// bytes can survive pruning.
	s, err := a.openArtifactSessionMode(ctx, where, true, true)
	if err != nil {
		return ArtifactHistoryList{}, err
	}
	defer s.close()
	device, err := repository.DeviceAddress(s.device.Signer.Public())
	if err != nil {
		return ArtifactHistoryList{}, err
	}
	entries, err := s.History(ctx, id, device, s.device.Identity)
	if err != nil {
		return ArtifactHistoryList{}, err
	}
	out := ArtifactHistoryList{
		ID: hex.EncodeToString(id[:]), Versions: make([]ArtifactHistoryVersion, 0, len(entries)), Pending: len(s.pending),
	}
	for i := range entries {
		e := &entries[i]
		row := ArtifactHistoryVersion{
			Commit: hex.EncodeToString(e.Commit[:]), Name: e.Name, Current: e.Current, Deleted: e.Deleted,
		}
		switch {
		case e.Deleted:
		case e.Current:
			row.Export = "current"
		default:
			row.Export = "history"
		}
		out.Versions = append(out.Versions, row)
	}
	return out, nil
}

// ArtifactHistoryForSelection validates a screen's canonical Artifact ID.
func (a *App) ArtifactHistoryForSelection(ctx context.Context, where ArtifactLocation, item string) (result ArtifactHistoryList, err error) {
	defer normalizeError(&err)
	var id artifact.ID
	if err := parseArtifactSelection(item, id[:]); err != nil {
		return ArtifactHistoryList{}, err
	}
	return a.ArtifactHistory(ctx, where, id)
}
