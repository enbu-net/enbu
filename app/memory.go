package app

import (
	"github.com/enbu-net/enbu/pkg/storage"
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
// depend only on what storage lists and what this device accepted.
//
// What is content-addressed and holds for every device alike, the verified
// Controls, key bundles and join requests and the compiled policies, stays
// in wsp's process-wide caches.
type Memory struct {
	heads    *storage.HeadMemory
	writers  *writerMemory
	controls *wsp.ControlMemo
}

// NewMemory returns an empty Memory.
func NewMemory() *Memory {
	return &Memory{heads: storage.NewHeadMemory(), writers: newWriterMemory(), controls: &wsp.ControlMemo{}}
}

func (m *Memory) headMemory() *storage.HeadMemory {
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
