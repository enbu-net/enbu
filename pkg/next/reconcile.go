package next

import (
	"bytes"
	"context"
	"unicode"
	"unicode/utf8"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/merge"
)

// This limit applies to generating a suggestion, never to transferring
// a file or selecting a version. No conflict markers enter shared data.
const previewBytes = 1 << 20

func (c *Client) review(ctx context.Context, s Scope, e Edit) (*view, error) {
	if e.Anchor == (ID{}) || e.Expected == "" || e.Delete || e.Data != nil {
		return nil, ErrInvalid
	}
	if err := c.refresh(ctx); err != nil {
		return nil, err
	}
	v, err := c.fileView(ctx, s, e.Name)
	if err != nil {
		return nil, err
	}
	e.Resolve = true
	switch {
	case !v.canWrite(c.id):
		err = ErrDenied
	default:
		err = v.validateEdits([]Edit{e})
	}
	if err != nil {
		v.close()
		return nil, err
	}
	return v, nil
}

func (v *view) parent(e Edit) (*wire.ArtifactValue, error) {
	id := fileID(v.scope, e.Name)
	p := v.snap.History[id]
	if p == nil || p.Token != e.Expected {
		return nil, ErrConflict
	}
	return p.value(v.scope, id)
}

// Some editors start UTF-8 files with one byte order mark. It isn't part of
// the first line. Anywhere else, the invisible character blocks a preview.
var byteOrderMark = []byte("\ufeff")

func previewText(b []byte) bool {
	if !utf8.Valid(b) || len(b) > previewBytes {
		return false
	}
	b = bytes.TrimPrefix(b, byteOrderMark)
	return bytes.IndexFunc(b, func(r rune) bool {
		return (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || unicode.Is(unicode.Cf, r)
	}) < 0 && !bytes.Contains(bytes.ReplaceAll(b, []byte("\r\n"), nil), []byte("\r"))
}

func combine(base, a, b []byte) ([]byte, error) {
	if !previewText(base) || !previewText(a) || !previewText(b) {
		return nil, ErrConflict
	}
	mark := bytes.HasPrefix(base, byteOrderMark)
	if bytes.HasPrefix(a, byteOrderMark) != mark || bytes.HasPrefix(b, byteOrderMark) != mark {
		return nil, ErrConflict
	}
	prefix := ""
	if mark {
		prefix = string(byteOrderMark)
		n := len(byteOrderMark)
		base, a, b = base[n:], a[n:], b[n:]
	}
	text, ok := merge.SafeText(string(base), string(a), string(b))
	if !ok || len(prefix)+len(text) > previewBytes {
		return nil, ErrConflict
	}
	return []byte(prefix + text), nil
}

// Suggest uses verified sibling ancestry, never a caller-supplied ancestor.
// A clean line merge may still be semantically wrong. The returned ID
// binds acceptance to the bytes the reviewer saw.
func (c *Client) Suggest(ctx context.Context, s Scope, e Edit) ([]byte, ID, error) {
	p, err := c.PreviewSiblings(ctx, s, e)
	if err != nil {
		return nil, ID{}, err
	}
	if p.Review == (ID{}) {
		return nil, ID{}, ErrConflict
	}
	return p.Text, p.Review, nil
}

// PreviewSiblings also allows a human to compare two valid texts when
// the edits overlap. A blocked suggestion never has a review ID.
func (c *Client) PreviewSiblings(ctx context.Context, s Scope, e Edit) (*Comparison, error) {
	v, err := c.review(ctx, s, e)
	if err != nil {
		return nil, err
	}
	defer v.close()
	heads := v.heads(e.Name)
	if len(heads) != 2 {
		return nil, ErrConflict
	}
	base, err := v.parent(e)
	if err != nil {
		return nil, err
	}
	defer wipe(base)
	var data [3][]byte
	defer func() {
		for i := range data {
			clear(data[i])
		}
	}()
	for i, x := range []*wire.ArtifactValue{base, v.live[heads[0]].Value, v.live[heads[1]].Value} {
		if x == nil {
			return nil, ErrConflict
		}
		if d, _ := descriptor(x); d != nil {
			clear(d.Key)
			if d.Size > previewBytes {
				return nil, ErrLimit
			}
		}
		data[i], err = readAll(s, x, c.reader(ctx))
		if err != nil {
			return nil, err
		}

	}
	if !previewText(data[1]) || !previewText(data[2]) {
		return nil, ErrConflict
	}
	p := &Comparison{Decision: keepSeparate, Inputs: []string{string(data[1]), string(data[2])}}
	if previewText(data[0]) {
		p.Inputs = append(p.Inputs, string(data[0]))
	}
	out, err := combine(data[0], data[1], data[2])
	if err == nil {
		p.Decision, p.Text, p.Review = proposeMerge, out, c.mergeReview(s, e, out)
	}
	return p, nil
}

// The same text can be proposed to two different reviewers or audiences.
// Expected commits to the file and both versions. All fields after the
// domain are fixed-width, including the validated version token.
func (c *Client) mergeReview(s Scope, e Edit, out []byte) ID {
	genesis, content := c.Genesis(), hash(out)
	return hash(bytes.Join([][]byte{
		[]byte("enbu.next.merge.review.5"), genesis[:], c.id[:], s[:],
		e.Anchor[:], []byte(e.Expected), content[:],
	}, nil))
}

func (c *Client) Accept(ctx context.Context, s Scope, e Edit, digest ID) (ID, error) {
	data, h, err := c.Suggest(ctx, s, e)
	if err != nil {
		return ID{}, err
	}
	defer clear(data)
	if h != digest {
		return ID{}, ErrConflict
	}
	e.Resolve, e.Data = true, data
	return c.Share(ctx, s, []Edit{e})
}

// Select restores a soft deletion (zero version), keeps one conflicting
// version, or copies a chosen version under a previously unused or deleted name.
// The source is verified all the way to EOF before publishing a new stream.
func (c *Client) Select(ctx context.Context, s Scope, e Edit, version ID, copyAs string) (ID, error) {
	v, err := c.review(ctx, s, e)
	if err != nil {
		return ID{}, err
	}
	defer v.close()
	heads := v.heads(e.Name)
	var x *wire.ArtifactValue
	if version == (ID{}) {
		for _, head := range heads {
			if v.live[head].Value != nil {
				return ID{}, ErrConflict
			}
		}
		x, err = v.parent(e)
		defer wipe(x)
	} else {
		if len(heads) < 2 {
			return ID{}, ErrConflict
		}
		x, err = v.choose(e.Name, version)
	}
	if err != nil {
		return ID{}, err
	}
	if x == nil {
		return ID{}, ErrMissing
	}
	e.Resolve = true
	if copyAs != "" {
		if e, err = c.vacantEdit(ctx, s, e.Anchor, copyAs, e.Reuse); err != nil {
			return ID{}, err
		}
	}
	return c.republish(ctx, s, e, x, nil)
}
