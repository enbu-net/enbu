//go:build enbu_next_candidate

package app

import (
	"context"
	"errors"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateMemberRuntime provides the already-known public scope witness
// and the member's own recipient identity per operation. It is an
// internal constructor dependency, never an incoming app request.
// Current means the runtime's accepted known position, not discovery.
type CandidateMemberRuntime func(context.Context) (*nextmemberflow.ScopeContext, error)

// CandidateMemberCommitResolver resolves a known public Commit statement
// in that operation's exact scope. The service independently checks the
// returned physical root, signature, causal base and encrypted material.
type CandidateMemberCommitResolver func(context.Context, *nextmemberflow.ScopeContext, nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error)

// CandidateMemberSigner opens an operation-owned signer. Resume never
// calls it. Begin closes it regardless of resulting status.
type CandidateMemberSigner func(context.Context) (signing.Signer, error)

type NextCandidateMemberIdentity struct {
	Workspace nextwire.WorkspaceID
	Scope     nextwire.ScopeID
	Device    nextwire.DeviceID
}

type NextCandidateMemberPosition struct {
	Anchor   nextwire.StatementID
	Term     uint64
	Sequence uint64
}

type NextCandidateMemberEditKind uint8

const (
	NextCandidateMemberCreate NextCandidateMemberEditKind = iota + 1
	NextCandidateMemberReplace
	NextCandidateMemberDelete
)

type NextCandidateMemberValue struct {
	Metadata nextwire.Metadata
	Data     []byte
	Blob     bool
}

type NextCandidateMemberEdit struct {
	Kind     NextCandidateMemberEditKind
	Artifact nextwire.ArtifactID
	Observed []nextwire.VersionID
	Value    *NextCandidateMemberValue
}

// This is an app-level input, not a remotely registered DTO. No raw
// physical root, pin receipt, signer, key or arbitrary transport address.
type NextCandidateMemberBegin struct {
	Position NextCandidateMemberPosition
	Selected []nextwire.StatementID
	Edits    []NextCandidateMemberEdit
}

type NextCandidateMemberState uint8

const (
	NextCandidateMemberCompleted NextCandidateMemberState = iota + 1
	NextCandidateMemberPendingUnknown
	NextCandidateMemberReviewRequired
	NextCandidateMemberConflict
	NextCandidateMemberNoPending
	NextCandidateMemberStageUncertain
)

type NextCandidateMemberResult struct {
	State NextCandidateMemberState
	// Exact signed versions only after actual verified completion,
	// not asserted live/accepted authority Cut state.
	Versions []nextwire.VersionID
}

// NextCandidateMember is isolated build-tag-only app wiring. Its
// constructor binds a single workspace, scope, own device and full
// exact accepted position (internal proof input, not an app request).
// A new runtime position requires explicit reconstruction; a same-
// statement different object cannot silently replace the bound pin. All
// remote IO stays behind the literal-loopback candidate service and
// trusted runtime handles; default App/CLI/desktop are unchanged.
type NextCandidateMember struct {
	service  *nextmemberflow.Service
	owner    NextCandidateMemberIdentity
	expected nexttrust.CandidatePinValue
	runtime  CandidateMemberRuntime
	resolve  CandidateMemberCommitResolver
	signer   CandidateMemberSigner
}

func NewNextCandidateMember(service *nextmemberflow.Service, owner NextCandidateMemberIdentity, expected *nexttrust.CandidatePinValue, runtime CandidateMemberRuntime, resolve CandidateMemberCommitResolver, signer CandidateMemberSigner) (*NextCandidateMember, error) {
	if service == nil || !memberOwnerValid(owner, expected, runtime, resolve, signer) {
		return nil, memberInvalid()
	}
	return &NextCandidateMember{service: service, owner: owner, expected: *expected, runtime: runtime, resolve: resolve, signer: signer}, nil
}

func memberInvalid() error {
	return apperr.New(apperr.CodeInvalidArgument, "candidate member input invalid", nil)
}
func memberConflict() error {
	return apperr.New(apperr.CodeConflict, "candidate member position changed", nil)
}

// Both candidate ports use one exact owner/position contract, independent
// of their borrowed Reader or buffered data transport.
func memberOwnerValid(owner NextCandidateMemberIdentity, expected *nexttrust.CandidatePinValue, runtime CandidateMemberRuntime, resolve CandidateMemberCommitResolver, signer CandidateMemberSigner) bool {
	return owner.Workspace != (nextwire.WorkspaceID{}) && owner.Scope != (nextwire.ScopeID{}) && owner.Device != (nextwire.DeviceID{}) && expected != nil && expected.Workspace == owner.Workspace && expected.Scope == owner.Scope && expected.Anchor.Statement != (nextwire.StatementID{}) && expected.Anchor.Object != (nextwire.ObjectID{}) && expected.Term != 0 && expected.Sequence != 0 && runtime != nil && resolve != nil && signer != nil
}
func memberBoundScope(ctx context.Context, pos NextCandidateMemberPosition, owner NextCandidateMemberIdentity, expected *nexttrust.CandidatePinValue, runtime CandidateMemberRuntime) (*nextmemberflow.ScopeContext, error) {
	if pos.Anchor == (nextwire.StatementID{}) || pos.Term == 0 || pos.Sequence == 0 {
		return nil, memberInvalid()
	}
	scope, err := runtime(ctx)
	if err != nil {
		return nil, memberSafeError(err)
	}
	if scope == nil || scope.Access == nil {
		return nil, memberInvalid()
	}
	a := scope.Access
	if a.Device != owner.Device || a.Expected != *expected || a.Expected.Workspace != owner.Workspace || a.Expected.Scope != owner.Scope || a.Expected.Anchor.Statement != pos.Anchor || a.Expected.Term != pos.Term || a.Expected.Sequence != pos.Sequence {
		return nil, memberConflict()
	}
	return scope, nil
}
func (w *NextCandidateMember) scope(ctx context.Context, pos NextCandidateMemberPosition) (*nextmemberflow.ScopeContext, error) {
	if w == nil || w.service == nil {
		return nil, memberInvalid()
	}
	return memberBoundScope(ctx, pos, w.owner, &w.expected, w.runtime)
}

func (w *NextCandidateMember) Begin(ctx context.Context, input NextCandidateMemberBegin) (NextCandidateMemberResult, error) {
	scope, err := w.scope(ctx, input.Position)
	if err != nil {
		return NextCandidateMemberResult{}, err
	}
	if len(input.Selected) > 4096 || len(input.Edits) == 0 || len(input.Edits) > 4096 {
		return NextCandidateMemberResult{}, memberInvalid()
	}
	req := &nextmemberflow.BeginRequest{Scope: scope, Selected: make([]nexttrust.CandidateFixtureLocator, 0, len(input.Selected)), Edits: make([]nexttrust.CandidateMemberEdit, 0, len(input.Edits))}
	seen := make(map[nextwire.StatementID]bool, len(input.Selected))
	for _, id := range input.Selected {
		if id == (nextwire.StatementID{}) || seen[id] {
			return NextCandidateMemberResult{}, memberInvalid()
		}
		seen[id] = true
		loc, e := w.resolve(ctx, scope, id)
		if e != nil {
			return NextCandidateMemberResult{}, memberSafeError(e)
		}
		if loc == nil || loc.Owner.Statement != id || loc.Role != nexttrust.CandidateFixtureCommitRoot {
			return NextCandidateMemberResult{}, memberInvalid()
		}
		req.Selected = append(req.Selected, *loc)
	}
	for _, edit := range input.Edits {
		var kind nexttrust.CandidateMemberEditKind
		switch edit.Kind {
		case NextCandidateMemberCreate:
			kind = nexttrust.CandidateMemberCreate
		case NextCandidateMemberReplace:
			kind = nexttrust.CandidateMemberReplace
		case NextCandidateMemberDelete:
			kind = nexttrust.CandidateMemberDelete
		default:
			return NextCandidateMemberResult{}, memberInvalid()
		}
		if len(edit.Observed) > 4096 {
			return NextCandidateMemberResult{}, memberInvalid()
		}
		var value *nexttrust.CandidateCreationInput
		if edit.Value != nil {
			value = &nexttrust.CandidateCreationInput{Metadata: edit.Value.Metadata, Data: edit.Value.Data, Blob: edit.Value.Blob}
		}
		req.Edits = append(req.Edits, nexttrust.CandidateMemberEdit{Kind: kind, Artifact: edit.Artifact, Observed: edit.Observed, Value: value})
	}
	if err = ctx.Err(); err != nil {
		return NextCandidateMemberResult{}, memberSafeError(err)
	}
	signer, err := w.signer(ctx)
	if err != nil || signer == nil {
		if signer != nil {
			_ = signer.Close()
		}
		return NextCandidateMemberResult{}, apperr.New(apperr.CodeIdentityUnavailable, "candidate member identity unavailable", nil)
	}
	defer func() { _ = signer.Close() }()
	out, err := w.service.Begin(ctx, req, signer)
	return memberProject(out, err)
}

// Resume needs no edit data, selected Commit IDs or signer. The exact
// independently verified stored signed intent alone determines retry.
func (w *NextCandidateMember) Resume(ctx context.Context, pos NextCandidateMemberPosition) (NextCandidateMemberResult, error) {
	scope, err := w.scope(ctx, pos)
	if err != nil {
		return NextCandidateMemberResult{}, err
	}
	out, err := w.service.Resume(ctx, scope)
	return memberProject(out, err)
}

func memberProject(out *nextmemberflow.MemberOperationResult, err error) (NextCandidateMemberResult, error) {
	if out == nil {
		if err == nil {
			err = artifact.ErrInvalid
		}
		return NextCandidateMemberResult{}, memberSafeError(err)
	}
	switch out.State {
	case nextmemberflow.MemberCompleted:
		if err != nil || len(out.Versions) == 0 {
			return NextCandidateMemberResult{}, memberSafeError(artifact.ErrInvalid)
		}
		return NextCandidateMemberResult{State: NextCandidateMemberCompleted, Versions: slices.Clone(out.Versions)}, nil
	case nextmemberflow.MemberNoPending:
		if err != nil {
			return NextCandidateMemberResult{}, memberSafeError(err)
		}
		return NextCandidateMemberResult{State: NextCandidateMemberNoPending}, nil
	case nextmemberflow.MemberPendingUnknown:
		return NextCandidateMemberResult{State: NextCandidateMemberPendingUnknown}, apperr.New(apperr.CodeUnavailable, "candidate member publication unresolved", nil)
	case nextmemberflow.MemberReviewRequired:
		return NextCandidateMemberResult{State: NextCandidateMemberReviewRequired}, apperr.New(apperr.CodeUntrusted, "candidate member intent requires review", nil)
	case nextmemberflow.MemberConflict:
		return NextCandidateMemberResult{State: NextCandidateMemberConflict}, apperr.New(apperr.CodeConflict, "candidate member operation already pending", nil)
	case nextmemberflow.MemberStageUncertain:
		return NextCandidateMemberResult{State: NextCandidateMemberStageUncertain}, apperr.New(apperr.CodeUnavailable, "candidate member local stage unresolved", nil)
	default:
		return NextCandidateMemberResult{}, memberSafeError(artifact.ErrInvalid)
	}
}

// Never wrap raw provider, path, ciphertext or callback details in
// an app-facing error. Keep an explicit typed coarse classification.
func memberSafeError(err error) error {
	switch {
	case errors.Is(err, artifact.ErrInvalid), errors.Is(err, nextwire.ErrPayloadBudget):
		return memberInvalid()
	case errors.Is(err, artifact.ErrAuthority):
		return apperr.New(apperr.CodeAccessDenied, "candidate member authority not verified", nil)
	case errors.Is(err, nexttrust.ErrCandidatePinLink), errors.Is(err, nexttrust.ErrCandidatePinGeneration), errors.Is(err, nexttrust.ErrCandidateMemberWriterBase):
		return memberConflict()
	case errors.Is(err, nexttrust.ErrReference):
		return apperr.New(apperr.CodeUntrusted, "candidate member proof not verified", nil)
	default:
		return apperr.New(apperr.CodeUnavailable, "candidate member operation unavailable", nil)
	}
}
