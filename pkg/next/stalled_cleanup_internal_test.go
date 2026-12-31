package next

import (
	"context"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func (c *Client) BacklogForTest() int {
	list, _ := c.backlog()
	return len(list)
}

func (c *Client) StageForTest(ctx context.Context, body string) (string, error) {
	st, err := c.beginStage(ctx)
	if err != nil {
		return "", err
	}
	defer c.endStage(ctx, st)
	key := objectKey(leafPrefix, hash([]byte(body)))
	return key, st.Create(ctx, key, []byte(body))
}

// RepublishStreamForTest replaces a file with a value that names the exact
// stream of an earlier version, as only a modified client can.
func (c *Client) RepublishStreamForTest(ctx context.Context, s Scope, name string, value *wire.ArtifactValue) error {
	v, err := c.readView(ctx, s)
	if err != nil {
		return err
	}
	defer v.close()
	q := &queued{Scope: s, Anchor: v.anchor}
	ch := &wire.ChangesPayload{ObservedAnchor: anchor(v.anchor), Edits: []wire.Edit{{Artifact: fileID(s, name), Observed: v.heads(name), Value: value}}}
	if err = c.sealChange(v, q, ch); err != nil {
		return err
	}
	return c.remote.Create(ctx, entryKey(q.Anchor, q.Route, q.ID), q.Raw)
}

func (c *Client) HeadValueForTest(ctx context.Context, s Scope, name string) (*wire.ArtifactValue, error) {
	v, err := c.readView(ctx, s)
	if err != nil {
		return nil, err
	}
	defer v.close()
	x := *v.live[v.heads(name)[0]].Value
	x.Material.Inline = append([]byte{}, x.Material.Inline...)
	x.Metadata.Annotations = map[string]string{}
	return &x, nil
}

// OutsiderTicketForTest uses only public control data and a throwaway key.
func (c *Client) OutsiderTicketForTest(card *wire.DeviceCard, signer signing.Signer, s Scope, salt byte, count uint64) (string, []byte, string, error) {
	id, err := cardID(card)
	if err != nil {
		return "", nil, "", err
	}
	u := &transfer{Scope: s, Access: ID{9}, Name: "n", Proof: ID{1, salt}, Stream: &stream{}}
	u.Stream.Salt = commitment(u.Proof)
	u.Stream.ID = streamID(s, u.Access, id, u.Name, u.Stream.Salt)
	out := &Client{keys: Keys{Signer: signer}, card: card, id: id, pinned: c.pinned, state: journal{Genesis: c.Genesis()}}
	b, err := out.cancellation(u, count)
	return cancelKey(b), b, part(prefix(s, u.Stream.ID), 0), err
}

func (c *Client) CardForTest() *wire.DeviceCard { return c.card }
