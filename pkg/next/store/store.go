// Package store contains the storage and durable local journal adapters.
package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/next"
)

// Memory is a copy-in/copy-out store for tests and simulations.
type Memory struct {
	mu   sync.Mutex
	data map[string][]byte
}

func NewMemory() *Memory { return &Memory{data: map[string][]byte{}} }

func (m *Memory) Read(key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.data[key]
	if !ok {
		return nil, next.ErrAbsent
	}
	return bytes.Clone(raw), nil
}
func (m *Memory) Write(key string, b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = bytes.Clone(b)
	return nil
}
func (m *Memory) Remove(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}
func (m *Memory) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m.Read(key)
}
func (m *Memory) Create(ctx context.Context, key string, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.data[key]; ok && !bytes.Equal(old, b) {
		return next.ErrFork
	}
	m.data[key] = bytes.Clone(b)
	return nil
}
func (m *Memory) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.Remove(key)
}
func (m *Memory) List(ctx context.Context, prefix string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var keys []string
	for k := range m.data {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	return keys, nil
}
func (m *Memory) Size() (int, int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var total int64
	for _, b := range m.data {
		total += int64(len(b))
	}
	return len(m.data), total
}

// ErrInUse reports that another process holds this device directory.
var ErrInUse = errors.New("device journal in use by another process")

type Disk struct {
	lock *fsutil.Lock
	root *os.Root
}

// OpenDisk holds an exclusive process lock until Close. It is a private
// device journal, never a remote repository or a key store.
func OpenDisk(dir string) (*Disk, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := fsutil.LockFile(filepath.Join(dir, "device.lock"), false)
	if fsutil.LockBusy(err) {
		return nil, errors.Join(ErrInUse, err)
	}
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return &Disk{lock: lock, root: root}, nil
}

func (d *Disk) Close() error { return errors.Join(d.root.Close(), d.lock.Close()) }

func bounded(r io.Reader, n int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, n+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > n {
		return nil, next.ErrLimit
	}
	return b, nil
}

func (d *Disk) Read(key string) ([]byte, error) {
	f, err := d.root.Open(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, next.ErrAbsent
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return bounded(f, 96<<20)
}

func (d *Disk) Write(key string, b []byte) error {
	return fsutil.WriteFileAtomicRootWith(d.root, key, b, 0o600, fsutil.AtomicOptions{})
}

func (d *Disk) Remove(key string) error {
	err := d.root.Remove(key)
	if errors.Is(err, fs.ErrNotExist) {
		return next.ErrAbsent
	}
	return err
}
