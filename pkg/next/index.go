package next

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/artifact"
	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const (
	leafPrefix = "l-"
	routeLen   = 3
	batchRoute = "mmm"
	leafBytes  = 2 << 20
	leafRows   = 2048
)

type indexLeaf struct {
	_       struct{} `cbor:",toarray"`
	Rows    []byte
	Deleted map[wire.ArtifactID]string
}

// A few keyed bits allow prefix queries without publishing names or
// their dictionary-searchable hashes. A membership change replaces the key.
func (v *view) route(id wire.ArtifactID) string {
	h := hmac.New(sha256.New, v.key)
	h.Write(id[:])
	var b [32]byte
	return hex.EncodeToString(h.Sum(b[:0])[:2])[:routeLen]
}

func validRoute(s string) bool {
	if s == batchRoute {
		return true
	}
	if len(s) != routeLen {
		return false
	}
	for _, r := range s {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}

func (v *view) editRoute(edits []wire.Edit) string {
	if len(edits) != 1 {
		return batchRoute
	}
	return v.route(edits[0].Artifact)
}

func (v *view) leaf(rows []wire.SnapshotCandidate) ([]byte, error) {
	raw, err := wire.EncodeSnapshot(rows, budget())
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	p := indexLeaf{Rows: raw, Deleted: map[wire.ArtifactID]string{}}
	for i := range rows {
		if rows[i].Value == nil {
			id := rows[i].Version.Artifact
			p.Deleted[id] = v.names[id]
		}
	}
	return artifact.EncodeBounded(&p, maxFrame)
}

func (c *Client) loadPages(ctx context.Context, v *view, route string) error {
	if v.snap.Depth == 0 {
		return nil
	}
	v.cachedPages = map[ID]ID{}
	for k, refs := range v.snap.Pages {
		if route != "" && !strings.HasPrefix(route, k) {
			continue
		}
		for _, id := range refs {
			if err := c.loadLeaf(ctx, v, k, id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Client) loadLeaf(ctx context.Context, v *view, k string, id ID) error {
	enc, err := readID(ctx, c.remote, leafPrefix, id)
	if err != nil {
		return err
	}
	return v.openLeaf(k, id, enc)
}

func (v *view) openLeaf(k string, id ID, enc []byte) error {
	raw, err := crypt(v.key, enc, associated(v.scope, leafPrefix+k), false)
	if err != nil {
		return err
	}
	defer clear(raw)
	if err = v.unpackLeaf(k, raw); err != nil {
		return err
	}
	if v.cachedPages != nil {
		v.cachedPages[leafHash(k, raw)] = id
	}
	return nil
}

func leafHash(k string, raw []byte) ID {
	h := sha256.New()
	h.Write([]byte(k))
	h.Write(raw)
	return ID(h.Sum(nil))
}

func (c *Client) storeLeaf(ctx context.Context, v *view, k string, rows []wire.SnapshotCandidate) (ID, error) {
	raw, err := v.leaf(rows)
	if err != nil {
		return ID{}, err
	}
	defer clear(raw)
	if id, ok := v.cachedPages[leafHash(k, raw)]; ok {
		return id, nil
	}
	enc, err := crypt(v.key, raw, associated(v.scope, leafPrefix+k), true)
	if err != nil {
		return ID{}, err
	}
	id := hash(enc)
	return id, put(ctx, c.remote, objectKey(leafPrefix, id), enc)
}

func leafEnd(rows []wire.SnapshotCandidate) int {
	size := 0
	for i := range rows {
		size += 256
		if x := rows[i].Value; x != nil {
			size += len(x.Metadata.Name) + len(x.Metadata.MediaType) + len(x.Material.Inline)
			for k, value := range x.Metadata.Annotations {
				size += len(k) + len(value)
			}
			for _, tag := range x.Metadata.Tags {
				size += len(tag)
			}
		}
		if i > 0 && (i >= leafRows || size > leafBytes) {
			return i
		}
	}
	return len(rows)
}

func (c *Client) writePages(ctx context.Context, v *view) error {
	old := v.snap.Pages
	v.snap.Pages = nil
	v.snap.Inline = nil
	rows := v.sorted()
	if len(rows) <= 512 && leafEnd(rows) == len(rows) {
		raw, err := v.leaf(rows)
		if err != nil {
			return err
		}
		v.snap.Depth, v.snap.Inline = 0, raw
	} else if err := c.partition(ctx, v, rows); err != nil {
		return err
	}
	keep := map[ID]bool{}
	for _, refs := range v.snap.Pages {
		for _, id := range refs {
			keep[id] = true
		}
	}
	for _, refs := range old {
		for _, id := range refs {
			if !keep[id] {
				v.retired = append(v.retired, objectKey(leafPrefix, id))
			}
		}
	}
	return nil
}

func (c *Client) partition(ctx context.Context, v *view, rows []wire.SnapshotCandidate) error {
	depth := 1
	for depth < routeLen && len(rows) > 512<<(4*depth) {
		depth++
	}
	v.snap.Depth = depth
	v.snap.Pages = map[string][]ID{}
	groups := map[string][]wire.SnapshotCandidate{}
	for i := range rows {
		k := v.route(rows[i].Version.Artifact)[:depth]
		groups[k] = append(groups[k], rows[i])
	}
	for k, g := range groups {
		var refs []ID
		for len(g) > 0 {
			n := leafEnd(g)
			id, err := c.storeLeaf(ctx, v, k, slices.Clip(g[:n]))
			if err != nil {
				return err
			}
			refs = append(refs, id)
			g = g[n:]
		}
		if len(refs) > 4096 {
			return ErrLimit
		}
		v.snap.Pages[k] = refs
	}
	return nil
}
