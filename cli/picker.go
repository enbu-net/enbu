package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// pickerItem is one choice. Detail is shown after it on the same line.
type pickerItem struct {
	Label  string
	Detail string
}

var errPickerCancelled = errors.New("selection cancelled")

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

// pick lists items numbered from 1 and reads the number of the chosen one. The
// list is written to stderr so stdout stays clean; an empty answer cancels.
func pick(cmd *cobra.Command, title string, items []pickerItem) (int, error) {
	if len(items) == 0 {
		return -1, errors.New("nothing to choose from")
	}
	out := cmd.ErrOrStderr()
	_, _ = fmt.Fprintf(out, "%s\n\n", title)
	for i, item := range items {
		_, _ = fmt.Fprintf(out, "  %d) %s", i+1, item.Label)
		if item.Detail != "" {
			_, _ = fmt.Fprintf(out, "  %s", item.Detail)
		}
		_, _ = fmt.Fprintln(out)
	}
	in := bufio.NewReader(cmd.InOrStdin())
	for {
		_, _ = fmt.Fprintf(out, "\nNumber (1-%d, empty to cancel): ", len(items))
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return -1, err
		}
		answer := strings.TrimSpace(line)
		if answer == "" {
			return -1, errPickerCancelled
		}
		if n, convErr := strconv.Atoi(answer); convErr == nil && n >= 1 && n <= len(items) {
			return n - 1, nil
		}
		if errors.Is(err, io.EOF) {
			return -1, errPickerCancelled
		}
		_, _ = fmt.Fprintf(out, "Type a number from 1 to %d.", len(items))
	}
}

// confirm asks a yes/no question, defaulting to no.
func confirm(cmd *cobra.Command, question string) (bool, error) {
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question)
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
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
