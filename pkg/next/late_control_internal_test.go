package next

import (
	"slices"
	"testing"
)

// ForgetAttemptsForTest models evidence dropped by the limits. The checks
// before deletion must protect live data without it.
func ForgetAttemptsForTest(c *Client) { c.state.Attempts = nil }

func AttemptsForTest(c *Client) int { return len(c.state.Attempts) }

func TestAttemptLimits(t *testing.T) {
	t.Parallel()
	st := &journal{}
	for i := range maxAttempts + 5 {
		st.Proposal, st.Completing = []byte{byte(i), byte(i >> 8)}, make([]ID, 100)
		st.withdraw(7)
	}
	total := 0
	for _, a := range st.Attempts {
		total += len(a.Completing)
	}
	if len(st.Attempts) != maxAttempts || total > maxCompleting || st.Proposal != nil || st.Completing != nil {
		t.Fatal("unbounded attempts", len(st.Attempts), total)
	}
	if st.attempted([]byte{0, 0}) || !st.attempted([]byte{byte((maxAttempts + 4) % 256), 1}) {
		t.Fatal("dropped the newest attempt instead of the oldest")
	}
}

func TestAttemptsSettleOnlyWhenTheirSlotIsTaken(t *testing.T) {
	t.Parallel()
	source, raw := ID{1}, []byte("landed")
	attempts := []attempt{{Number: 7, Control: hash(raw), Completing: []ID{source}}, {Number: 7, Control: ID{2}, Completing: []ID{{3}}}, {Number: 9, Control: ID{4}}}
	st := &journal{Attempts: attempts}
	st.land(&control{Number: 6}, []byte("other"))
	if len(st.Attempts) != 3 {
		t.Fatal("settled an open slot")
	}
	st.land(&control{Number: 7}, raw)
	if len(st.Attempts) != 1 || !slices.Equal(st.Completing, []ID{source}) {
		t.Fatal("wrong completion", st.Attempts, st.Completing)
	}
	st = &journal{Attempts: attempts}
	st.land(&control{Number: 64, Batch: []ID{hash(raw)}}, []byte("boundary"))
	if len(st.Attempts) != 0 || !slices.Equal(st.Completing, []ID{source}) {
		t.Fatal("lost completion across a compacted block")
	}
}
