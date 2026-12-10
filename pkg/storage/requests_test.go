package storage

import "testing"

func TestRequestScopeOrdersNewestFirst(t *testing.T) {
	t.Parallel()
	older, newer := RequestScope(1_700_000_000), RequestScope(1_800_000_000)
	if newer >= older {
		t.Fatalf("newer %s does not sort before older %s", newer, older)
	}
	for _, at := range []int64{-5, 0, 1_700_000_000, maxRequestTime, maxRequestTime + 9} {
		got, ok := requestTime(RequestScope(at))
		if !ok || got != min(max(at, 0), maxRequestTime) {
			t.Fatalf("time %d came back as %d, %v", at, got, ok)
		}
	}
	for _, bad := range []string{"", "0000000000000", "00000000000g", "ABCDEF000000"} {
		if validScope(KindRequest, bad) == nil {
			t.Fatalf("order key %q accepted", bad)
		}
	}
}
