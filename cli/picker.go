package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// interactive reports whether the command can ask the user questions: stdin and
// stderr are terminals and the output is not JSON.
func interactive(cmd *cobra.Command) bool {
	if jsonEnabled(cmd) {
		return false
	}
	return isTerminal(cmd.InOrStdin()) && isTerminal(cmd.ErrOrStderr())
}

// terminal is a stream that says whether a person is at the other end, as a
// test's stand-in for a TTY does.
type terminal interface{ IsTerminal() bool }

func isTerminal(stream any) bool {
	switch s := stream.(type) {
	case terminal:
		return s.IsTerminal()
	case *os.File:
		return term.IsTerminal(int(s.Fd()))
	default:
		return false
	}
}

// readLine reads up to and including the next newline, one byte at a time, so
// it never takes input that a later prompt on the same stream should read. It
// returns io.EOF with what it read when the stream ends first, and ctx's error
// as soon as ctx ends (the first Ctrl+C): the read itself cannot be
// interrupted, so it is left to the process, which is about to exit.
func readLine(ctx context.Context, r io.Reader) (string, error) {
	type result struct {
		line string
		err  error
	}
	if ctx == nil {
		ctx = context.Background()
	}
	done := make(chan result, 1)
	go func() {
		line, err := readLineFrom(r)
		done <- result{line, err}
	}()
	select {
	case got := <-done:
		return got.line, got.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func readLineFrom(r io.Reader) (string, error) {
	var line []byte
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if n == 1 {
			line = append(line, b[0])
			if b[0] == '\n' {
				return string(line), nil
			}
		}
		if err != nil {
			return string(line), err
		}
	}
}

// confirm asks a yes/no question, defaulting to no.
func confirm(cmd *cobra.Command, question string) (bool, error) {
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question)
	line, err := readLine(cmd.Context(), cmd.InOrStdin())
	if errors.Is(err, context.Canceled) {
		return false, nil // an interrupt answers no
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

func cancelled(cmd *cobra.Command) error {
	humanErrorf(cmd, "Cancelled\n")
	return apperr.New(apperr.CodeInvalidArgument, "cancelled", nil)
}
