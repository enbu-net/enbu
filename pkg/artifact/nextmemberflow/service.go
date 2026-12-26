// Package nextmemberflow is explicit candidate-only composition of
// actual own-member signing, local pending storage and literal-loopback
// immutable publication. No authority pin or installed app default.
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

type MemberOperationState uint8

const (
	MemberCompleted MemberOperationState = iota + 1
	MemberPendingUnknown
	MemberReviewRequired
	MemberConflict
	MemberNoPending
	MemberStageUncertain
)

type MemberOperationResult struct {
	State MemberOperationState
	// Low-level service result only. Future UI must not expose
	// physical locator/internal references without a typed projection.
	Locator  nexttrust.CandidateFixtureLocator
	Versions []nextwire.VersionID
}

type ScopeContext struct {
	Access    *nexttrust.CandidateScaleMemberPublicationAccess
	Bindings  []nexttrust.CandidateOCIRootBinding
	Routes    []nexttrust.CandidateDeltaControlBinding
	MaxRoutes int
}
type BeginRequest struct {
	Scope    *ScopeContext
	Selected []nexttrust.CandidateFixtureLocator
	Edits    []nexttrust.CandidateMemberEdit
}
type Service struct {
	store               *nextmemberlocal.Store
	pub                 *nextfixtureoci.LocalScaleMemberPublisher
	host, control, data string
	publication         nextfixtureoci.LocalFixturePublicationBudget
	creation            nexttrust.CandidateCreationBudget
	maxPendingBytes     int
}

func New(store *nextmemberlocal.Store, host, control, data string, pub nextfixtureoci.LocalFixturePublicationBudget, b nexttrust.CandidateCreationBudget, maxPendingBytes int) (*Service, error) {
	if store == nil || maxPendingBytes <= 0 || maxPendingBytes > nexttrust.MaxCandidateMemberPendingBytes {
		return nil, artifact.ErrInvalid
	}
	p, err := nextfixtureoci.NewLocalScaleMemberPublisher(host, control, data, pub)
	if err != nil {
		return nil, err
	}
	return &Service{store: store, pub: p, host: host, control: control, data: data, publication: pub, creation: b, maxPendingBytes: maxPendingBytes}, nil
}

type memberAttempt struct {
	plan        *nexttrust.PreparedScaleMemberPublication
	restoring   bool
	staged      bool // verified stage/readback, or exact existing raw
	publication *nextfixtureoci.LocalMemberPublicationResult
}

func (s *Service) Begin(ctx context.Context, req *BeginRequest, signer signing.Signer) (*MemberOperationResult, error) {
	if s == nil || req == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	c, source, err := s.snapshotContext(req.Scope)
	if err != nil {
		return nil, err
	}
	a := c.Access
	if len(req.Selected) > 4096 || len(req.Selected) >= s.creation.Fixture.Replay.MaxCommits || len(req.Edits) > 4096 || len(req.Edits) > s.creation.Fixture.Replay.MaxVersions || len(req.Edits) > s.creation.Fixture.Payload.MaxItems {
		return nil, nextwire.ErrPayloadBudget
	}
	in := &nexttrust.CandidateScaleMemberWriterInput{Genesis: a.Genesis, Root: a.Root, Grant: a.Grant, Witness: a.Witness, Expected: a.Expected, Device: a.Device, Identity: a.Identity, Selected: slices.Clone(req.Selected), Edits: req.Edits}
	attempt := &memberAttempt{}
	err = s.store.RunNew(ctx, func() (*nexttrust.VerifiedCandidateMemberPending, error) {
		p, err := nexttrust.PrepareCandidateScaleMemberPublication(ctx, source, in, signer, s.creation)
		if err != nil {
			return nil, err
		}
		pending, err := nexttrust.SignCandidateMemberPending(ctx, source, a, p, signer, s.creation, s.maxPendingBytes)
		if err != nil {
			return nil, err
		}
		attempt.plan = p
		return pending, nil
	}, s.publish(ctx, c, attempt))
	return memberAttemptResult(attempt, err)
}

// Resume accepts no signer or new edits. It uses exactly the persisted
// member's signed original data and independently established current
// public witness/own identity. Missing/stale/unknown never starts Begin.
func (s *Service) Resume(ctx context.Context, in *ScopeContext) (*MemberOperationResult, error) {
	if s == nil {
		return nil, artifact.ErrInvalid
	}
	c, source, err := s.snapshotContext(in)
	if err != nil {
		return nil, err
	}
	attempt := &memberAttempt{}
	err = s.store.RunPending(ctx, func(raw []byte) (*nexttrust.VerifiedCandidateMemberPending, error) {
		attempt.restoring = true
		pending, err := nexttrust.RecoverCandidateMemberPending(ctx, source, c.Access, raw, s.creation, s.maxPendingBytes)
		if err != nil {
			return nil, err
		}
		attempt.plan, err = pending.Prepared()
		if err != nil {
			return nil, err
		}
		return pending, nil
	}, s.publish(ctx, c, attempt))
	return memberAttemptResult(attempt, err)
}

func (s *Service) snapshotContext(in *ScopeContext) (*ScopeContext, *nexttrust.CandidateDeltaFixtureReader, error) {
	if in == nil || in.Access == nil {
		return nil, nil, artifact.ErrInvalid
	}
	if len(in.Bindings) > s.publication.Roots.MaxRoots {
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
	r, err := s.reader(out, out.Bindings)
	return out, r, err
}
func (s *Service) reader(c *ScopeContext, bindings []nexttrust.CandidateOCIRootBinding) (*nexttrust.CandidateDeltaFixtureReader, error) {
	o, err := nextfixtureoci.NewLocalReader(s.host, s.control, s.data, bindings, s.publication.Roots)
	if err != nil {
		return nil, err
	}
	return nexttrust.NewCandidateDeltaFixtureReader(o, c.Routes, c.MaxRoutes)
}

func (s *Service) publish(ctx context.Context, c *ScopeContext, attempt *memberAttempt) nextmemberlocal.PublishOperation {
	return func(pending *nexttrust.VerifiedCandidateMemberPending) (*nexttrust.VerifiedMemberPendingCompletion, error) {
		attempt.staged = true
		p, err := pending.Prepared()
		if err != nil {
			return nil, err
		}
		attempt.plan = p
		attempt.publication, err = s.pub.Publish(ctx, c.Access, p, c.Bindings, c.Routes, c.MaxRoutes, s.creation)
		if err != nil {
			return nil, err
		}
		if attempt.publication == nil || attempt.publication.State != nextfixtureoci.LocalMemberPublished && attempt.publication.State != nextfixtureoci.LocalMemberAlreadyPublished {
			return nil, artifact.ErrInvalid
		}
		bindings, err := s.readbackBindings(c, p)
		if err != nil {
			return nil, err
		}
		// A genuinely fresh operation re-reads exact physical publication
		// and member intent before cleanup. Publisher's status alone is
		// not a file-removal proof.
		reader, err := s.reader(c, bindings)
		if err != nil {
			return nil, err
		}
		return nexttrust.VerifyMemberPendingCompletion(ctx, reader, c.Access, pending, s.creation)
	}
}
func (s *Service) readbackBindings(c *ScopeContext, p *nexttrust.PreparedScaleMemberPublication) ([]nexttrust.CandidateOCIRootBinding, error) {
	bundle, loc, err := p.PublicationBundle()
	if err != nil {
		return nil, err
	}
	root, err := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, s.publication.Roots)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(c.Bindings)
	for i := range out {
		if out[i].Locator.Root == loc.Root {
			if out[i] != root.Binding {
				return nil, nexttrust.ErrReference
			}
			return out, nil
		}
	}
	return append(out, root.Binding), nil
}

func memberAttemptResult(a *memberAttempt, err error) (*MemberOperationResult, error) {
	var state MemberOperationState
	switch {
	case err == nil:
		state = MemberCompleted
	case a.staged && a.publication != nil:
		// Any actual write/readback/cleanup uncertainty retains
		// signed pending or must be resolved by same exact retry.
		state = MemberPendingUnknown
	case a.staged || a.restoring:
		state = MemberReviewRequired
	case errors.Is(err, nextmemberlocal.ErrMemberPendingConflict):
		state = MemberConflict
	case errors.Is(err, nextmemberlocal.ErrNoMemberPending):
		return &MemberOperationResult{State: MemberNoPending}, nil
	case a.plan != nil:
		// Stage error before publish callback: never claim absence or
		// persistence based solely on interrupted local operation.
		state = MemberStageUncertain
	default:
		return nil, err
	}
	out := &MemberOperationResult{State: state}
	if a.plan != nil {
		loc, e := a.plan.Locator()
		if e != nil {
			return nil, errors.Join(err, e)
		}
		out.Locator = loc
		out.Versions, e = a.plan.Versions()
		if e != nil {
			return nil, errors.Join(err, e)
		}
	}
	return out, err
}
