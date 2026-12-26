package nextmemberlocal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

type streamUsage struct {
	packs int
	bytes uint64
}

func streamPackName(id nextwire.ObjectID) string { return streamPackPrefix + hex.EncodeToString(id[:]) }
func streamPackNameValid(name string) bool {
	suffix := strings.TrimPrefix(name, streamPackPrefix)
	if len(suffix) != 64 {
		return false
	}
	raw, err := hex.DecodeString(suffix)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == suffix
}
func scanStreamStorage(root *os.Root, b StreamBudget) (streamUsage, error) {
	f, err := root.Open(".")
	if err != nil {
		return streamUsage{}, err
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(streamDirectoryScanLimit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return streamUsage{}, err
	}
	if len(entries) > streamDirectoryScanLimit {
		return streamUsage{}, ErrStreamStageBudget
	}
	var used streamUsage
	var pending, marker bool
	for _, entry := range entries {
		name := entry.Name()
		pack := strings.HasPrefix(name, streamPackPrefix)
		if !pack && name != streamIntentName && name != streamCleanupName && !strings.HasPrefix(name, fsutil.TempPrefix) {
			continue
		}
		if pack && !streamPackNameValid(name) {
			return streamUsage{}, ErrStreamStageBoundary
		}
		info, err := entry.Info()
		if err != nil {
			return streamUsage{}, err
		}
		if name == streamIntentName {
			pending = true
		}
		if name == streamCleanupName {
			marker = true
		}
		if pending && marker {
			return streamUsage{}, ErrStreamStageConflict
		}
		if err := chargeStreamStorage(&used, b, name, pack, info); err != nil {
			return streamUsage{}, err
		}
	}
	return used, nil
}

func chargeStreamStorage(used *streamUsage, b StreamBudget, name string, pack bool, info os.FileInfo) error {
	size := info.Size()
	if !info.Mode().IsRegular() || size < 0 {
		return ErrStreamStageBoundary
	}
	if pack {
		used.packs++
		if size == 0 || size > int64(b.MaxPackBytes) || used.packs > b.MaxPacks {
			return ErrStreamStageBudget
		}
	}
	if (name == streamIntentName || name == streamCleanupName) && (size == 0 || size > int64(b.MaxIntentBytes)) {
		return ErrStreamStageBudget
	}
	n := uint64(size)
	if n > b.MaxStorageBytes-used.bytes {
		return ErrStreamStageBudget
	}
	used.bytes += n
	return nil
}

// Open only a dedicated regular basename, check the exact file identity
// before and after bounded read. No following arbitrary paths and no
// assertion against all possible malicious OS races.
func readStreamRegular(root *os.Root, name string, limit int) ([]byte, error) {
	if limit <= 0 {
		return nil, ErrStreamStageBudget
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrStreamStageBoundary
	}
	if info.Size() <= 0 || info.Size() > int64(limit) {
		return nil, ErrStreamStageBudget
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(info, actual) || actual.Size() != info.Size() {
		return nil, ErrStreamStageBoundary
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit || int64(len(raw)) != info.Size() {
		return nil, ErrStreamStageBoundary
	}
	again, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !again.Mode().IsRegular() || !os.SameFile(info, again) || again.Size() != info.Size() {
		return nil, ErrStreamStageBoundary
	}
	return raw, nil
}

func (s *StreamSession) ReadMaterial(ctx context.Context, id nextwire.ObjectID, limit int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	return s.readPack(id, limit)
}
func (s *StreamSession) readPack(id nextwire.ObjectID, limit int) ([]byte, error) {
	if id == (nextwire.ObjectID{}) {
		return nil, artifact.ErrInvalid
	}
	raw, err := readStreamRegular(s.root, streamPackName(id), min(limit, s.budget.MaxPackBytes))
	if err != nil {
		return nil, err
	}
	if nextwire.ObjectID(sha256.Sum256(raw)) != id {
		return nil, ErrStreamStageConflict
	}
	return raw, nil
}

func (s *StreamSession) PutMaterial(ctx context.Context, id nextwire.ObjectID, raw []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.putPack(ctx, id, raw, nil, nil)
}
func (s *StreamSession) putPack(ctx context.Context, id nextwire.ObjectID, raw []byte, before, after func() error) error {
	if err := s.check(ctx); err != nil {
		return err
	}
	if err := s.noPending(); err != nil {
		return err
	}
	if len(raw) == 0 || len(raw) > s.budget.MaxPackBytes {
		return ErrStreamStageBudget
	}
	pack, got, err := nextwire.DecodePack(raw, s.budget.MaxPackBytes)
	if err != nil {
		return err
	}
	if got != id || pack.Content != nextwire.Material {
		return ErrStreamStageConflict
	}
	name := streamPackName(id)
	existing, err := s.readPack(id, s.budget.MaxPackBytes)
	if err == nil {
		if !bytes.Equal(raw, existing) {
			return ErrStreamStageConflict
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if s.usage.packs >= s.budget.MaxPacks || uint64(len(raw)) > s.budget.MaxStorageBytes-s.usage.bytes {
		return ErrStreamStageBudget
	}
	pre := func() error {
		if before != nil {
			if err := before(); err != nil {
				return err
			}
		}
		return s.noPending()
	}
	if err = s.writeNew(ctx, name, raw, pre, after); err != nil {
		// A rename may have completed even when a later check failed.
		// Recount before allowing another operation in this session.
		usage, scanErr := scanStreamStorage(s.root, s.budget)
		if scanErr != nil {
			s.active = false
		} else {
			s.usage = usage
		}
		return errors.Join(err, scanErr)
	}
	s.usage.packs++
	s.usage.bytes += uint64(len(raw))
	readback, err := s.readPack(id, s.budget.MaxPackBytes)
	if err != nil {
		return err
	}
	if !bytes.Equal(raw, readback) {
		return ErrStreamStageConflict
	}
	return nil
}
func (s *StreamSession) noPending() error {
	pending, marker, err := streamIntentMarkerFiles(s.root)
	if err != nil {
		return err
	}
	if marker != nil {
		return ErrStreamCleanupWitness
	}
	if pending != nil {
		return ErrStreamStageConflict
	}
	return nil
}

func (s *StreamSession) writeNew(ctx context.Context, name string, raw []byte, before, after func() error) error {
	opts := fsutil.AtomicOptions{BeforeRename: func() error {
		if before != nil {
			if err := before(); err != nil {
				return err
			}
		}
		if err := s.check(ctx); err != nil {
			return err
		}
		if _, err := s.root.Lstat(name); err == nil {
			return ErrStreamStageConflict
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}}
	if err := fsutil.WriteFileAtomicRootWith(s.root, name, raw, 0o600, opts); err != nil {
		return err
	}
	if after != nil {
		if err := after(); err != nil {
			return err
		}
	}
	return s.check(ctx)
}
