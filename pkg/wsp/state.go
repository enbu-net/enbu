package wsp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// State binds one ciphertext to the device that published it. The resource
// names what the ciphertext is (for example "secrets/prod"); it is a plain
// string so authorization can later be decided per resource by policy.
//
// States form a DAG: Parents are the revisions the author saw and merged. The
// first revision of a resource has no parents.
type State struct {
	Workspace  string           `cbor:"workspace"`
	Resource   string           `cbor:"resource"`
	Parents    []digest.Digest  `cbor:"parents"` // sorted, unique
	Control    digest.Digest    `cbor:"control"` // Control revision the author saw
	Ciphertext digest.Digest    `cbor:"ciphertext"`
	Keys       digest.Digest    `cbor:"keys"` // the key bundle whose key sealed the ciphertext
	Author     signing.DeviceID `cbor:"author"`
	CreatedAt  int64            `cbor:"created_at"` // unix seconds; display only, never used for ordering decisions
}

// VerifiedState is a State whose author and signature have been checked
// against the Control it names. Digest is the digest of the SignedState bytes,
// which is the revision's identity.
type VerifiedState struct {
	State
	Digest digest.Digest
}

// Scope is the storage listing bucket of the state's resource.
func (s *State) Scope() string { return storage.StateScope(s.Workspace, s.Resource) }

func (s *State) validate() error {
	if s.Workspace == "" || s.Resource == "" {
		return invalid("state has no workspace or resource")
	}
	if len(s.Parents) > MaxParents {
		return invalid("state has too many parents")
	}
	for i, p := range s.Parents {
		if err := validDigest(p); err != nil {
			return invalid("state parent: %v", err)
		}
		if i > 0 && s.Parents[i-1] >= p {
			return invalid("state parents must be sorted and unique")
		}
	}
	if err := validDigest(s.Control); err != nil {
		return invalid("state control: %v", err)
	}
	if err := validDigest(s.Ciphertext); err != nil {
		return invalid("state ciphertext: %v", err)
	}
	if err := validDigest(s.Keys); err != nil {
		return invalid("state keys: %v", err)
	}
	if err := s.Author.Validate(); err != nil {
		return invalid("state author: %v", err)
	}
	return nil
}

// MaxParents bounds how many heads one revision can merge.
const MaxParents = 64

// SignState signs s, whose Author must be signer, and returns the stored bytes.
func SignState(s State, signer signing.Signer) ([]byte, error) { //nolint:gocritic // hugeParam: signs a sorted copy, never the caller's value
	sortDigests(s.Parents)
	if err := s.validate(); err != nil {
		return nil, err
	}
	if signer.Public().DeviceID() != s.Author {
		return nil, invalid("signer is not the state author")
	}
	body, err := encMode.Marshal(s)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(signing.DomainState, body)
	if err != nil {
		return nil, err
	}
	return Signed{Body: body, Signature: sig}.Encode()
}

// VerifyRevision checks one stored revision of workspace and resource against
// the Control it names. The author must be a principal of that Control and the
// signature must verify under the key it lists; a member removed since still
// signed it validly. A State naming a Control the verified DAG does not hold
// cannot be checked. It returns ErrUnknownStateControl because anyone with
// storage write access can name an arbitrary Control. A hidden
// Control is detected by the Control checkpoint, a hidden State by the State checkpoint.
//
// It makes no claim about freshness or about whether the author is a member
// now; see AuthorIsCurrent for revisions that become the head.
func VerifyRevision(view *ControlView, workspace, resource string, rev digest.Digest, blob []byte) (*VerifiedState, error) {
	if digest.FromBytes(blob) != rev {
		return nil, invalid("state does not match its revision %s", rev)
	}
	signed, err := DecodeSigned(blob)
	if err != nil {
		return nil, err
	}
	var s State
	if err := decodeCanonical(signed.Body, &s); err != nil {
		return nil, err
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	if s.Workspace != workspace || s.Resource != resource {
		return nil, invalid("state is for %s/%s, not %s/%s", s.Workspace, s.Resource, workspace, resource)
	}
	written, ok := view.Get(s.Control)
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownStateControl, s.Control)
	}
	author, ok := written.Principal(s.Author)
	if !ok {
		return nil, invalid("state author %s is not a principal of the control it names", s.Author)
	}
	if err := signing.Verify(author.Signing, signing.DomainState, signed.Body, signed.Signature); err != nil {
		return nil, invalid("state signature: %v", err)
	}
	return &VerifiedState{State: s, Digest: rev}, nil
}

// AuthorIsCurrent reports whether the author of st is still a principal of the
// current Control. A revision may only be the head of a resource, and so be read
// as the current value, while its author has remained a member. Rejoining
// must not revive an unaccepted revision signed before removal.
func AuthorIsCurrent(view *ControlView, head *Verified, st *VerifiedState) error {
	if _, ok := head.Principal(st.Author); !ok {
		return invalid("state author %s is no longer a principal of the workspace", st.Author)
	}
	if !view.MembershipUnbroken(head.Digest, st.Control, st.Author) {
		return invalid("state author %s was removed after the control it names", st.Author)
	}
	return nil
}

// StateView is the verified revision DAG of one resource as storage shows it.
type StateView struct {
	Graph       *Graph
	States      map[digest.Digest]*VerifiedState
	Heads       []*VerifiedState // sorted by digest
	Skipped     int              // listed revisions that failed to fetch or verify
	Unavailable []digest.Digest  // revisions whose metadata storage could not produce
	// Compacted is what verified compaction records say about the view. The
	// caller fills it in when the view lacks something (see LoadCompactions).
	Compacted Compacted
}

// MissingParents lists the parents revisions name that are neither in the view
// nor removed by a compaction.
func (sv *StateView) MissingParents() []digest.Digest {
	var out []digest.Digest
	for _, d := range sv.Graph.Missing() {
		if !sv.Compacted.Excuses(d) {
			out = append(out, d)
		}
	}
	return out
}

// StateResource reads the workspace and resource a stored state names, without
// verifying anything. The answer is untrusted; it only tells a caller that
// found a revision by listing storage which resource to verify it against.
func StateResource(blob []byte) (workspace, resource string, err error) {
	signed, err := DecodeSigned(blob)
	if err != nil {
		return "", "", err
	}
	var s State
	if err := decodeCanonical(signed.Body, &s); err != nil {
		return "", "", err
	}
	if err := s.validate(); err != nil {
		return "", "", err
	}
	return s.Workspace, s.Resource, nil
}

// LoadStates reads the head of every revision of a resource that storage lists,
// plus any ancestors the listing missed, and verifies each against the Control
// DAG. It never transfers a ciphertext: the DAG needs only the heads, and a
// ciphertext is read (OpenCiphertext) for the few revisions whose content is used.
// Revisions that are damaged or unauthorized carry no authority and are skipped.
// also lists revisions to include even if the listing does not show them.
// A revision naming a parent storage cannot produce leaves the view incomplete,
// which the caller sees as Graph.Missing.
func LoadStates(ctx context.Context, store storage.Store, view *ControlView, workspace, resource string, also ...digest.Digest) (*StateView, error) {
	scope := storage.StateScope(workspace, resource)
	revs, err := store.Discover(ctx, storage.KindState, scope)
	if err != nil {
		return nil, err
	}
	if len(revs) > view.limits.revisions() {
		return nil, invalid("resource has too many revisions")
	}
	var key [32]byte
	if view.memo != nil {
		key = stateKey(view.memoKey, workspace, resource, revs, also)
		if sv, ok := view.memo.state(key); ok {
			return sv.fresh(), nil
		}
	}
	sv, err := loadStates(ctx, store, view, workspace, resource, scope, revs, also)
	if err != nil {
		return nil, err
	}
	// A view missing revisions storage failed to produce is not remembered:
	// the next read asks storage again.
	if view.memo != nil && sv.Skipped == 0 && len(sv.Unavailable) == 0 {
		view.memo.putState(key, sv.fresh())
	}
	return sv, nil
}

// fresh copies the view as the loader left it: callers fill in Compacted from
// the compaction records they list at the time, and a remembered view must not
// carry what an earlier caller saw. The graph and verified states are shared;
// nothing changes them after loading.
func (sv *StateView) fresh() *StateView {
	out := *sv
	out.Heads = slices.Clone(sv.Heads)
	out.Unavailable = slices.Clone(sv.Unavailable)
	out.Compacted = Compacted{}
	return &out
}

// loadStates is LoadStates on the revisions revs storage listed.
func loadStates(ctx context.Context, store storage.Store, view *ControlView, workspace, resource, scope string, revs, also []digest.Digest) (*StateView, error) {
	l := stateLoader{
		view: view, workspace: workspace, resource: resource, tried: map[digest.Digest]bool{},
		sv: &StateView{Graph: NewGraph(), States: map[digest.Digest]*VerifiedState{}},
	}
	// also names revisions the caller knows exist, such as one it just published
	// that a stale listing may not show yet.
	l.queue = append(append([]digest.Digest(nil), revs...), also...)
	for len(l.queue) > 0 {
		batch, err := l.next()
		if err != nil {
			return nil, err
		}
		fetched, err := prefetchHeads(ctx, store, scope, batch)
		if err != nil {
			return nil, err
		}
		for _, rev := range batch {
			if err := l.accept(rev, fetched[rev]); err != nil {
				return nil, err
			}
		}
	}
	for _, d := range l.sv.Graph.Heads() {
		l.sv.Heads = append(l.sv.Heads, l.sv.States[d])
	}
	return l.sv, nil
}

// stateLoader walks a resource's revisions from the listed ones to their
// ancestors, a batch of head fetches at a time.
type stateLoader struct {
	view                *ControlView
	workspace, resource string
	sv                  *StateView
	queue               []digest.Digest
	tried               map[digest.Digest]bool
	totalBytes          int
}

// next takes the next batch of revisions not tried yet off the queue.
func (l *stateLoader) next() ([]digest.Digest, error) {
	batch := make([]digest.Digest, 0, headFetches)
	for len(l.queue) > 0 && len(batch) < headFetches {
		rev := l.queue[0]
		l.queue = l.queue[1:]
		if l.tried[rev] {
			continue
		}
		l.tried[rev] = true
		if len(l.tried) > l.view.limits.revisions() {
			return nil, invalid("resource has too many revisions")
		}
		batch = append(batch, rev)
	}
	return batch, nil
}

// accept verifies one fetched head and queues its parents. A head storage
// lost or damaged, or one that does not verify, is skipped.
func (l *stateLoader) accept(rev digest.Digest, f fetchedHead) error {
	if errors.Is(f.err, storage.ErrNotFound) || errors.Is(f.err, storage.ErrCorrupt) {
		l.sv.Unavailable = append(l.sv.Unavailable, rev)
		l.sv.Skipped++
		return nil
	}
	if len(f.head) > l.view.limits.stateBytes()-l.totalBytes {
		return invalid("resource metadata exceeds the read budget")
	}
	l.totalBytes += len(f.head)
	st, err := VerifyRevision(l.view, l.workspace, l.resource, rev, f.head)
	if err != nil {
		l.sv.Skipped++
		return nil //nolint:nilerr // a revision that does not verify carries no authority.
	}
	l.sv.States[rev] = st
	l.sv.Graph.Add(rev, st.Parents)
	l.queue = append(l.queue, st.Parents...)
	return nil
}

// With returns a copy of the view that also holds st, such as a revision the
// caller just published on top of it. sv may be nil for a resource that had no
// revision yet.
func (sv *StateView) With(st *VerifiedState) *StateView {
	out := &StateView{Graph: NewGraph(), States: map[digest.Digest]*VerifiedState{}}
	if sv != nil {
		for d, v := range sv.States {
			out.States[d] = v
			out.Graph.Add(d, v.Parents)
		}
		for _, d := range sv.Unavailable {
			if d != st.Digest {
				out.Unavailable = append(out.Unavailable, d)
			}
		}
		out.Skipped = sv.Skipped
		out.Compacted = sv.Compacted
	}
	out.States[st.Digest] = st
	out.Graph.Add(st.Digest, st.Parents)
	for _, d := range out.Graph.Heads() {
		out.Heads = append(out.Heads, out.States[d])
	}
	return out
}

// MaxCiphertextBytes bounds one revision's ciphertext.
const MaxCiphertextBytes = storage.MaxPayloadBytes

// ReadCiphertext reads the ciphertext of a verified revision and checks it is
// the one the signed State names. It is attached to the revision as its only
// blob; anything else storage holds there is refused.
func ReadCiphertext(ctx context.Context, store storage.Store, st *VerifiedState) ([]byte, error) {
	data, err := storage.ReadPayload(ctx, store, storage.KindState, st.Scope(), st.Digest, MaxCiphertextBytes)
	if err != nil {
		return nil, err
	}
	if digest.FromBytes(data) != st.Ciphertext {
		return nil, fmt.Errorf("%w: ciphertext does not match the signed state", storage.ErrCorrupt)
	}
	return data, nil
}
