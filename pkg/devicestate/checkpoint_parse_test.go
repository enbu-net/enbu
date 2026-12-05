package devicestate

import (
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/wsp"
	digest "github.com/opencontainers/go-digest"
)

// The parse kept for a checkpoint file answers only for the same bytes, and a
// caller changing what it got changes nothing another read sees.
func TestCheckpointParsesFollowTheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	genesis := digest.SHA384.FromString("genesis")
	one := OpenCheckpoints(dir, "workspace", genesis, nil)
	other := OpenCheckpoints(dir, "workspace", genesis, nil) // another process
	ctx := context.Background()
	a, b := digest.SHA384.FromString("a"), digest.SHA384.FromString("b")
	if err := one.update(ctx, func(f *wsp.Checkpoint) (bool, error) {
		f.Control = []digest.Digest{a}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := one.Control()
	if err != nil || len(got) != 1 || got[0] != a {
		t.Fatalf("control = %v, %v", got, err)
	}
	got[0] = b // the caller's copy only
	if again, _ := one.Control(); again[0] != a {
		t.Fatal("changing a read changed the kept parse")
	}
	if err := other.update(ctx, func(f *wsp.Checkpoint) (bool, error) {
		f.Control = []digest.Digest{b}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if got, _ := one.Control(); len(got) != 1 || got[0] != b {
		t.Fatalf("another process's write is not seen: %v", got)
	}
}
