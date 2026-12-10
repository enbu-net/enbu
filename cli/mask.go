package cli

import (
	"io"

	"github.com/enbu-net/enbu/pkg/runenv"
)

// outputFor is where the command's output goes: w itself, or a masker over w
// when masking applies. Masking applies unless disabled and w is not a
// terminal: a log or a CI job keeps what it receives, while on a terminal the
// command must keep its terminal (colors, progress, prompts), which a filter
// in between would take away.
func outputFor(w io.Writer, values [][]byte, disabled bool) io.Writer {
	if disabled || len(values) == 0 || isTerminal(w) {
		return w
	}
	return runenv.NewMasker(w, values)
}
