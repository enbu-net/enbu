package wsp

// Limits bound how much one load reads from storage, which anyone able to
// write to it can fill with objects. A field left zero takes its default. A
// ControlView keeps the limits it was loaded with, and the states and key
// bundles read against it use them too.
type Limits struct {
	// Controls caps the Controls one load reads (10000), and ControlBytes
	// their bytes in total (32 MiB).
	Controls, ControlBytes int
	// Revisions caps the revisions of one resource a load reads (20000), and
	// StateBytes their heads' bytes in total (32 MiB), invalid ones included:
	// one parallel prefetch batch can already be in flight, no later batch is
	// started.
	Revisions, StateBytes int
	// Keys caps the key bundles of one resource a load reads (4096).
	Keys int
}

func (l Limits) controls() int     { return orDefault(l.Controls, 10000) }
func (l Limits) controlBytes() int { return orDefault(l.ControlBytes, 32<<20) }
func (l Limits) revisions() int    { return orDefault(l.Revisions, 20000) }
func (l Limits) stateBytes() int   { return orDefault(l.StateBytes, 32<<20) }
func (l Limits) keys() int         { return orDefault(l.Keys, 4096) }

func orDefault(n, def int) int {
	if n > 0 {
		return n
	}
	return def
}
