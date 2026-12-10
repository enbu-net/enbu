package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// errControlMoved means the member list changed after the session verified it,
// or the Control moved the workspace to other storage. Controls that
// change only the compactions do not move it; a removal undone by a later
// approval does. The caller reopens the session, which follows a move and so
// carries along what this one published, and tries again.
var errControlMoved = errors.New("workspace members changed while writing")

// controlUnchanged loads the Control DAG again just before and after
// publishing. Encrypting for a recipient set that has since changed would hand
// new ciphertext to someone who was removed in the meantime, and leave a head
// that someone approved in the meantime cannot read.
func (s *session) controlUnchanged(ctx context.Context) error {
	view, err := s.app.Limits.Protocol.LoadControlWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace, digest.Digest(s.cfg.ControlGenesis), nil)
	if err != nil {
		return wspError(err)
	}
	if !view.SameMembersSince(s.head.Digest) || slices.ContainsFunc(view.Heads, s.movesStorage) || slices.ContainsFunc(view.Heads, s.namesSuccessor) {
		return errControlMoved
	}
	return nil
}

// controlAdvanced reports whether the Control head is no longer the one the
// session opened on, for any change: a compaction record listed by a newer
// Control may excuse what looked like a rollback in this session.
func (s *session) controlAdvanced(ctx context.Context) bool {
	view, err := s.app.Limits.Protocol.LoadControlWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace, digest.Digest(s.cfg.ControlGenesis), nil)
	if err != nil {
		return false
	}
	return len(view.Heads) != 1 || view.Heads[0].Digest != s.head.Digest
}

// namesSuccessor reports whether head names a workspace founded again that
// the session's head did not: a revision published here after the admin
// carried the content there would stay behind (moveWrite).
func (s *session) namesSuccessor(head *wsp.Verified) bool {
	var was *wsp.Successor
	if s.head != nil {
		was = s.head.Successor
	}
	return head.Successor != nil && !sameSuccessorAs(head.Successor, was)
}

// movesStorage reports whether head moved the workspace to storage other
// than the session's head names: a revision published here after the move
// would stay behind in the old storage, where devices that followed it no
// longer look. A successor (RefoundWorkspace) is another workspace, whose
// follow carries content rather than revisions, so it is not one.
func (s *session) movesStorage(head *wsp.Verified) bool {
	return head.Storage != s.head.Storage
}

// writeState encrypts content with the resource key of the verified readers
// (writeKeys) and publishes a
// revision that merges parents. Storage has no compare-and-swap, so publishing
// never replaces anything: a concurrent writer's revision stays beside this one
// and the next reader merges them. The revision is returned once it is
// published, even when the error says members changed meanwhile.
func (s *session) writeState(ctx context.Context, resource string, content environment.Content, parents []digest.Digest) (*wsp.VerifiedState, error) {
	if err := s.requireWrite(resource); err != nil {
		return nil, err
	}
	return s.publishState(ctx, resource, content, parents)
}

// publishState is writeState without the policy check, which readers repeat
// on every revision they accept.
func (s *session) publishState(ctx context.Context, resource string, content environment.Content, parents []digest.Digest) (*wsp.VerifiedState, error) {
	if err := content.CheckFiles(""); err != nil {
		return nil, err
	}
	keys, ciphertext, err := s.seal(ctx, resource, content.Encode())
	if err != nil {
		return nil, err
	}
	if err := s.controlUnchanged(ctx); err != nil {
		return nil, err
	}
	next := wsp.State{Workspace: s.workspace, Resource: resource, Parents: parents, Control: s.head.Digest,
		Ciphertext: digest.SHA384.FromBytes(ciphertext), Keys: keys.Digest, Author: s.self(), CreatedAt: s.app.now().Unix()}
	blob, err := wsp.SignState(next, s.signer)
	if err != nil {
		return nil, err
	}
	rev := digest.SHA384.FromBytes(blob)
	// Verify what we are about to publish before it becomes public.
	st, err := wsp.VerifyRevision(s.view, s.workspace, resource, rev, blob)
	if err != nil {
		return nil, err
	}
	obj := storage.Object{Kind: storage.KindState, Scope: next.Scope(), Rev: rev, Head: blob, Payload: ciphertext}
	if err := s.store.Publish(ctx, obj); err != nil {
		return nil, fmt.Errorf("saving the encrypted revision: %w", storageError(err))
	}
	if strings.HasPrefix(resource, environment.ResourcePrefix) {
		s.rememberName(resource, []digest.Digest{rev}, content.Name(), content.Deleted())
	}
	// Members may have changed while we were publishing. The revision stays, and
	// the caller publishes again for the new recipient set on top of it.
	if err := s.controlUnchanged(ctx); err != nil {
		return st, err
	}
	return st, nil
}

// acceptPublished checks storage again before advancing the checkpoint: a
// revision accepted before publishing must not disappear during the write.
//
// A compaction that read the heads before st was published may be deleting
// what st was built on. The Control listing its record comes before the
// deletions, so a revision below its floor reports errStranded, and the caller
// writes again on top of the floor instead of acknowledging a write readers
// will set aside.
func (s *session) acceptPublished(ctx context.Context, resource string, st *wsp.VerifiedState, stranded map[digest.Digest]bool) error {
	for attempt := 0; ; attempt++ {
		sv, err := s.loadResource(ctx, resource, st.Digest)
		if err != nil {
			return err
		}
		if sv.Compacted.Removed == nil {
			records, err := s.compactions(ctx, resource)
			if err != nil {
				return err
			}
			sv.Compacted = wsp.Compute(records, sv.Graph)
		}
		err = s.acceptView(ctx, resource, sv, stranded)
		if err == nil && !sv.Compacted.AboveFloors(sv.Graph, st.Digest) {
			return errStranded
		}
		if !errors.Is(err, wsp.ErrRollback) || attempt == acceptedRetries {
			return wspError(err)
		}
	}
}

// errStranded is a published revision below a compaction floor.
var errStranded = errors.New("the published revision was built on history a compaction removes")

// acceptView makes the heads this device trusts in sv its checkpoint; stranded
// are revisions a write set aside (trustedHeadsExcept).
func (s *session) acceptView(ctx context.Context, resource string, sv *wsp.StateView, stranded map[digest.Digest]bool) error {
	heads, err := s.trustedHeadsExcept(sv, stranded)
	if err != nil {
		return err
	}
	digests := make([]digest.Digest, len(heads))
	for i, h := range heads {
		digests[i] = h.Digest
	}
	return s.cps.AcceptStates(ctx, resource, sv.Graph, sv.Compacted.Excuses, digests, s.head.Digest)
}
