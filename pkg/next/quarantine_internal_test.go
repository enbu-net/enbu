package next

import (
	"context"
	"strings"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// ForgeForTest publishes a signed change that an ordinary client never makes.
func ForgeForTest(ctx context.Context, c *Client, s Scope, name string, change func(*wire.Edit)) error {
	if err := c.refresh(ctx); err != nil {
		return err
	}
	v, err := c.readView(ctx, s)
	if err != nil {
		return err
	}
	defer v.close()
	value := material(name)
	value.Material.Inline = []byte("forged")
	e := wire.Edit{Artifact: fileID(s, name), Observed: v.heads(name), Value: value}
	change(&e)
	q := &queued{Scope: s, Anchor: v.anchor}
	if err := c.sealChange(v, q, &wire.ChangesPayload{ObservedAnchor: anchor(v.anchor), Edits: []wire.Edit{e}}); err != nil {
		return err
	}
	return c.remote.Create(ctx, entryKey(q.Anchor, q.Route, q.ID), q.Raw)
}

func InboxForTest(a ID) string { return inbox(a) }

func TestLeafBudgetCountsAllMetadata(t *testing.T) {
	t.Parallel()
	row := func(change func(*wire.Metadata)) wire.SnapshotCandidate {
		x := material("name")
		change(&x.Metadata)
		return wire.SnapshotCandidate{Value: x}
	}
	big := strings.Repeat("x", leafBytes)
	for _, change := range []func(*wire.Metadata){
		func(m *wire.Metadata) { m.Annotations["note"] = big },
		func(m *wire.Metadata) { m.Tags = []string{big} },
		func(m *wire.Metadata) { m.MediaType = big },
	} {
		if n := leafEnd([]wire.SnapshotCandidate{row(func(*wire.Metadata) {}), row(change)}); n != 1 {
			t.Fatal("oversized metadata joined a leaf", n)
		}
	}
}
