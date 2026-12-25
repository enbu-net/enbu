package desktop

import (
	"log/slog"
	"sync/atomic"
)

const (
	displayCloseDisabled uint32 = iota
	displayCloseReady
	displayClosePending
	displayCloseApproved
)

// The native shell requests a frontend flush before normal window closing.
// The frontend owns its pending edit queue, so waiting in a native closing
// callback would deadlock the bridge. Instead veto the first request and
// explicitly complete it after the frontend has drained the queue.
type displayCloseGate struct {
	state   atomic.Uint32
	busy    atomic.Bool
	request func()
	close   func()
}

// EnableDisplayCloseFlush is called after the frontend installed its listener.
func (s *Service) EnableDisplayCloseFlush() {
	slog.Debug("enabling native display close flush")
	g := &s.displayClose
	if g.request == nil || g.close == nil {
		return
	}
	if !g.state.CompareAndSwap(displayCloseDisabled, displayCloseReady) && g.state.Load() == displayClosePending {
		// A language change can reload the WebView during the native request.
		g.request()
	}
}

// SetDisplayPreferencesBusy marks the lifetime of the frontend save queue,
// rather than just an individual file write.
func (s *Service) SetDisplayPreferencesBusy(busy bool) {
	s.displayClose.busy.Store(busy)
}

// RequestApplicationQuit leaves an idle macOS system termination alone. A
// window-close request still uses RequestNativeClose to flush edits before
// their first bridge call can be observed by the host. During an active
// write, the existing Wails boolean quit contract can only veto.
func RequestApplicationQuit(s *Service) bool {
	if DotenvEditorOpen(s) {
		return false
	}
	return !s.displayClose.busy.Load() || RequestNativeClose(s)
}

// RequestNativeClose allows close before the WebView is interactive, otherwise
// asks it to resolve pending settings writes. An open dotenv editor still vetoes.
func RequestNativeClose(s *Service) bool {
	if DotenvEditorOpen(s) {
		return false
	}
	g := &s.displayClose
	switch g.state.Load() {
	case displayCloseDisabled, displayCloseApproved:
		return true
	case displayCloseReady:
		if g.state.CompareAndSwap(displayCloseReady, displayClosePending) {
			slog.Debug("native display close requested")
			g.request()
		}
	}
	return false
}

// CompleteDisplayCloseFlush completes a previously requested normal close.
// Failed writes or a newly opened dotenv editor leave the window open.
func (s *Service) CompleteDisplayCloseFlush(saved bool) bool {
	g := &s.displayClose
	if !saved || DotenvEditorOpen(s) {
		g.state.CompareAndSwap(displayClosePending, displayCloseReady)
		return false
	}
	if !g.state.CompareAndSwap(displayClosePending, displayCloseApproved) {
		return false
	}
	slog.Debug("native display close approved")
	g.close()
	return true
}
