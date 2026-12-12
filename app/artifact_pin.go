package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/fxamacker/cbor/v2"
)

const maxPinBytes = 64 << 20

func loadArtifactPin(root *os.Root) (artifactPin, error) {
	var p artifactPin
	f, err := root.Open(artifactPinName)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	defer f.Close()
	const limit = maxPinBytes
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return p, err
	}
	if len(b) > limit {
		return p, artifact.ErrInvalid
	}
	if err := cbor.Unmarshal(b, &p); err != nil {
		return artifactPin{}, err
	}
	return p, nil
}

const artifactLock = "operation.lock"

func (s *artifactSession) readPin(ctx context.Context) (artifactPin, error) {
	lock, err := fsutil.LockFileContext(ctx, s.clock, s.root, artifactLock)
	if err != nil {
		return artifactPin{}, err
	}
	defer lock.Close()
	return loadArtifactPin(s.root)
}

// Only a session holding the device lock for its verified generation may
// persist the pin. Closing the lock invalidates the writer.
type pinLock struct {
	lock    *fsutil.Lock
	session *artifactSession
}

func (l *pinLock) Close() error {
	l.session = nil
	return l.lock.Close()
}

// Authorize the short local commit against the snapshot used for remote
// work. Never wait for the repository while holding the device lock.
func (s *artifactSession) lockState(ctx context.Context) (*pinLock, error) {
	lock, err := fsutil.LockFileContext(ctx, s.clock, s.root, artifactLock)
	if err != nil {
		return nil, err
	}
	current, err := loadArtifactPin(s.root)
	if err == nil && current.Generation != s.pin.Generation {
		err = artifact.ErrConflict
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return &pinLock{lock: lock, session: s}, nil
}

func (s *artifactSession) savePin(ctx context.Context, sent ...string) error {
	lock, err := s.lockState(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := lock.writePin(); err != nil {
		return err
	}
	for _, token := range sent {
		if err := s.releaseSent(token); err != nil {
			return err
		}
	}
	return nil
}

func (l *pinLock) writePin() error {
	if l.session == nil {
		return os.ErrClosed
	}
	s := l.session
	s.pin.Generation++
	if err := s.snapshot(); err != nil {
		return err
	}
	released := s.releasedBases()
	b, err := cbor.Marshal(&s.pin)
	if err != nil {
		return err
	}
	if len(b) > maxPinBytes {
		return artifact.ErrInvalid
	}
	if err := fsutil.WriteFileAtomic(filepath.Join(s.directory, artifactPinName), b, 0600); err != nil {
		return err
	}
	for _, v := range released {
		_ = s.root.Remove(basePath(v))
	}
	return nil
}

func (p *artifactPin) openReplica(device *identity.Device) []byte {
	raw, err := age.Decrypt(p.Replica, device.Identity)
	if err != nil {
		return nil
	}
	return raw
}

func (s *artifactSession) snapshot() error {
	if s.Workspace == nil {
		return nil
	}
	s.pin.Replica = nil
	if s.pin.Control != s.ControlID() {
		return nil
	}
	raw, err := s.EncodeReplica()
	if err != nil || len(raw) == 0 {
		return err
	}
	defer clear(raw)
	s.pin.Replica, err = age.EncryptForPublicKeys(raw, []string{s.device.Identity.Recipient().String()})
	return err
}
