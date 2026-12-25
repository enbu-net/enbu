//go:build enbu_next_candidate

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateJoinResolver is internal, and must resolve an already known signed
// Join ID. No provider locator is an app request parameter.
type CandidateJoinResolver func(context.Context, nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error)

// CandidateApprovalSigner returns an operation-owned signer.
type CandidateApprovalSigner func(context.Context) (signing.Signer, error)

const candidateApprovalTTL = 5 * time.Minute
const candidateApprovalTokens = 32

type candidateApprovalToken struct {
	position  nextissuancelocal.ScaleReviewPosition
	expires   time.Time
	review    *nexttrust.CandidateJoinReview
	nonce     artifact.ID
	selection *nexttrust.CandidateExistingDeviceSelection
}

// NextCandidateApprovalWorkspace is explicit, build-tag-only app wiring.
// All transitions serialize on mu; no successful-looking state is exposed
// until the runtime returns actual independently verified completion.
type NextCandidateApprovalWorkspace struct {
	mu                     sync.Mutex
	session                *nextissuancelocal.ScaleStatusSession
	resolve                CandidateJoinResolver
	signer                 CandidateApprovalSigner
	clock                  clock.Clock
	budget                 nexttrust.CandidateFirstCutBudget
	retained, pendingLimit int
	tokens                 map[string]*candidateApprovalToken
}

type NextCandidateJoinReview struct {
	Token           string
	Device          nextwire.DeviceID
	ComparisonCode  string
	DisplayName     string
	LocalGeneration uint64
}
type NextCandidateDeviceSelection struct {
	Token           string
	Person          nextwire.PersonID
	Device          nextwire.DeviceID
	Slot            uint64
	LocalGeneration uint64
}
type NextCandidateApprovalRequest struct {
	ReviewToken, SelectionToken, ComparedCode, DisplayName string
	LocalGeneration                                        uint64
}

func NewNextCandidateApprovalWorkspace(session *nextissuancelocal.ScaleStatusSession, resolve CandidateJoinResolver, signer CandidateApprovalSigner, c clock.Clock, budget nexttrust.CandidateFirstCutBudget, retained, pendingLimit int) (*NextCandidateApprovalWorkspace, error) {
	if session == nil || resolve == nil || signer == nil || c == nil || retained < 1 || pendingLimit < 1 {
		return nil, candidateApprovalInvalid()
	}
	return &NextCandidateApprovalWorkspace{session: session, resolve: resolve, signer: signer, clock: c, budget: budget, retained: retained, pendingLimit: pendingLimit, tokens: make(map[string]*candidateApprovalToken)}, nil
}
func candidateApprovalInvalid() error {
	return apperr.New(apperr.CodeInvalidArgument, "candidate approval input invalid", nil)
}
func candidateApprovalConflict() error {
	return apperr.New(apperr.CodeConflict, "candidate approval review expired or changed", nil)
}
func (w *NextCandidateApprovalWorkspace) issueToken(t *candidateApprovalToken) (string, error) {
	now := w.clock.Now()
	for k, v := range w.tokens {
		if !now.Before(v.expires) {
			delete(w.tokens, k)
		}
	}
	if len(w.tokens) >= candidateApprovalTokens {
		return "", candidateApprovalConflict()
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", nextCandidateError(err)
	}
	code := hex.EncodeToString(raw[:])
	if _, exists := w.tokens[code]; exists {
		return "", candidateApprovalConflict()
	}
	t.expires = now.Add(candidateApprovalTTL)
	w.tokens[code] = t
	return code, nil
}
func (w *NextCandidateApprovalWorkspace) Status(ctx context.Context) (NextCandidateStatus, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return (&NextCandidateWorkspace{session: w.session}).Status(ctx)
}
func (w *NextCandidateApprovalWorkspace) Review(ctx context.Context, id nextwire.StatementID, pending bool) (NextCandidateJoinReview, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	before, err := w.session.ReviewPosition(ctx, pending)
	if err != nil {
		return NextCandidateJoinReview{}, nextCandidateError(err)
	}
	loc, err := w.resolve(ctx, id)
	if err != nil {
		return NextCandidateJoinReview{}, nextCandidateError(err)
	}
	if loc == nil || loc.Owner.Statement != id || loc.Role != nexttrust.CandidateFixtureJoinRequest {
		return NextCandidateJoinReview{}, candidateApprovalInvalid()
	}
	reviewFn := w.session.ReviewJoin
	if pending {
		reviewFn = w.session.ReviewPendingJoin
	}
	review, err := reviewFn(ctx, loc)
	if err != nil {
		return NextCandidateJoinReview{}, nextCandidateError(err)
	}
	after, err := w.session.ReviewPosition(ctx, pending)
	if err != nil {
		return NextCandidateJoinReview{}, nextCandidateError(err)
	}
	if before != after {
		return NextCandidateJoinReview{}, candidateApprovalConflict()
	}
	token, err := w.issueToken(&candidateApprovalToken{position: before, review: review.Handle, nonce: review.ComparisonNonce})
	if err != nil {
		return NextCandidateJoinReview{}, err
	}
	return NextCandidateJoinReview{Token: token, Device: review.Device, ComparisonCode: hex.EncodeToString(review.ComparisonNonce[:]), DisplayName: review.DisplayName, LocalGeneration: before.LocalGeneration}, nil
}
func (w *NextCandidateApprovalWorkspace) Select(ctx context.Context, device nextwire.DeviceID, pending bool) (NextCandidateDeviceSelection, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	before, err := w.session.ReviewPosition(ctx, pending)
	if err != nil {
		return NextCandidateDeviceSelection{}, nextCandidateError(err)
	}
	selectFn := w.session.SelectExistingDevice
	if pending {
		selectFn = w.session.SelectPendingExistingDevice
	}
	selected, err := selectFn(ctx, device)
	if err != nil {
		return NextCandidateDeviceSelection{}, nextCandidateError(err)
	}
	after, err := w.session.ReviewPosition(ctx, pending)
	if err != nil {
		return NextCandidateDeviceSelection{}, nextCandidateError(err)
	}
	if before != after {
		return NextCandidateDeviceSelection{}, candidateApprovalConflict()
	}
	token, err := w.issueToken(&candidateApprovalToken{position: before, selection: selected})
	if err != nil {
		return NextCandidateDeviceSelection{}, err
	}
	return NextCandidateDeviceSelection{Token: token, Person: selected.Person, Device: selected.Device, Slot: selected.Slot, LocalGeneration: before.LocalGeneration}, nil
}
func (w *NextCandidateApprovalWorkspace) Approve(ctx context.Context, req NextCandidateApprovalRequest) (NextCandidateStatus, error) {
	return w.approve(ctx, req, false)
}
func (w *NextCandidateApprovalWorkspace) Retry(ctx context.Context, req NextCandidateApprovalRequest) (NextCandidateStatus, error) {
	return w.approve(ctx, req, true)
}
func (w *NextCandidateApprovalWorkspace) approve(ctx context.Context, req NextCandidateApprovalRequest, pending bool) (NextCandidateStatus, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r, rok := w.tokens[req.ReviewToken]
	s, sok := w.tokens[req.SelectionToken]
	now := w.clock.Now()
	if !rok || !sok || r.review == nil || s.selection == nil || !now.Before(r.expires) || !now.Before(s.expires) || r.position != s.position || r.position.Pending != pending || req.LocalGeneration != r.position.LocalGeneration {
		return NextCandidateStatus{}, candidateApprovalConflict()
	}
	var nonce artifact.ID
	if len(req.ComparedCode) != hex.EncodedLen(len(nonce)) {
		return NextCandidateStatus{}, candidateApprovalInvalid()
	}
	n, err := hex.Decode(nonce[:], []byte(req.ComparedCode))
	if err != nil || n != len(nonce) || nonce != r.nonce {
		return NextCandidateStatus{}, candidateApprovalInvalid()
	}
	position, err := w.session.ReviewPosition(ctx, pending)
	if err != nil {
		return NextCandidateStatus{}, nextCandidateError(err)
	}
	if position != r.position {
		return NextCandidateStatus{}, candidateApprovalConflict()
	}
	// A used operation cannot be resubmitted, even if publication fails.
	// Retry requires fresh explicit pending observations and comparison.
	clear(w.tokens)
	intent := &nextissuancelocal.ReviewedScaleDeviceIntent{Review: r.review, Selection: s.selection, ComparedNonce: nonce, DisplayName: req.DisplayName}
	var out *nextissuancelocal.ScaleDeviceRuntimeCompletion
	if pending {
		out, err = w.session.ResumeReviewedDeviceAdmission(ctx, intent, w.retained, req.LocalGeneration)
	} else {
		signer, e := w.signer(ctx)
		if e != nil {
			return NextCandidateStatus{}, nextCandidateError(e)
		}
		if signer == nil {
			return NextCandidateStatus{}, candidateApprovalInvalid()
		}
		defer signer.Close()
		prepared, e := w.session.PrepareReviewedDeviceAdmission(ctx, intent, signer, w.budget, w.retained, w.pendingLimit)
		if e != nil {
			return NextCandidateStatus{}, nextCandidateError(e)
		}
		out, err = w.session.BeginDeviceAdmission(ctx, prepared, w.retained, req.LocalGeneration)
	}
	if err != nil {
		return NextCandidateStatus{}, nextCandidateError(err)
	}
	if out == nil || out.Next == nil || out.CandidateIssuanceCompletion == nil || out.Receipt == nil || out.Pin == nil {
		return NextCandidateStatus{}, candidateApprovalConflict()
	}
	w.session = out.Next
	return (&NextCandidateWorkspace{session: w.session}).Status(ctx)
}

// NextCandidateRosterChoice contains only the name, required permission
// and active device IDs for explicit selection. No proof or locator DTO.
type NextCandidateRosterChoice struct {
	Name    string
	Writer  bool
	Devices []nextwire.DeviceID
}
type NextCandidateRosterPage struct {
	Page, TotalPages int
	LocalGeneration  uint64
	Choices          []NextCandidateRosterChoice
}

func (w *NextCandidateApprovalWorkspace) RosterPage(ctx context.Context, page int, pending bool) (NextCandidateRosterPage, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	observed, err := w.session.RosterChoices(ctx, page, pending)
	if err != nil {
		return NextCandidateRosterPage{}, nextCandidateError(err)
	}
	view := observed.Page
	out := NextCandidateRosterPage{Page: view.Page, TotalPages: view.TotalPages, LocalGeneration: observed.Position.LocalGeneration, Choices: make([]NextCandidateRosterChoice, 0, len(view.Choices))}

	for _, row := range view.Choices {
		out.Choices = append(out.Choices, NextCandidateRosterChoice{Name: row.Name, Writer: row.Writer, Devices: row.Devices})
	}
	return out, nil
}

// The phase identifies ready or a locally checked staged review requirement.
// It never means the remote publish succeeded or retry is authorized.
type NextCandidateRecoveryStatus struct {
	Phase                 nextissuancelocal.ScaleApprovalRecoveryPhase `json:"phase"`
	LocalGeneration       uint64                                       `json:"local_generation"`
	Pending               bool                                         `json:"pending"`
	ReReviewRequired      bool                                         `json:"re_review_required"`
	LocalPinAtPendingNext bool                                         `json:"local_pin_at_pending_next"`
}

func (w *NextCandidateApprovalWorkspace) RecoveryStatus(ctx context.Context) (NextCandidateRecoveryStatus, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	v, err := w.session.ApprovalRecovery(ctx)
	if err != nil {
		return NextCandidateRecoveryStatus{}, nextCandidateError(err)
	}
	pending := v.Phase == nextissuancelocal.ScaleApprovalPendingReview || v.Phase == nextissuancelocal.ScaleApprovalPendingCleanupReview
	return NextCandidateRecoveryStatus{Phase: v.Phase, LocalGeneration: v.LocalGeneration, Pending: pending, ReReviewRequired: pending, LocalPinAtPendingNext: v.Phase == nextissuancelocal.ScaleApprovalPendingCleanupReview}, nil
}
