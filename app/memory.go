package app

import (
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage/headcache"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// Memory is what an App keeps in memory between its operations: the heads
// its storage caches read from disk and the write answers of its Controls.
// Both mirror files in the data directory and are keyed by their directory,
// so they answer exactly what those files would; Memory only saves reading
// them again. The App owns it, so each process (or each simulated device)
// has its own, and copies of one App share it. A nil Memory keeps nothing,
// and every operation reads the files.
//
// It also keeps the Control views this device built (wsp.ControlMemo), which
// depend only on what storage lists and what this device accepted, and the
// Controls, key bundles and join requests it verified, so each simulated
// device checks what it reads itself.
//
// And, only when asked (KeepKeys), it keeps the resource keys this device's
// identity unwrapped, by key bundle: a bundle is named by the digest of its
// content, so its wrap for a device opens to the same key every time, and a
// hardware identity takes a TPM or Secure Enclave operation for each. The
// simulation asks, since its devices open the same bundles thousands of
// times; a real process does not, so a long-running one (the desktop app)
// holds no unwrapped key between operations.
//
// Compiled policies, their decisions and verified signatures, pure answers
// alike for every device, stay in process-wide caches.
type Memory struct {
	heads    *headcache.Memory
	writers  *writerMemory
	controls *wsp.ControlMemo
	keys     *keyMemory
	// founding serializes completing a founding in this process: two
	// carries at once could lay an older read over a newer one.
	founding sync.Mutex
}

// keyMemory holds unwrapped resource keys by bundle and device.
type keyMemory struct {
	mu   sync.Mutex
	keys map[keyMemoryKey][]byte
}

type keyMemoryKey struct {
	bundle string
	device signing.DeviceID
}

// keyMemorySize bounds the keys a Memory keeps; past it, it starts over.
const keyMemorySize = 1024

func (m *keyMemory) get(bundle string, device signing.DeviceID) []byte {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.keys[keyMemoryKey{bundle, device}])
}

func (m *keyMemory) put(bundle string, device signing.DeviceID, key []byte) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.keys == nil || len(m.keys) >= keyMemorySize {
		m.keys = map[keyMemoryKey][]byte{}
	}
	m.keys[keyMemoryKey{bundle, device}] = slices.Clone(key)
}

// NewMemory returns an empty Memory that keeps no unwrapped keys.
func NewMemory() *Memory {
	return &Memory{heads: headcache.NewMemory(), writers: newWriterMemory(), controls: &wsp.ControlMemo{}}
}

// KeepKeys makes m keep the resource keys its App unwraps, and returns m.
func (m *Memory) KeepKeys() *Memory {
	m.keys = &keyMemory{}
	return m
}

// foundingLock takes m's founding lock, or no lock without m, and returns
// its release; with wait false it reports false when the lock is taken.
func (m *Memory) foundingLock(wait bool) (func(), bool) {
	if m == nil {
		return func() {}, true
	}
	if !wait {
		if !m.founding.TryLock() {
			return nil, false
		}
		return m.founding.Unlock, true
	}
	m.founding.Lock()
	return m.founding.Unlock, true
}

func (m *Memory) headMemory() *headcache.Memory {
	if m == nil {
		return nil
	}
	return m.heads
}

func (m *Memory) writerMemory() *writerMemory {
	if m == nil {
		return nil
	}
	return m.writers
}

func (m *Memory) controlMemo() *wsp.ControlMemo {
	if m == nil {
		return nil
	}
	return m.controls
}

func (m *Memory) keyMemory() *keyMemory {
	if m == nil {
		return nil
	}
	return m.keys
}
