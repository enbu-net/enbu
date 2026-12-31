package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

type pickedItem struct {
	name, path string
	info       os.FileInfo
}
type fileGroup struct {
	token, scope, anchor string
	items                []pickedItem
	skipped              int
}

func partial(r *response, msg string) string {
	if r.LocalName != "" {
		return fmt.Sprintf("「%s」に %d 件を保存しました。%s %s", r.LocalName, r.Count, r.Name, msg)
	}
	if r.Code == "exists" && r.Name == "" {
		return "同じ場所に保存できない名前が含まれています。別々に選んで保存してください。"
	}
	return fmt.Sprintf("完了 %d 件、スキップ %d 件。%s %s", r.Count, r.Skipped, r.Name, msg)
}

func (d *Desktop) bulk(o *operation) *response {
	if d.session.c == nil || o.Scope == "" {
		return failure(next.ErrDenied)
	}
	if !o.Preview || o.ID != "" {
		g := d.group
		if g == nil || o.ID != g.token || g.scope != o.Scope || g.anchor != o.Anchor {
			return failure(next.ErrConflict)
		}
		if o.Preview {
			return g.page(o.Offset)
		}
		d.group = nil
		o.group = g
		return d.session.call(o)
	}
	d.group = nil
	d.ticket, d.path, d.selected = "", "", nil
	paths, err := d.pickGroup(o.Folder)
	if err != nil {
		return failure(err)
	}
	if len(paths) == 0 {
		return failure(errCancel)
	}
	g, err := collectFiles(d.session.ctx, paths, o.Folder)
	if err != nil {
		return failure(err)
	}
	g.scope, g.anchor = o.Scope, o.Anchor
	d.group = g
	return g.page(0)
}
func (d *Desktop) pickGroup(folder bool) ([]string, error) {
	if !folder {
		return d.many()
	}
	path, err := d.directory()
	if path == "" {
		return nil, err
	}
	return []string{path}, err
}
func (g *fileGroup) page(offset int) *response {
	if offset < 0 || offset > len(g.items) {
		return failure(next.ErrInvalid)
	}
	end := offset + min(pageRows, len(g.items)-offset)
	r := &response{OK: true, ID: g.token, Count: len(g.items), More: end < len(g.items), Skipped: g.skipped}
	for _, x := range g.items[offset:end] {
		r.Names = append(r.Names, x.name)
	}
	return r
}

func collectFiles(ctx context.Context, paths []string, folder bool) (*fileGroup, error) {
	g := &fileGroup{token: rand.Text()}
	if len(paths) == 0 || folder && len(paths) != 1 {
		return nil, next.ErrInvalid
	}
	seen := map[string]bool{}
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if folder {
			info, err := os.Lstat(abs)
			if err != nil || !info.IsDir() || filepath.Dir(abs) == abs {
				return nil, next.ErrInvalid
			}
			err = filepath.WalkDir(abs, g.visitor(ctx, filepath.Dir(abs), seen))
			if err != nil {
				return nil, err
			}
		} else if err := g.add(ctx, abs, filepath.Base(abs), seen); err != nil {
			return nil, err
		}
	}
	return g, nil
}

func (g *fileGroup) visitor(ctx context.Context, base string, seen map[string]bool) fs.WalkDirFunc {
	return func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".") || d.Type()&os.ModeSymlink != 0 {
			g.skipped++
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name, err := filepath.Rel(base, path)
		if err != nil {
			return err
		}
		return g.add(ctx, path, filepath.ToSlash(name), seen)
	}
}

func (g *fileGroup) add(ctx context.Context, path, name string, seen map[string]bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if seen[name] {
		return next.ErrConflict
	}
	if !next.ValidFileName(name) {
		return next.ErrInvalid
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return next.ErrInvalid
	}
	seen[name] = true
	g.items = append(g.items, pickedItem{name: name, path: path, info: info})
	return nil
}

func (s *session) uploadFiles(o *operation, r *response, scope next.Scope) error {
	if o.group == nil {
		g, err := collectFiles(s.ctx, o.Files, o.Folder)
		if err != nil {
			return err
		}
		if o.Preview {
			*r = *g.page(o.Offset)
			r.ID = ""
			return nil
		}
		o.group = g
	}
	r.Skipped = o.group.skipped
	e, err := o.edit()
	if err != nil || e.Anchor == (next.ID{}) {
		return next.ErrInvalid
	}
	st, err := s.inspectFiles(scope)
	if err != nil {
		return err
	}
	if st.Anchor != e.Anchor {
		return next.ErrLate
	}
	return s.sendGroup(o, r, st)
}
func (s *session) sendGroup(o *operation, r *response, st *next.Status) error {
	scope, anchor, waiting := st.Scope, st.Anchor, st.Applied
	existing := map[string]bool{}
	for _, f := range st.Files {
		existing[f.Name] = true
	}
	for _, item := range o.group.items {
		if existing[item.name] {
			r.Skipped++
			continue
		}
		r.Name = item.name
		if waiting >= next.CutThreshold && st.Members[s.c.Device()] == next.Owner {
			nextAnchor, err := s.c.CheckpointBatch(s.ctx, scope, anchor)
			if err != nil {
				return err
			}
			anchor, waiting = nextAnchor, 0
		}
		op := &operation{source: item.info, Name: item.name, Path: item.path, Anchor: hexValue(anchor[:])}
		_, err := s.upload(op, r, scope)
		if err != nil {
			return err
		}
		r.Count++
		waiting++
	}
	r.Name = ""
	return nil
}
