package desktop

import "testing"

func TestDisplayCloseFlush(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	requested, closed := 0, 0
	s.displayClose.request = func() { requested++ }
	s.displayClose.close = func() { closed++ }
	if !RequestNativeClose(s) {
		t.Fatal("startup close vetoed")
	}
	s.EnableDisplayCloseFlush()
	s.SetDotenvEditorOpen(true)
	if RequestNativeClose(s) || requested != 0 {
		t.Fatal("dirty editor did not veto")
	}
	s.SetDotenvEditorOpen(false)
	if RequestNativeClose(s) {
		t.Fatal("request was not deferred")
	}
	if RequestNativeClose(s) || requested != 1 {
		t.Fatal("request was not deferred exactly once")
	}
	if s.CompleteDisplayCloseFlush(false) || closed != 0 {
		t.Fatal("failed flush closed window")
	}
	if RequestNativeClose(s) || requested != 2 {
		t.Fatal("close was not retryable")
	}
	s.SetDotenvEditorOpen(true)
	if s.CompleteDisplayCloseFlush(true) || closed != 0 {
		t.Fatal("late dirty editor was ignored")
	}
	s.SetDotenvEditorOpen(false)
	if RequestNativeClose(s) || !s.CompleteDisplayCloseFlush(true) || closed != 1 {
		t.Fatal("saved preferences did not allow close")
	}
	if !RequestNativeClose(s) || s.CompleteDisplayCloseFlush(true) || closed != 1 {
		t.Fatal("duplicate completion closed twice")
	}
}

func TestApplicationQuitAllowsIdleSystemTermination(t *testing.T) {
	t.Parallel()
	s := NewService(newTestApp(t))
	requests := 0
	s.displayClose.request = func() { requests++ }
	s.displayClose.close = func() {}
	s.EnableDisplayCloseFlush()
	if !RequestApplicationQuit(s) || requests != 0 {
		t.Fatal("idle application quit was intercepted")
	}
	s.SetDisplayPreferencesBusy(true)
	if RequestApplicationQuit(s) || requests != 1 {
		t.Fatal("active save was not deferred")
	}
	s.SetDisplayPreferencesBusy(false)
	if !s.CompleteDisplayCloseFlush(true) || !RequestApplicationQuit(s) {
		t.Fatal("saved application quit remained blocked")
	}
	s.SetDotenvEditorOpen(true)
	if RequestApplicationQuit(s) {
		t.Fatal("dirty editor guard was bypassed")
	}
}
