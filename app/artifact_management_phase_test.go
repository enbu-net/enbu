package app

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestClassifyManagement(t *testing.T) {
	t.Parallel()
	base, other, advanced, staged := artifact.Digest{1}, artifact.Digest{2}, artifact.Digest{3}, artifact.Digest{4}
	for _, tc := range []struct {
		name           string
		parents, heads []artifact.Digest
		want           string
	}{
		{"same sole parent", []artifact.Digest{base}, []artifact.Digest{base}, managementRetryable},
		{"same reviewed fork", []artifact.Digest{base, other}, []artifact.Digest{base, other}, managementRetryable},
		{"staged head is published", []artifact.Digest{base}, []artifact.Digest{staged}, managementPublished},
		{"one advanced head", []artifact.Digest{base}, []artifact.Digest{advanced}, managementStale},
		{"different reviewed fork", []artifact.Digest{base, other}, []artifact.Digest{base, advanced}, managementStale},
		{"published head now competes", []artifact.Digest{base}, []artifact.Digest{other, staged}, managementStale},
		{"missing verified heads", []artifact.Digest{base}, nil, managementStale},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			attempt := &controlAttempt{Root: staged, Parents: tc.parents}
			if got := classifyManagement(attempt, tc.heads); got != tc.want {
				t.Fatalf("state %q, want %q", got, tc.want)
			}
		})
	}
}
