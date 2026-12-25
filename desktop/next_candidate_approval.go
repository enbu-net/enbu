//go:build enbu_next_candidate

package desktop

import (
	"context"
	"encoding/hex"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// Separate explicitly constructed candidate approval port, not a method
// set on the existing production desktop.Service.
type NextCandidateApprovalWorkspace struct {
	Workspace *app.NextCandidateApprovalWorkspace
}

type NextCandidateReviewResult struct {
	Token           string `json:"token"`
	Device          string `json:"device"`
	ComparisonCode  string `json:"comparison_code"`
	DisplayName     string `json:"display_name"`
	LocalGeneration uint64 `json:"local_generation"`
}
type NextCandidateSelectResult struct {
	Token           string `json:"token"`
	Device          string `json:"device"`
	LocalGeneration uint64 `json:"local_generation"`
}
type NextCandidateRosterChoice struct {
	Name    string   `json:"name"`
	Writer  bool     `json:"writer"`
	Devices []string `json:"devices"`
}
type NextCandidateRosterPageResult struct {
	Page            int                         `json:"page"`
	TotalPages      int                         `json:"total_pages"`
	LocalGeneration uint64                      `json:"local_generation"`
	Choices         []NextCandidateRosterChoice `json:"choices"`
}

func nextCandidateApprovalInputError() error {
	return apperr.New(apperr.CodeInvalidArgument, "candidate approval input invalid", nil)
}

// IDs are exact 48-byte protocol statement/device digests. Validate
// before decoding so malformed or very long hex cannot allocate or panic.
func candidateApprovalDigest(s string) ([48]byte, error) {
	var digest [48]byte
	if len(s) != hex.EncodedLen(len(digest)) {
		return digest, nextCandidateApprovalInputError()
	}
	if n, err := hex.Decode(digest[:], []byte(s)); err != nil || n != len(digest) {
		return [48]byte{}, nextCandidateApprovalInputError()
	}
	return digest, nil
}
func (w *NextCandidateApprovalWorkspace) Status(ctx context.Context) (app.NextCandidateStatus, error) {
	if w == nil || w.Workspace == nil {
		return app.NextCandidateStatus{}, nextCandidateApprovalInputError()
	}
	return w.Workspace.Status(ctx)
}
func (w *NextCandidateApprovalWorkspace) RosterPage(ctx context.Context, page int, pending bool) (NextCandidateRosterPageResult, error) {
	if w == nil || w.Workspace == nil {
		return NextCandidateRosterPageResult{}, nextCandidateApprovalInputError()
	}
	v, err := w.Workspace.RosterPage(ctx, page, pending)
	if err != nil {
		return NextCandidateRosterPageResult{}, err
	}
	out := NextCandidateRosterPageResult{Page: v.Page, TotalPages: v.TotalPages, LocalGeneration: v.LocalGeneration, Choices: make([]NextCandidateRosterChoice, 0, len(v.Choices))}
	for _, row := range v.Choices {
		devices := make([]string, len(row.Devices))
		for i := range row.Devices {
			devices[i] = hex.EncodeToString(row.Devices[i][:])
		}
		out.Choices = append(out.Choices, NextCandidateRosterChoice{Name: row.Name, Writer: row.Writer, Devices: devices})
	}
	return out, nil
}
func (w *NextCandidateApprovalWorkspace) Review(ctx context.Context, request string, pending bool) (NextCandidateReviewResult, error) {
	if w == nil || w.Workspace == nil {
		return NextCandidateReviewResult{}, nextCandidateApprovalInputError()
	}
	id, err := candidateApprovalDigest(request)
	if err != nil {
		return NextCandidateReviewResult{}, err
	}
	v, err := w.Workspace.Review(ctx, id, pending)
	if err != nil {
		return NextCandidateReviewResult{}, err
	}
	return NextCandidateReviewResult{Token: v.Token, Device: hex.EncodeToString(v.Device[:]), ComparisonCode: v.ComparisonCode, DisplayName: v.DisplayName, LocalGeneration: v.LocalGeneration}, nil
}
func (w *NextCandidateApprovalWorkspace) Select(ctx context.Context, device string, pending bool) (NextCandidateSelectResult, error) {
	if w == nil || w.Workspace == nil {
		return NextCandidateSelectResult{}, nextCandidateApprovalInputError()
	}
	id, err := candidateApprovalDigest(device)
	if err != nil {
		return NextCandidateSelectResult{}, err
	}
	v, err := w.Workspace.Select(ctx, id, pending)
	if err != nil {
		return NextCandidateSelectResult{}, err
	}
	// The typed full selection is retained inside the app token. No
	// person/seat/approval ID is needed for the next UI action.
	return NextCandidateSelectResult{Token: v.Token, Device: hex.EncodeToString(v.Device[:]), LocalGeneration: v.LocalGeneration}, nil
}
func (w *NextCandidateApprovalWorkspace) Approve(ctx context.Context, review, selection, comparison, name string, generation uint64) (app.NextCandidateStatus, error) {
	if w == nil || w.Workspace == nil {
		return app.NextCandidateStatus{}, nextCandidateApprovalInputError()
	}
	return w.Workspace.Approve(ctx, app.NextCandidateApprovalRequest{ReviewToken: review, SelectionToken: selection, ComparedCode: comparison, DisplayName: name, LocalGeneration: generation})
}
func (w *NextCandidateApprovalWorkspace) Retry(ctx context.Context, review, selection, comparison, name string, generation uint64) (app.NextCandidateStatus, error) {
	if w == nil || w.Workspace == nil {
		return app.NextCandidateStatus{}, nextCandidateApprovalInputError()
	}
	return w.Workspace.Retry(ctx, app.NextCandidateApprovalRequest{ReviewToken: review, SelectionToken: selection, ComparedCode: comparison, DisplayName: name, LocalGeneration: generation})
}

func (w *NextCandidateApprovalWorkspace) RecoveryStatus(ctx context.Context) (app.NextCandidateRecoveryStatus, error) {
	if w == nil || w.Workspace == nil {
		return app.NextCandidateRecoveryStatus{}, nextCandidateApprovalInputError()
	}
	return w.Workspace.RecoveryStatus(ctx)
}
