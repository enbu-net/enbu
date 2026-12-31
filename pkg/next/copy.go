package next

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const (
	keepSeparate = "separate"
	noChange     = "unchanged"
	proposeMerge = "merge"
	recreateFile = "recreate"
	copyDomain   = "enbu.next.copy.5"
	lineage      = "parents"
	maxParents   = 4
)

// Only replay can add lineage. Never believe ancestry annotations supplied
// by a sender. Stop at deletions, new names and explicit resolutions.
func (v *view) deriveLineage(e *wire.Edit) {
	if e.Value == nil {
		return
	}
	a := e.Value.Metadata.Annotations
	delete(a, lineage)
	if len(e.Observed) != 1 {
		return
	}
	old := e.Observed[0]
	p := v.live[old]
	if p == nil {
		p = v.past[old]
	}
	if p == nil || p.Value == nil {
		return
	}
	ids := []string{hexID(old.Commit)}
	if prior := p.Value.Metadata.Annotations[lineage]; prior != "" {
		ids = append(ids, strings.Split(prior, ",")...)
	}
	a[lineage] = strings.Join(ids[:min(len(ids), maxParents)], ",")
}

// The path is a lookup hint, never a remote filename or an assertion
// about the editor. The entire key must match in a signed local entry.
// The signed directory tracks the newest entries. At most 64 small texts per device.
type copyBase struct {
	_        struct{} `cbor:",toarray"`
	Key      ID
	Version  ID
	Text     []byte
	Diverged bool
}

func (c *Client) copyKey(s Scope, name, path string) ID {
	g := c.Genesis()
	f := fileID(s, name)
	return hash(bytes.Join([][]byte{g[:], c.id[:], s[:], f[:], []byte(path)}, nil))
}

type capture struct {
	b     []byte
	large bool
}

func (w *capture) Write(p []byte) (int, error) {
	if !w.large {
		if len(p) > previewBytes-len(w.b) {
			w.large = true
			clear(w.b)
			w.b = nil
		} else {
			w.b = append(w.b, p...)
		}
	}
	return len(p), nil
}

// Export records only the exact version selected in the verified view,
// after the caller has atomically published the completed download.
func (c *Client) Export(ctx context.Context, s Scope, name string, version ID, path string, save func(func(io.Writer) error) error) (bool, error) {
	if err := c.refresh(ctx); err != nil {
		return false, err
	}
	v, err := c.fileView(ctx, s, name)
	if err != nil {
		return false, err
	}
	defer v.close()
	x, err := v.choose(name, version)
	if err != nil {
		return false, err
	}
	if version == (ID{}) {
		version = ID(v.heads(name)[0].Commit)
	}
	var w capture
	defer func() { clear(w.b) }()
	read, finish := c.resumeDownload(ctx, x)
	err = save(func(dst io.Writer) error { return copyValue(s, x, read, io.MultiWriter(dst, &w)) })
	finish(err)
	if err != nil {
		return false, err
	}
	return w.remember(c, s, name, path, version, false) == nil, nil
}

// A merge approval covers the exact local input, verified ancestor,
// proposed output, audience and current shared version.
type Comparison struct {
	Inputs   []string
	Decision string
	Text     []byte
	Review   ID
}

func (b *copyBase) related(x *wire.ArtifactValue) bool {
	if b.Text == nil {
		return false
	}
	for id := range strings.SplitSeq(x.Metadata.Annotations[lineage], ",") {
		if id == hexID(b.Version) {
			return true
		}
	}
	return false
}

func (c *Client) Compare(ctx context.Context, s Scope, e Edit, path string, src io.Reader) (*Comparison, error) {
	if e.Anchor == (ID{}) || src == nil {
		return nil, ErrInvalid
	}
	if err := CheckFileName(e.Name); err != nil {
		return nil, err
	}
	b, err := c.origin(c.copyKey(s, e.Name, path))
	if err != nil && !errors.Is(err, ErrAbsent) {
		return nil, err
	}
	if b != nil {
		defer clear(b.Text)
	}
	skip := &Comparison{Decision: keepSeparate}
	if e.Expected == "" {
		if b == nil {
			return &Comparison{Decision: "new"}, nil
		}
		return &Comparison{Decision: recreateFile}, nil
	}
	v, err := c.review(ctx, s, e)
	if err != nil {
		return nil, err
	}
	defer v.close()
	heads := v.heads(e.Name)
	if v.deletedOnly(heads) {
		return &Comparison{Decision: recreateFile}, nil
	}
	if len(heads) != 1 || v.live[heads[0]].Value == nil {
		return skip, nil
	}
	if b == nil {
		return &Comparison{Decision: "unknown"}, nil
	}
	current := b.Version == ID(heads[0].Commit)
	if current && !b.Diverged {
		return b.current(src)
	}
	x := v.live[heads[0]].Value
	if !current && !b.related(x) {
		return skip, nil
	}
	return c.compareCopy(ctx, s, e, b, x, src)
}

func (c *Client) compareCopy(ctx context.Context, s Scope, e Edit, b *copyBase, x *wire.ArtifactValue, src io.Reader) (*Comparison, error) {
	skip := &Comparison{Decision: keepSeparate}
	if d, _ := descriptor(x); d != nil {
		clear(d.Key)
		if d.Size > previewBytes {
			return skip, nil
		}
	}
	local, err := io.ReadAll(io.LimitReader(src, previewBytes+1))
	defer clear(local)
	if err != nil {
		return nil, err
	}
	if !previewText(local) {
		return skip, nil
	}
	shared, err := readAll(s, x, c.reader(ctx))
	if err != nil {
		return nil, err
	}
	defer clear(shared)
	result := b.compare(e, local, shared)
	if previewText(shared) && result.Decision != noChange {
		result.Inputs = []string{string(local), string(shared), string(b.Text)}
	}
	return result, nil
}

func (b *copyBase) compare(e Edit, local, shared []byte) *Comparison {
	out, err := combine(b.Text, local, shared)
	if err != nil {
		return &Comparison{Decision: keepSeparate}
	}
	if bytes.Equal(out, shared) {
		clear(out)
		return &Comparison{Decision: noChange}
	}
	l, r := hash(local), hash(out)
	h := hash(bytes.Join([][]byte{b.Key[:], b.Version[:], e.Anchor[:], []byte(e.Expected), l[:], r[:]}, nil))
	return &Comparison{Decision: proposeMerge, Text: out, Review: h}
}

// UploadCopy never treats a refreshed listing as evidence that a local
// copy includes somebody else's edits. A stale copy may be shared under
// a new name or as the exact result of a reviewed comparison.
func (c *Client) UploadCopy(ctx context.Context, s Scope, e Edit, path string, src io.Reader, review ID) (ID, bool, error) {
	if src == nil {
		return ID{}, false, ErrInvalid
	}
	if err := CheckFileName(e.Name); err != nil {
		return ID{}, false, err
	}
	if review != (ID{}) {
		return c.uploadReviewed(ctx, s, e, path, src, review)
	}
	key := c.copyKey(s, e.Name, path)
	b, err := c.origin(key)
	if err != nil && !errors.Is(err, ErrAbsent) {
		return ID{}, false, err
	}
	if b != nil {
		clear(b.Text)
		base := wire.VersionID{Artifact: fileID(s, e.Name), Commit: wire.StatementID(b.Version)}
		if b.Diverged || token([]wire.VersionID{base}) != e.Expected {
			if err := c.recreating(ctx, s, e); err != nil {
				return ID{}, false, err
			}
		}
	} else if e.Expected != "" && !e.Resolve {
		return ID{}, false, ErrConflict
	}
	var w capture
	defer func() { clear(w.b) }()
	id, err := c.Upload(ctx, s, e, io.TeeReader(src, &w))
	if err != nil {
		return id, false, err
	}
	return id, w.remember(c, s, e.Name, path, id, false) == nil, nil
}

func (b *copyBase) current(src io.Reader) (*Comparison, error) {
	if b.Text != nil {
		local, err := io.ReadAll(io.LimitReader(src, previewBytes+1))
		defer clear(local)
		if err != nil {
			return nil, err
		}
		if bytes.Equal(local, b.Text) {
			return &Comparison{Decision: noChange}, nil
		}
	}
	return &Comparison{Decision: "current"}, nil
}
