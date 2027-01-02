package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/next"
)

// The final name is chosen locally, never from untrusted metadata.
// Publish only a complete, verified file. Never replace a concurrent save.
func privateFile(dst string, write func(io.Writer) error) error {
	if _, err := os.Lstat(dst); err == nil {
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(dst))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return publishVerified(root, filepath.Base(dst), write)
}

func writeAndSync(f *os.File, write func(io.Writer) error) error {
	if err := write(f); err != nil {
		return err
	}
	return f.Sync()
}

// Check the same regular file at EOF so a concurrent truncation or
// replacement is not silently published as a complete transfer.
type stableSource struct {
	file     *os.File
	before   os.FileInfo
	count    int64
	progress func(int64)
}

func openSource(path string) (*stableSource, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, next.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	now, err := f.Stat()
	if err != nil || !os.SameFile(info, now) {
		_ = f.Close()
		return nil, next.ErrConflict
	}
	return &stableSource{file: f, before: info}, nil
}

func (s *stableSource) Read(p []byte) (int, error) {
	n, err := s.file.Read(p)
	s.count += int64(n)
	const step = 256 << 20
	if s.progress != nil && s.count/step != (s.count-int64(n))/step {
		s.progress(s.count)
	}
	if errors.Is(err, io.EOF) {
		current, e := os.Lstat(s.file.Name())
		if e != nil || !os.SameFile(s.before, current) || current.Size() != s.count || s.before.Size() != s.count || !current.ModTime().Equal(s.before.ModTime()) {
			return 0, next.ErrConflict
		}
	}
	return n, err
}

func saveBytes(dst string, b []byte) error {
	return privateFile(dst, func(w io.Writer) error { _, err := w.Write(b); return err })
}

func (o *operation) picked() (*stableSource, error) {
	path, err := filepath.Abs(o.Path)
	if err != nil {
		return nil, err
	}
	o.Path = path
	src, err := openSource(path)
	if err != nil {
		return nil, err
	}
	if o.Name == "" {
		o.Name = next.NormalizeName(filepath.Base(path))
	}
	if old := o.source; old != nil && (!os.SameFile(old, src.before) || old.Size() != src.before.Size() || !old.ModTime().Equal(src.before.ModTime())) {
		_ = src.file.Close()
		return nil, next.ErrConflict
	}
	return src, nil
}

func (s *session) compare(o *operation, r *response, scope next.Scope) error {
	src, err := o.picked()
	if err != nil {
		return err
	}
	defer func() { _ = src.file.Close() }()
	e, err := o.edit()
	if err != nil {
		return err
	}
	p, err := s.c.Compare(s.ctx, scope, e, o.Path, src)
	if err != nil {
		return err
	}
	defer clear(p.Text)
	r.Decision = p.Decision
	if o.Preview && o.ShowInputs {
		r.Inputs = p.Inputs
	}
	if p.Review != (next.ID{}) {
		r.ID = hexValue(p.Review[:])
		if o.Preview {
			r.Text = string(p.Text)
		}
	}
	return nil
}

const untracked = "元の版をこの端末に記録できませんでした。次回は共有中の内容と見比べてください。"

func (s *session) upload(o *operation, r *response, scope next.Scope) (next.ID, error) {
	src, err := o.picked()
	if err != nil {
		return next.ID{}, err
	}
	defer func() { _ = src.file.Close() }()
	src.progress = s.progress
	e, err := o.edit()
	if err != nil {
		return next.ID{}, err
	}
	var review next.ID
	if o.Review != "" && (o.Resolve || o.CopyAs != "" || parseHex(o.Review, review[:]) != nil || review == (next.ID{})) {
		return next.ID{}, next.ErrInvalid
	}
	if o.CopyAs != "" {
		if o.Resolve || o.CopyAs == o.Name {
			return next.ID{}, next.ErrInvalid
		}
		if e.Expected, err = s.c.Vacant(s.ctx, scope, e.Anchor, o.CopyAs, o.CopyExpected); err != nil {
			return next.ID{}, err
		}
		e.Name, e.Resolve = o.CopyAs, e.Expected != ""
	}
	id, tracked, err := s.c.UploadCopy(s.ctx, scope, e, o.Path, src, review)
	if err == nil && !tracked {
		r.Message = untracked
	}
	return id, err
}

func (s *session) download(o *operation, r *response, scope next.Scope) error {
	var id next.ID
	if o.Version != "" {
		if err := parseHex(o.Version, id[:]); err != nil {
			return err
		}
	}
	path, err := filepath.Abs(o.Path)
	if err != nil {
		return err
	}
	tracked, err := s.c.Export(s.ctx, scope, o.Name, id, path, func(write func(io.Writer) error) error { return privateFile(path, write) })
	if err == nil && !tracked {
		r.Message = untracked
	}
	return err
}

func (s *session) draft(o *operation) error {
	var id next.ID
	if err := parseHex(o.ID, id[:]); err != nil {
		return err
	}
	switch o.Action {
	case actRetry:
		return s.c.Send(s.ctx, id)
	case actForget:
		return s.c.Forget(id)
	case actCancel:
		p, ok := s.c.Progress()
		if !ok || p.ID != id {
			return next.ErrConflict
		}
		return s.c.Cancel(s.ctx, p)
	default:
		return privateFile(o.Path, func(w io.Writer) error { return s.c.RestoreDraft(s.ctx, id, o.Name, w) })
	}
}

func (o *operation) edit() (next.Edit, error) {
	e := next.Edit{Name: o.Name, Expected: o.Expected, Resolve: o.Resolve, Reuse: o.CopyExpected}
	if o.Anchor != "" {
		if err := parseHex(o.Anchor, e.Anchor[:]); err != nil || e.Anchor == (next.ID{}) {
			return e, next.ErrInvalid
		}
	}
	return e, nil
}
