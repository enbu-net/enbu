package apperr

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestStackStartsAtTheCaller(t *testing.T) {
	t.Parallel()
	st := StackTraceOf(New(CodeInternal, "boom", nil))
	if len(st) == 0 || !strings.HasSuffix(st[0].Function, "TestStackStartsAtTheCaller") {
		t.Fatalf("stack = %v", st)
	}
	if text := fmt.Sprintf("%+v", st); !strings.HasPrefix(text, "[stack_test.go:") || !strings.HasSuffix(text, "]") {
		t.Fatalf("format = %q", text)
	}
}

func TestWrapKeepsTheInnermostStack(t *testing.T) {
	t.Parallel()
	inner := New(CodeInternal, "inner", nil)
	outer := Wrap(CodeUnavailable, "outer", inner, nil)
	if got, want := StackTraceOf(outer), StackTraceOf(inner); len(got) == 0 || got[0] != want[0] {
		t.Fatal("wrap replaced the stack of its cause")
	}
	if outer.Error() != "outer: inner" || !errors.Is(outer, inner) {
		t.Fatalf("wrap = %q", outer.Error())
	}
	plain := Wrap(CodeInternal, "", errors.New("cause"), nil)
	if plain.Error() != "cause" || StackTraceOf(plain) == nil {
		t.Fatalf("wrap of a plain error = %q", plain.Error())
	}
	if StackTraceOf(errors.New("plain")) != nil || StackTraceOf(nil) != nil {
		t.Fatal("a plain error has no stack")
	}
}
