package nextmemberflow

import (
	"context"
	"errors"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type StreamOperationState uint8

const (
	StreamPublishedPendingRetained StreamOperationState = iota + 1
	StreamAlreadyPublishedPendingRetained
	StreamPendingUnknown
	StreamReviewRequired
	StreamConflict
	StreamNoPending
	StreamStageUncertain
)

// StreamOperationResult intentionally has no Completed state. Actual
// verified publication does not authorize removing local pending or
// changing an authority pin. Locator is low-level candidate data only.
type StreamOperationResult struct {
	State   StreamOperationState
	Locator nexttrust.CandidateFixtureLocator
}

type StreamBeginRequest struct {
	Scope    *ScopeContext
	Selected []nexttrust.CandidateFixtureLocator
	Edits    []nexttrust.CandidateStreamedMemberEdit
}

// StreamedService is an explicitly constructed local candidate.
// Existing buffered service and default app are unchanged.
type StreamedService struct {
	store               *nextmemberlocal.StreamStore
	pub                 *nextfixtureoci.LocalScaleMemberPublisher
	host, control, data string
	publication         nextfixtureoci.LocalFixturePublicationBudget
	creation            nexttrust.CandidateCreationBudget
	intentLimit         int
}

func NewStreamedService(store *nextmemberlocal.StreamStore, host, control, data string, pub nextfixtureoci.LocalFixturePublicationBudget, b nexttrust.CandidateCreationBudget, intentLimit int) (*StreamedService, error) {
	if store == nil || intentLimit <= 0 || intentLimit > nexttrust.MaxCandidateMemberPendingBytes {
		return nil, artifact.ErrInvalid
	}
	p, err := nextfixtureoci.NewLocalScaleMemberPublisher(host, control, data, pub)
	if err != nil {
		return nil, err
	}
	return &StreamedService{store: store, pub: p, host: host, control: control, data: data, publication: pub, creation: b, intentLimit: intentLimit}, nil
}

func (s *StreamedService) scope(in *ScopeContext) (*ScopeContext, *nexttrust.CandidateDeltaFixtureReader, error) {
	if in == nil || in.Access == nil {
		return nil, nil, artifact.ErrInvalid
	}
	// One additional prospective immutable root is reserved.
	if len(in.Bindings) >= s.publication.Roots.MaxRoots {
		return nil, nil, nextwire.ErrPayloadBudget
	}
	if err := nexttrust.CheckCandidateScaleRouteBudget(in.Routes, nil, in.MaxRoutes, s.publication.Roots.MaxRoots); err != nil {
		return nil, nil, err
	}
	a := *in.Access
	out := &ScopeContext{Access: &a, Bindings: slices.Clone(in.Bindings), Routes: slices.Clone(in.Routes), MaxRoutes: in.MaxRoutes}
	for i := range out.Routes {
		out.Routes[i].Retained = maps.Clone(out.Routes[i].Retained)
	}
	o, err := nextfixtureoci.NewLocalReader(s.host, s.control, s.data, out.Bindings, s.publication.Roots)
	if err != nil {
		return nil, nil, err
	}
	r, err := nexttrust.NewCandidateDeltaFixtureReader(o, out.Routes, out.MaxRoutes)
	return out, r, err
}

func streamWriterAccess(c *ScopeContext) *nexttrust.CandidateScaleMemberWriterInput {
	a := c.Access
	return &nexttrust.CandidateScaleMemberWriterInput{Genesis: a.Genesis, Root: a.Root, Grant: a.Grant, Witness: a.Witness, Expected: a.Expected, Device: a.Device, Identity: a.Identity}
}

func (s *StreamedService) cloneEdits(req *StreamBeginRequest) ([]nexttrust.CandidateStreamedMemberEdit, error) {
	b := s.creation
	if len(req.Selected) > 4096 || len(req.Selected) >= b.Fixture.Replay.MaxCommits || len(req.Edits) == 0 || len(req.Edits) > 4096 || len(req.Edits) > b.Fixture.Replay.MaxVersions || len(req.Edits) > b.Fixture.Payload.MaxItems {
		return nil, nextwire.ErrPayloadBudget
	}
	remaining := b.Fixture.Payload.MaxItems - len(req.Edits)
	out := slices.Clone(req.Edits)
	for i := range out {
		e := &out[i]
		// Existing candidate allows at most one exact observed base.
		if len(e.Observed) > 1 {
			return nil, artifact.ErrInvalid
		}
		if len(e.Observed) > remaining {
			return nil, nextwire.ErrPayloadBudget
		}
		remaining -= len(e.Observed)
		e.Observed = slices.Clone(e.Observed)
		if e.Value == nil {
			continue
		}
		v, err := cloneStreamValue(e.Value, &remaining)
		if err != nil {
			return nil, err
		}
		e.Value = v
	}
	return out, nil
}

func cloneStreamValue(in *nexttrust.CandidateStreamedMemberCreate, remaining *int) (*nexttrust.CandidateStreamedMemberCreate, error) {
	// Count only metadata structural items already consumed by the
	// existing complete Changes budget. Actual chunk/base and byte
	// validation remains independent, not inferred from this lower bound.
	if len(in.Metadata.Tags) > *remaining {
		return nil, nextwire.ErrPayloadBudget
	}
	*remaining -= len(in.Metadata.Tags)
	if len(in.Metadata.Annotations) > *remaining {
		return nil, nextwire.ErrPayloadBudget
	}
	*remaining -= len(in.Metadata.Annotations)
	// Reader is one-shot; actual declared length/EOF and content are
	// checked by the existing streamed primitive, never by a clone.
	v := *in
	v.Metadata.Tags = slices.Clone(v.Metadata.Tags)
	v.Metadata.Annotations = maps.Clone(v.Metadata.Annotations)
	return &v, nil
}

// Begin holds the single rooted lock across no-pending check, actual
// own streamed preparation, signed compact stage and actual publication.
// Pending is never removed, even after verified publication.
func (s *StreamedService) Begin(ctx context.Context, req *StreamBeginRequest, signer signing.Signer) (*StreamOperationResult, error) {
	if s == nil || req == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	c, source, err := s.scope(req.Scope)
	if err != nil {
		return nil, err
	}
	edits, err := s.cloneEdits(req)
	if err != nil {
		return nil, err
	}
	in := streamWriterAccess(c)
	in.Selected = slices.Clone(req.Selected)
	out := &StreamOperationResult{State: StreamReviewRequired}
	err = s.store.Run(ctx, func(stage *nextmemberlocal.StreamSession) error {
		_, err := stage.ReadIntent(ctx)
		switch {
		case err == nil:
			out.State = StreamConflict
			return nextmemberlocal.ErrStreamStageConflict
		case !errors.Is(err, nextmemberlocal.ErrNoStreamIntent):
			return err
		}
		// Once preparation starts, a failure may have left bounded
		// orphan Pack bytes or an atomic stage may have committed.
		// Do not assert absence based on a failed callback.
		out.State = StreamStageUncertain
		if err = s.prepare(ctx, source, in, edits, stage, signer); err != nil {
			return err
		}
		return s.publish(ctx, c, stage, out)
	})
	return out, err
}

func (s *StreamedService) prepare(ctx context.Context, source *nexttrust.CandidateDeltaFixtureReader, in *nexttrust.CandidateScaleMemberWriterInput, edits []nexttrust.CandidateStreamedMemberEdit, stage *nextmemberlocal.StreamSession, signer signing.Signer) error {
	p, err := nexttrust.PrepareCandidateScaleMemberStreamedEdits(ctx, source, in, edits, stage, signer, s.creation, s.publication.Roots)
	if err != nil {
		return err
	}
	signed, err := nexttrust.SignCandidateStreamedIntent(ctx, source, in, p, stage, signer, s.creation, s.publication.Roots, s.intentLimit)
	if err != nil {
		return err
	}
	return stage.StageIntent(ctx, signed)
}

// Resume accepts no signer or new selection/input. Exact persisted
// signed intent supplies the original selection; a fresh explicit scope
// must independently authorize it. NoPending never starts Begin.
func (s *StreamedService) Resume(ctx context.Context, scope *ScopeContext) (*StreamOperationResult, error) {
	if s == nil {
		return nil, artifact.ErrInvalid
	}
	c, _, err := s.scope(scope)
	if err != nil {
		return nil, err
	}
	out := &StreamOperationResult{State: StreamReviewRequired}
	err = s.store.Run(ctx, func(stage *nextmemberlocal.StreamSession) error {
		_, err := stage.ReadIntent(ctx)
		if errors.Is(err, nextmemberlocal.ErrNoStreamIntent) {
			out.State = StreamNoPending
			return nil
		}
		if err != nil {
			return err
		}
		return s.publish(ctx, c, stage, out)
	})
	return out, err
}

func (s *StreamedService) publish(ctx context.Context, c *ScopeContext, stage *nextmemberlocal.StreamSession, out *StreamOperationResult) error {
	out.State = StreamReviewRequired
	result, err := s.pub.PublishStreamed(ctx, streamWriterAccess(c), stage, c.Bindings, c.Routes, c.MaxRoutes, s.creation, s.intentLimit)
	if result == nil {
		if err == nil {
			return artifact.ErrInvalid
		}
		return err
	}
	out.Locator = result.Locator
	switch {
	case result.State == nextfixtureoci.LocalMemberPublished && err == nil:
		out.State = StreamPublishedPendingRetained
	case result.State == nextfixtureoci.LocalMemberAlreadyPublished && err == nil:
		out.State = StreamAlreadyPublishedPendingRetained
	default:
		out.State = StreamPendingUnknown
		if err == nil {
			return artifact.ErrInvalid
		}
	}
	return err
}
