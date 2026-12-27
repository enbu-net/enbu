//go:build enbu_next_candidate

package app

import (
	"context"
	"io"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// NextCandidateStreamedMemberValue borrows a one-shot reader until Begin
// returns. The caller owns Close and must not mutate the input during the
// operation. The app does not read, buffer, store or close plaintext.
type NextCandidateStreamedMemberValue struct {
	Metadata nextwire.Metadata
	Size     uint64
	Reader   io.Reader
}
type NextCandidateStreamedMemberEdit struct {
	Kind     NextCandidateMemberEditKind
	Artifact nextwire.ArtifactID
	Observed []nextwire.VersionID
	Value    *NextCandidateStreamedMemberValue
}
type NextCandidateStreamedMemberBegin struct {
	Position NextCandidateMemberPosition
	Selected []nextwire.StatementID
	Edits    []NextCandidateStreamedMemberEdit
}
type NextCandidateStreamedMemberState uint8

const (
	NextCandidateStreamedPublishedPendingRetained NextCandidateStreamedMemberState = iota + 1
	NextCandidateStreamedAlreadyPublishedPendingRetained
	NextCandidateStreamedPendingUnknown
	NextCandidateStreamedReviewRequired
	NextCandidateStreamedConflict
	NextCandidateStreamedNoPending
	NextCandidateStreamedStageUncertain
)

// No physical locator, manifest, raw data, keys, or invented logical
// version IDs. Publication isn't completion/cleanup: pending is retained.
type NextCandidateStreamedMemberResult struct {
	State NextCandidateStreamedMemberState
}

// Explicit tagged candidate only. This is not registered in the default
// app or a desktop/CLI/RPC endpoint. Own identity and immutable accepted
// position come from the same trusted internal runtime boundary, not DTOs.
type NextCandidateStreamedMember struct {
	service  *nextmemberflow.StreamedService
	owner    NextCandidateMemberIdentity
	expected nexttrust.CandidatePinValue
	runtime  CandidateMemberRuntime
	resolve  CandidateMemberCommitResolver
	signer   CandidateMemberSigner
}

func NewNextCandidateStreamedMember(service *nextmemberflow.StreamedService, owner NextCandidateMemberIdentity, expected *nexttrust.CandidatePinValue, runtime CandidateMemberRuntime, resolve CandidateMemberCommitResolver, signer CandidateMemberSigner) (*NextCandidateStreamedMember, error) {
	if service == nil || !memberOwnerValid(owner, expected, runtime, resolve, signer) {
		return nil, memberInvalid()
	}
	return &NextCandidateStreamedMember{service: service, owner: owner, expected: *expected, runtime: runtime, resolve: resolve, signer: signer}, nil
}
func (w *NextCandidateStreamedMember) scope(ctx context.Context, pos NextCandidateMemberPosition) (*nextmemberflow.ScopeContext, error) {
	if w == nil || w.service == nil {
		return nil, memberInvalid()
	}
	if err := ctx.Err(); err != nil {
		return nil, memberSafeError(err)
	}
	return memberBoundScope(ctx, pos, w.owner, &w.expected, w.runtime)
}

func (w *NextCandidateStreamedMember) Begin(ctx context.Context, input NextCandidateStreamedMemberBegin) (NextCandidateStreamedMemberResult, error) {
	if w == nil || len(input.Selected) > 4096 || len(input.Edits) == 0 || len(input.Edits) > 4096 {
		return NextCandidateStreamedMemberResult{}, memberInvalid()
	}
	selected := slices.Clone(input.Selected)
	edits, err := memberStreamedEdits(input.Edits)
	if err != nil {
		return NextCandidateStreamedMemberResult{}, err
	}
	scope, err := w.scope(ctx, input.Position)
	if err != nil {
		return NextCandidateStreamedMemberResult{}, err
	}
	roots, err := w.resolveSelected(ctx, scope, selected)
	if err != nil {
		return NextCandidateStreamedMemberResult{}, err
	}
	if err = ctx.Err(); err != nil {
		return NextCandidateStreamedMemberResult{}, memberSafeError(err)
	}
	signer, err := w.signer(ctx)
	if err != nil || signer == nil {
		if signer != nil {
			_ = signer.Close()
		}
		return NextCandidateStreamedMemberResult{}, apperr.New(apperr.CodeIdentityUnavailable, "candidate member identity unavailable", nil)
	}
	defer func() { _ = signer.Close() }()
	out, err := w.service.Begin(ctx, &nextmemberflow.StreamBeginRequest{Scope: scope, Selected: roots, Edits: edits}, signer)
	return memberStreamedProject(out, err)
}

func (w *NextCandidateStreamedMember) resolveSelected(ctx context.Context, scope *nextmemberflow.ScopeContext, ids []nextwire.StatementID) ([]nexttrust.CandidateFixtureLocator, error) {
	seen := make(map[nextwire.StatementID]bool, len(ids))
	for _, id := range ids {
		if id == (nextwire.StatementID{}) || seen[id] {
			return nil, memberInvalid()
		}
		seen[id] = true
	}
	roots := make([]nexttrust.CandidateFixtureLocator, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, memberSafeError(err)
		}
		loc, err := w.resolve(ctx, scope, id)
		if err != nil {
			return nil, memberSafeError(err)
		}
		if loc == nil || loc.Owner.Statement != id || loc.Role != nexttrust.CandidateFixtureCommitRoot {
			return nil, memberInvalid()
		}
		roots = append(roots, *loc)
	}
	return roots, nil
}

func memberStreamedEdits(input []NextCandidateStreamedMemberEdit) ([]nexttrust.CandidateStreamedMemberEdit, error) {
	edits := make([]nexttrust.CandidateStreamedMemberEdit, 0, len(input))
	seen := make(map[nextwire.ArtifactID]bool, len(input))
	for _, edit := range input {
		kind, err := memberStreamedShape(&edit, seen)
		if err != nil {
			return nil, err
		}
		var v *nexttrust.CandidateStreamedMemberCreate
		if edit.Value != nil {
			w := edit.Value
			if w.Reader == nil || w.Metadata.Merge != nextwire.MergeOpaque {
				return nil, memberInvalid()
			}
			v = &nexttrust.CandidateStreamedMemberCreate{Metadata: w.Metadata, Size: w.Size, Reader: w.Reader}
		}
		edits = append(edits, nexttrust.CandidateStreamedMemberEdit{Kind: kind, Artifact: edit.Artifact, Observed: slices.Clone(edit.Observed), Value: v})
	}
	return edits, nil
}
func memberStreamedShape(edit *NextCandidateStreamedMemberEdit, seen map[nextwire.ArtifactID]bool) (nexttrust.CandidateMemberEditKind, error) {
	switch edit.Kind {
	case NextCandidateMemberCreate:
		if edit.Artifact != (nextwire.ArtifactID{}) || len(edit.Observed) != 0 || edit.Value == nil {
			return 0, memberInvalid()
		}
		return nexttrust.CandidateMemberCreate, nil
	case NextCandidateMemberReplace, NextCandidateMemberDelete:
		if edit.Artifact == (nextwire.ArtifactID{}) || seen[edit.Artifact] || len(edit.Observed) != 1 || edit.Observed[0].Artifact != edit.Artifact || edit.Observed[0].Commit == (nextwire.StatementID{}) || (edit.Value == nil) != (edit.Kind == NextCandidateMemberDelete) {
			return 0, memberInvalid()
		}
		seen[edit.Artifact] = true
		if edit.Kind == NextCandidateMemberReplace {
			return nexttrust.CandidateMemberReplace, nil
		}
		return nexttrust.CandidateMemberDelete, nil
	default:
		return 0, memberInvalid()
	}
}

// Resume opens only the exact bound scope. No reader, selected resolver,
// signer acquisition, or new Begin is permitted by this method.
func (w *NextCandidateStreamedMember) Resume(ctx context.Context, pos NextCandidateMemberPosition) (NextCandidateStreamedMemberResult, error) {
	scope, err := w.scope(ctx, pos)
	if err != nil {
		return NextCandidateStreamedMemberResult{}, err
	}
	out, err := w.service.Resume(ctx, scope)
	return memberStreamedProject(out, err)
}
func memberStreamedProject(out *nextmemberflow.StreamOperationResult, err error) (NextCandidateStreamedMemberResult, error) {
	if out == nil {
		if err == nil {
			err = artifact.ErrInvalid
		}
		return NextCandidateStreamedMemberResult{}, memberSafeError(err)
	}
	var state NextCandidateStreamedMemberState
	var safe error
	switch out.State {
	case nextmemberflow.StreamPublishedPendingRetained:
		state = NextCandidateStreamedPublishedPendingRetained
	case nextmemberflow.StreamAlreadyPublishedPendingRetained:
		state = NextCandidateStreamedAlreadyPublishedPendingRetained
	case nextmemberflow.StreamNoPending:
		state = NextCandidateStreamedNoPending
	case nextmemberflow.StreamPendingUnknown:
		state = NextCandidateStreamedPendingUnknown
		safe = apperr.New(apperr.CodeUnavailable, "candidate streamed publication unresolved; pending retained", nil)
	case nextmemberflow.StreamReviewRequired:
		state = NextCandidateStreamedReviewRequired
		safe = apperr.New(apperr.CodeUntrusted, "candidate streamed intent requires review", nil)
	case nextmemberflow.StreamConflict:
		state = NextCandidateStreamedConflict
		safe = apperr.New(apperr.CodeConflict, "candidate streamed operation already pending", nil)
	case nextmemberflow.StreamStageUncertain:
		state = NextCandidateStreamedStageUncertain
		if err == nil {
			err = artifact.ErrInvalid
		}
		safe = memberSafeError(err)
	default:
		return NextCandidateStreamedMemberResult{}, memberSafeError(artifact.ErrInvalid)
	}
	if safe == nil && err != nil {
		return NextCandidateStreamedMemberResult{}, memberSafeError(err)
	}
	return NextCandidateStreamedMemberResult{State: state}, safe
}
