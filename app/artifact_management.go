package app

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/local"
	"github.com/opencontainers/go-digest"
)

// Only repeating the same explicit management request can resume it.
// Ordinary pushes never drain this spool. A new decision against new heads
// supersedes a previous attempt, including a fork the user has reviewed.
type controlAttempt struct {
	Selection string
	Request   artifact.Digest
	Parents   []artifact.Digest
	Root      artifact.Digest
	Draft     string
	Objects   []controlObject
}

const (
	managementRetryable = "retryable"
	managementPublished = "published"
	managementStale     = "stale"
)

// classifyManagement compares the saved parents with the current verified
// heads. Both lists are supplied in canonical order.
func classifyManagement(attempt *controlAttempt, heads []artifact.Digest) string {
	if len(heads) == 1 && heads[0] == attempt.Root {
		return managementPublished
	}
	if len(heads) != 0 && slices.Equal(attempt.Parents, heads) {
		return managementRetryable
	}
	return managementStale
}

func artifactManagementStatus(attempt *controlAttempt, selection string, heads []artifact.Digest) *ArtifactManagement {
	if attempt == nil || attempt.Selection != selection {
		return nil
	}
	return &ArtifactManagement{Control: hex.EncodeToString(attempt.Root[:]), State: classifyManagement(attempt, heads)}
}

type controlObject struct {
	Kind storage.Kind
	Rev  digest.Digest
}

type controlOutput struct {
	storage.Store
	objects []controlObject
}

func (out *controlOutput) Publish(ctx context.Context, o storage.Object) error {
	if err := out.Store.Publish(ctx, o); err != nil {
		return err
	}
	out.objects = append(out.objects, controlObject{Kind: o.Kind, Rev: o.Rev})
	return nil
}

func controlRequest(action string, args ...artifact.Digest) artifact.Digest {
	h := sha512.New384()
	h.Write([]byte(action))
	for _, arg := range args {
		h.Write(arg[:])
	}
	var id artifact.Digest
	h.Sum(id[:0])
	return id
}

type prepareControl func() (artifact.Digest, error)

func (a *App) changeControl(ctx context.Context, l ArtifactLocation, s *artifactSession, heads []artifact.Digest, request artifact.Digest, prepare prepareControl) (artifact.Digest, error) {
	attempt := s.pin.Management
	if attempt != nil && attempt.Selection != l.Selection() {
		return artifact.Digest{}, artifact.ErrConflict
	}
	if attempt != nil && len(heads) == 1 && heads[0] == attempt.Root && attempt.Request == request {
		return attempt.Root, a.acceptControl(ctx, l, s, attempt.Root)
	}
	if attempt == nil || !slices.Equal(attempt.Parents, heads) {
		var err error
		attempt, err = s.stageControl(ctx, l.Selection(), heads, request, prepare)
		if err != nil {
			return artifact.Digest{}, err
		}
		// prepare already verified these bytes under current rules.
		return attempt.Root, a.publishControlAttempt(ctx, l, s)
	}
	if attempt.Request != request {
		return artifact.Digest{}, artifact.ErrConflict
	}
	return attempt.Root, a.resumeControlAttempt(ctx, l, s)
}

func (s *artifactSession) stageControl(ctx context.Context, selection string, heads []artifact.Digest, request artifact.Digest, prepare prepareControl) (*controlAttempt, error) {
	draft, err := s.newDraft(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		if draft.lease != nil {
			draft.discard()
		}
	}()
	out := &controlOutput{Store: local.New(draft.dir)}
	s.repo.ControlStage = out
	root, err := prepare()
	s.repo.ControlStage = nil
	if err != nil {
		return nil, err
	}
	attempt := &controlAttempt{
		Selection: selection, Request: request, Parents: heads, Root: root,
		Draft: filepath.Base(draft.dir), Objects: out.objects,
	}
	s.pin.Management = attempt
	if err := s.savePin(ctx); err != nil {
		return nil, err
	}
	// The durable pin now owns the draft, even if the process stops here.
	err = draft.lease.Close()
	draft.lease = nil
	return attempt, err
}

func (p *controlAttempt) send(ctx context.Context, s *artifactSession) error {
	if !draftName(p.Draft) || len(p.Objects) == 0 {
		return artifact.ErrInvalid
	}
	stage := local.New(s.spool(p.Draft))
	for i, ref := range p.Objects {
		last := i == len(p.Objects)-1
		if !ref.Kind.ArtifactObject() || ref.Kind.ArtifactRoot() != last || storage.ValidateDigest(ref.Rev) != nil {
			return artifact.ErrInvalid
		}
		if last && (ref.Kind != storage.ArtifactControl || ref.Rev.Encoded() != hex.EncodeToString(p.Root[:])) {
			return artifact.ErrInvalid
		}
		raw, err := stage.FetchHead(ctx, ref.Kind, ref.Rev)
		if err != nil {
			return err
		}
		if storage.Sum(raw) != ref.Rev {
			return storage.ErrCorrupt
		}
		if err := s.repo.Store.Publish(ctx, storage.Object{Kind: ref.Kind, Rev: ref.Rev, Head: raw}); err != nil {
			return err
		}
	}
	return nil
}

// RetryArtifactControl resumes the exact operation shown by status. Reject a
// different parent set, even when the operator still has the same role.
func (a *App) RetryArtifactControl(ctx context.Context, l ArtifactLocation, confirmed string) (err error) {
	defer normalizeError(&err)
	var root artifact.Digest
	if err := parseArtifactSelection(confirmed, root[:]); err != nil {
		return err
	}
	s, err := a.localArtifactSession(ctx, l)
	if err != nil {
		return err
	}
	defer s.close()
	attempt := s.pin.Management
	if attempt == nil || attempt.Selection != l.Selection() || attempt.Root != root {
		return artifact.ErrConflict
	}
	return a.resumeControlAttempt(ctx, l, s)
}

func (a *App) resumeControlAttempt(ctx context.Context, l ArtifactLocation, s *artifactSession) error {
	graph, err := a.artifactBranches(ctx, l, s)
	if err != nil {
		return err
	}
	attempt, heads := s.pin.Management, graph.Heads()
	state := classifyManagement(attempt, heads)
	if state == managementStale {
		if len(heads) > 1 {
			return artifact.ErrControlFork
		}
		return artifact.ErrConflict
	}
	author, err := repository.DeviceAddress(s.device.Signer.Public())
	if err != nil {
		return err
	}
	if state == managementPublished {
		published, err := graph.Branch(attempt.Root)
		if err != nil {
			return err
		}
		if published.Author != author {
			return artifact.ErrAuthority
		}
		return a.acceptControl(ctx, l, s, attempt.Root)
	}
	if !draftName(attempt.Draft) || len(attempt.Objects) == 0 {
		return artifact.ErrInvalid
	}
	stage := local.New(s.spool(attempt.Draft))
	if err := s.repo.VerifyStagedControl(ctx, stage, graph, s.scope, attempt.Root, author); err != nil {
		return err
	}
	return a.publishControlAttempt(ctx, l, s)
}

func (a *App) publishControlAttempt(ctx context.Context, l ArtifactLocation, s *artifactSession) error {
	attempt := s.pin.Management
	if err := attempt.send(ctx, s); err != nil {
		return err
	}
	return a.acceptControl(ctx, l, s, attempt.Root)
}
