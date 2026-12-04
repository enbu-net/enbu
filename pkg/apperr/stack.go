package apperr

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
)

// maxStackDepth bounds the frames an error records.
const maxStackDepth = 32

// StackTrace is where an error was made, innermost call first.
type StackTrace []runtime.Frame

// Format writes the frames as [file.go:line ...].
func (st StackTrace) Format(s fmt.State, _ rune) {
	_, _ = fmt.Fprint(s, "[")
	for i, f := range st {
		if i > 0 {
			_, _ = fmt.Fprint(s, " ")
		}
		// runtime reports file paths with forward slashes on every OS.
		_, _ = fmt.Fprintf(s, "%s:%d", f.File[strings.LastIndexByte(f.File, '/')+1:], f.Line)
	}
	_, _ = fmt.Fprint(s, "]")
}

// tracedError is a message, an optional cause, and the stack of the call
// that made it when no cause in its chain had recorded one yet.
type tracedError struct {
	msg   string
	cause error
	stack StackTrace
}

func (e *tracedError) Error() string {
	if e.cause == nil {
		return e.msg
	}
	if e.msg == "" {
		return e.cause.Error()
	}
	return e.msg + ": " + e.cause.Error()
}

func (e *tracedError) Unwrap() error { return e.cause }

// newTraced returns an error of msg recording the stack of the caller skip
// frames above newTraced's caller.
func newTraced(msg string, skip int) error {
	return &tracedError{msg: msg, stack: callers(skip + 1)}
}

// wrapTraced wraps cause with msg, recording the stack only when no error in
// cause's chain has one, so the trace shows where the failure began.
func wrapTraced(cause error, msg string, skip int) error {
	err := &tracedError{msg: msg, cause: cause}
	if StackTraceOf(cause) == nil {
		err.stack = callers(skip + 1)
	}
	return err
}

// StackTraceOf returns the stack of the outermost error in err's chain that
// recorded one, or nil.
func StackTraceOf(err error) StackTrace {
	for err != nil {
		traced, ok := errors.AsType[*tracedError](err)
		if !ok {
			return nil
		}
		if traced.stack != nil {
			return traced.stack
		}
		err = traced.cause
	}
	return nil
}

// callers records the stack above the caller skip frames up.
func callers(skip int) StackTrace {
	var pc [maxStackDepth]uintptr
	n := runtime.Callers(skip+2, pc[:])
	frames := runtime.CallersFrames(pc[:n])
	st := make(StackTrace, 0, n)
	for {
		f, more := frames.Next()
		st = append(st, f)
		if !more {
			return st
		}
	}
}
