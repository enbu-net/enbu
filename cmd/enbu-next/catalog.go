package main

import (
	"cmp"
	"crypto/rand"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

const pageRows = 100

// Keep an immutable listing in the native session. The webview
// receives at most one page at a time. A row number is never authority
// for a mutation: the caller must still submit name, token and anchor.
type catalog struct {
	id, scope, anchor string
	files             []fileInfo
	query             string
	bySize            bool
	order             []int
}

func (s *session) paginate(v *view, visible string) {
	// An idle refresh may finish while someone is starting a search or
	// reviewing a dialog. Keep only that displayed cursor and the new page.
	s.visible = s.cursor(visible)
	if s.visible != nil && s.visible.scope != v.Environment.ID {
		s.visible = nil
	}
	s.index = nil
	if len(v.Files) <= pageRows {
		return
	}
	v.Catalog, v.Total = rand.Text(), len(v.Files)
	s.index = &catalog{id: v.Catalog, scope: v.Environment.ID, anchor: v.Anchor, files: v.Files}
	v.Files = v.Files[:pageRows:pageRows]
}

func (s *session) cursor(id string) *catalog {
	if s.index != nil && id == s.index.id {
		return s.index
	}
	if s.visible != nil && id == s.visible.id {
		return s.visible
	}
	return nil
}

func (s *session) browse(o *operation, r *response) error {
	c := s.cursor(o.Catalog)
	if c == nil || o.Scope != c.scope || o.Anchor != c.anchor || o.Offset < 0 {
		return next.ErrConflict
	}
	if o.Exact {
		i, found := slices.BinarySearchFunc(c.files, o.Name, func(f fileInfo, name string) int { return strings.Compare(f.Name, name) })
		if found {
			r.Rows = c.files[i : i+1]
		}
		return nil
	}
	query := strings.ToLower(strings.TrimSpace(o.Name))
	if c.order == nil || query != c.query || o.SortSize != c.bySize {
		c.filter(query, o.SortSize)
	}
	if o.Offset > len(c.order) {
		return next.ErrConflict
	}
	end := o.Offset + min(pageRows, len(c.order)-o.Offset)
	r.More = end < len(c.order)
	r.Count = len(c.order)
	for _, i := range c.order[o.Offset:end] {
		r.Rows = append(r.Rows, c.files[i])
	}
	return nil
}

func (c *catalog) filter(q string, bySize bool) {
	c.query, c.bySize = q, bySize
	c.order = make([]int, 0, min(pageRows, len(c.files)))
	for i := range c.files {
		if q == "" || strings.Contains(strings.ToLower(c.files[i].Name), q) {
			c.order = append(c.order, i)
		}
	}
	if bySize {
		slices.SortFunc(c.order, func(i, j int) int {
			a, b := c.files[i].Versions[0].Size, c.files[j].Versions[0].Size
			return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(b, a), cmp.Compare(i, j))
		})
	}
}
