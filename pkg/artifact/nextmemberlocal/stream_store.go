package nextmemberlocal

import (
	"context"
	"errors"
	"os"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const streamLockName = "next-candidate-stream-member.lock"
const streamIntentName = "next-candidate-stream-member-intent.cbor"
const streamCleanupName = "next-candidate-stream-member-cleanup.cbor"
const streamPackPrefix = "next-candidate-stream-pack-"
const streamDirectoryScanLimit = 8192

var ErrNoStreamIntent = errors.New("no candidate streamed member intent")
var ErrStreamCleanupWitness = errors.New("candidate streamed cleanup witness prevents new or ordinary pending operations")
var ErrNoStreamCleanupWitness = errors.New("no candidate streamed cleanup witness")
var ErrStreamStageConflict = errors.New("different exact streamed intent or immutable Pack conflict")
var ErrStreamStageBoundary = errors.New("candidate streamed stage requires regular rooted files and active lock")
var ErrStreamStageBudget = errors.New("candidate streamed local storage budget exceeded")

// StreamBudget is an explicit local resource cap, not a protocol
// cardinality. MaxStorageBytes covers managed Packs, compact intent
// and any abandoned atomic temporary in this dedicated directory.
type StreamBudget struct {
	MaxPacks, MaxPackBytes, MaxIntentBytes int
	MaxStorageBytes                        uint64
}

func (b StreamBudget) valid() bool {
	return b.MaxPacks >= 0 && b.MaxPacks <= 4096 && b.MaxPackBytes > 0 && b.MaxPackBytes <= int(nextwire.MaterialChunkBytes)+512 && b.MaxIntentBytes > 0 && b.MaxIntentBytes <= nexttrust.MaxCandidateMemberPendingBytes && b.MaxStorageBytes > 0 && b.MaxStorageBytes <= 64<<30
}

// StreamStore is a separate local candidate-only namespace. This never
// opens authority or buffered member pending files, network or keys.
type StreamStore struct {
	root   *os.Root
	budget StreamBudget
	clock  clock.Clock
}

func OpenStreamStore(directory string, b StreamBudget) (*StreamStore, error) {
	if directory == "" || !b.valid() {
		return nil, artifact.ErrInvalid
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	return &StreamStore{root: root, budget: b, clock: clock.New()}, nil
}
func (s *StreamStore) Close() error { return s.root.Close() }

type StreamSession struct {
	mu     sync.Mutex
	active bool
	root   *os.Root
	lock   *fsutil.Lock
	budget StreamBudget
	usage  streamUsage
}

func (s *StreamStore) lock(ctx context.Context) (*fsutil.Lock, error) {
	info, err := s.root.Lstat(streamLockName)
	if err == nil && !info.Mode().IsRegular() {
		return nil, ErrStreamStageBoundary
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	lock, err := fsutil.LockFileContext(ctx, s.clock, s.root, streamLockName)
	if err != nil {
		return nil, err
	}
	if err = checkStreamLock(s.root, lock); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return lock, nil
}
func checkStreamLock(root *os.Root, l *fsutil.Lock) error {
	ok, err := l.MatchesRegularFile(root, streamLockName)
	if errors.Is(err, os.ErrNotExist) || err == nil && !ok {
		return ErrStreamStageBoundary
	}
	return err
}

// Run holds one stable lock across caller's local staging, optional
// verified intent commit and read-back. Retained session capabilities
// fail closed after callback. No completion/cleanup API in this slice.
func (s *StreamStore) Run(ctx context.Context, work func(*StreamSession) error) error {
	if s == nil || s.root == nil || work == nil {
		return artifact.ErrInvalid
	}
	lock, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	usage, err := scanStreamStorage(s.root, s.budget)
	if err != nil {
		return err
	}
	session := &StreamSession{root: s.root, lock: lock, budget: s.budget, usage: usage, active: true}
	defer func() { session.mu.Lock(); session.active = false; session.mu.Unlock() }()
	return work(session)
}
func (s *StreamSession) check(ctx context.Context) error {
	if !s.active {
		return ErrStreamStageBoundary
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return checkStreamLock(s.root, s.lock)
}
