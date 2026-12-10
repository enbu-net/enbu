package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// errNotAwaitingReview refuses a review of a revision every device reads,
// or one gone.
func errNotAwaitingReview() error {
	return apperr.New(apperr.CodeConflict, "the revision is no longer awaiting review", nil)
}

type RemovalReview struct {
	Diff     Diff     `json:"diff"`
	Baseline string   `json:"baseline"`
	Kept     []string `json:"kept"`
}

// ReviewRemovedRevision previews the merge of a verified, set-aside revision
// with current heads. An admin can publish the merge directly so the recovery
// is independent of any readers updating their local checkpoints.
func (a *App) ReviewRemovedRevision(ctx context.Context, env, revision, baseline string) (_ *RemovalReview, err error) {
	defer apperr.NormalizeInto(&err)
	d, err := digest.Parse(revision)
	if err != nil || d.Algorithm() != digest.SHA384 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "a full SHA-384 revision digest is required", nil)
	}
	s, resource, err := a.openReviewResource(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := s.require(policy.HistoryCompact, policy.Target{Env: resource}, "only a workspace admin can review set-aside revisions"); err != nil {
		return nil, err
	}
	view, err := s.loadResource(ctx, resource)
	if err != nil {
		return nil, err
	}
	heads, err := s.trustedHeads(view)
	if err != nil {
		return nil, err
	}
	if err := s.awaitingReview(view, heads, d); err != nil {
		return nil, err
	}
	version := digest.SHA384.FromString(strings.Join(append([]string{s.head.Digest.String(), d.String()}, headNames((&resourceRead{heads: heads}).parents())...), "\n")).String()
	if baseline != "" && baseline != version {
		return nil, apperr.New(apperr.CodeRecoveryPreviewChanged, "the revision's recovery preview is out of date", nil)
	}
	var current environment.Content
	if len(heads) != 0 {
		read, err := s.mergeResourceHeads(ctx, resource, view, heads, nil)
		if err != nil {
			return nil, err
		}
		if err := conflictError(read.conflicts); err != nil {
			return nil, err
		}
		current = read.content
	}
	// Heads already covered by the reviewed revision are ancestors, so the
	// regular merge should not compare their older values as separate branches.
	ancestors := view.Graph.Ancestors(d)
	reviewHeads := slices.DeleteFunc(slices.Clone(heads), func(h *wsp.VerifiedState) bool {
		return ancestors[h.Digest]
	})
	merged, err := s.mergeResourceHeads(ctx, resource, view, append(reviewHeads, view.States[d]), nil)
	if err != nil {
		return nil, err
	}
	kept := keepCurrent(merged, current)
	output := merged.content.Output()
	if baseline != "" {
		if err := s.applyReview(ctx, resource, d, heads, merged); err != nil {
			return nil, err
		}
	}
	return &RemovalReview{Diff: *diffContent((current.Body()).Display(output), (merged.content.Body()).Display(output)), Baseline: version, Kept: kept}, nil
}

// applyReview writes merged, the reviewed revision merged into the heads the
// preview named, once they are still the heads.
func (s *session) applyReview(ctx context.Context, resource string, d digest.Digest, heads []*wsp.VerifiedState, merged *resourceRead) error {
	// A concurrent change after this point is merged as a separate write.
	// Confirm the preview still names the current heads immediately before writing.
	latest, err := s.loadResource(ctx, resource, d)
	if err != nil {
		return err
	}
	trusted, err := s.trustedHeads(latest)
	if err != nil {
		return err
	}
	if !sameHeads(heads, trusted) ||
		!slices.ContainsFunc(latest.Heads, func(head *wsp.VerifiedState) bool { return head.Digest == d }) {
		return apperr.New(apperr.CodeRecoveryPreviewChanged, "the revision's recovery preview is out of date", nil)
	}
	// The normal write fence checks Control again before publishing. A
	// role change during the review requires reopening with the new Control.
	st, err := s.writeState(ctx, resource, merged.content, merged.parents())
	if errors.Is(err, errControlMoved) {
		return apperr.Wrap(apperr.CodeRecoveryPreviewChanged, "workspace members changed during recovery", err, nil)
	}
	if err != nil {
		return err
	}
	err = s.acceptPublished(ctx, resource, st, nil)
	if errors.Is(err, errStranded) {
		return apperr.Wrap(apperr.CodeRecoveryPreviewChanged, "history was compacted during recovery", err, nil)
	}
	return err
}

// keepCurrent gives every key the merge left in conflict its current value, and
// returns the keys as a person reads them. Variables are lines of their
// key-value files, so this works on them laid out as keys.
func keepCurrent(merged *resourceRead, current environment.Content) []string {
	exploded, explodedCurrent := environment.Explode(merged.content), environment.Explode(current)
	kept := make([]string, 0, len(merged.conflicts))
	for _, conflict := range merged.conflicts {
		key := conflict.Key
		if layout := environment.LayoutFor(key, []map[string]string{exploded, explodedCurrent}); layout != "" {
			key = layout
		}
		kept = append(kept, environment.DisplayKey(conflict.Key))
		if value, present := explodedCurrent[key]; present {
			exploded[key] = value
		}
	}
	merged.content, _ = environment.Implode(exploded, nil, nil)
	return kept
}

func (a *App) openReviewResource(ctx context.Context, env string) (*session, string, error) {
	if id, raw := strings.CutPrefix(env, "secrets/"); raw {
		if !environment.ValidName(id) {
			return nil, "", apperr.New(apperr.CodeInvalidArgument, "invalid environment resource", nil)
		}
		s, err := a.openSession(ctx)
		return s, env, err
	}
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, "", err
	}
	resource := s.resource(resolved.Name)
	return s, resource, nil
}

// awaitingReview refuses d unless it is a head of view every device sets
// aside because its author was removed or lost the right to write it since.
func (s *session) awaitingReview(view *wsp.StateView, heads []*wsp.VerifiedState, d digest.Digest) error {
	if !slices.ContainsFunc(view.Heads, func(head *wsp.VerifiedState) bool { return head.Digest == d }) ||
		historyStates(view, heads)[d] != nil || !view.Compacted.AboveFloors(view.Graph, d) {
		return errNotAwaitingReview()
	}
	current, err := s.headCurrent(view.States[d])
	if err != nil {
		return err
	}
	if current {
		return errNotAwaitingReview()
	}
	return nil
}
