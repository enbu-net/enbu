//go:build enbu_next_candidate

package app

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// NextCandidateWorkspace is an explicitly constructed experimental app
// port. It never changes App, the existing descriptor, or default CLI/GUI
// selection. The runtime supplies an already verified isolated session;
// no UI request contains a transport locator, key, or trusted pin.
type NextCandidateWorkspace struct {
	session *nextissuancelocal.ScaleStatusSession
}

type NextCandidateStatus struct {
	Sequence        uint64 `json:"sequence"`
	LocalGeneration uint64 `json:"local_generation"`
	KeyGeneration   uint64 `json:"key_generation"`
	LiveVersions    int    `json:"live_versions"`
	Tombstones      int    `json:"tombstones"`
	HistoryPages    int    `json:"history_pages"`
	RekeyPending    bool   `json:"rekey_pending"`
}

func NewNextCandidateWorkspace(session *nextissuancelocal.ScaleStatusSession) (*NextCandidateWorkspace, error) {
	if session == nil {
		return nil, apperr.New(apperr.CodeInvalidArgument, "candidate workspace session required", nil)
	}
	return &NextCandidateWorkspace{session: session}, nil
}
func (w *NextCandidateWorkspace) Status(ctx context.Context) (NextCandidateStatus, error) {
	if w == nil || w.session == nil {
		return NextCandidateStatus{}, apperr.New(apperr.CodeInvalidArgument, "candidate workspace session required", nil)
	}
	v, err := w.session.Status(ctx)
	if err != nil {
		return NextCandidateStatus{}, nextCandidateError(err)
	}
	return NextCandidateStatus{Sequence: v.Verified.Pin.Sequence, LocalGeneration: v.LocalGeneration, KeyGeneration: v.Verified.KeyGeneration, LiveVersions: len(v.Verified.Live), Tombstones: v.Verified.Tombstones, HistoryPages: v.Verified.HistoryPages, RekeyPending: v.Verified.RekeyPending}, nil
}
func nextCandidateError(err error) error {
	switch {
	case errors.Is(err, nexttrust.ErrCandidatePinLink), errors.Is(err, nexttrust.ErrCandidatePinGeneration):
		return apperr.Wrap(apperr.CodeConflict, "candidate pinned state changed", err, nil)
	case errors.Is(err, nexttrust.ErrReference), errors.Is(err, artifact.ErrInvalid):
		return apperr.Wrap(apperr.CodeUntrusted, "candidate state could not be verified", err, nil)
	case errors.Is(err, nexttrust.ErrFixtureObjectMissing):
		return apperr.Wrap(apperr.CodeUnavailable, "candidate object unavailable", err, nil)
	default:
		normalizeError(&err)
		return err
	}
}
