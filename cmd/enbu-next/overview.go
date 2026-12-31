package main

import (
	"cmp"
	"errors"
	"math"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

func (s *session) inspectFiles(scope next.Scope) (*next.Status, error) {
	st, err := s.c.InspectFiles(s.ctx, scope)
	if errors.Is(err, next.ErrDenied) {
		// A secondary view can be first to learn that access to the main
		// window's environment ended. Retire both page cursors in that case.
		id := hexValue(scope[:])
		if s.index != nil && s.index.scope == id {
			s.index = nil
		}
		if s.visible != nil && s.visible.scope == id {
			s.visible = nil
		}
	}
	return st, err
}

// Keep equal names from different environments distinct. This view is
// read-only and is never a source of implicit publication targets.
func (s *session) overview(o *operation, r *response) error {
	if len(o.Scopes) == 0 || o.Offset < 0 {
		return next.ErrInvalid
	}
	seen := map[next.Scope]bool{}
	query := strings.ToLower(strings.TrimSpace(o.Name))
	var files []overviewItem
	limit := min(o.Offset, math.MaxInt-pageRows) + pageRows
	for _, raw := range o.Scopes {
		scope, err := parseScope(raw)
		if err != nil || seen[scope] {
			return next.ErrInvalid
		}
		seen[scope] = true
		st, err := s.inspectFiles(scope)
		if err != nil {
			return err
		}
		var count int
		files, count = mergeOverview(files, st, query, limit)
		r.Count += count
	}
	start := min(o.Offset, len(files))
	r.Rows = make([]fileInfo, 0, len(files)-start)
	for _, f := range files[start:] {
		row := projectFile(f.file)
		row.Scope, row.Label = f.scope, f.label
		r.Rows = append(r.Rows, row)
	}
	r.More = len(files) < r.Count
	return nil
}

type overviewItem struct {
	scope, label string
	file         next.File
}

func (a overviewItem) before(b overviewItem) bool {
	return cmp.Or(strings.Compare(a.file.Name, b.file.Name), strings.Compare(a.label, b.label), strings.Compare(a.scope, b.scope)) < 0
}

// Scope listings already arrive sorted by name. Merge only through the
// requested page and defer converting version IDs until a row is shown.
func mergeOverview(old []overviewItem, st *next.Status, query string, limit int) ([]overviewItem, int) {
	scope := hexValue(st.Scope[:])
	merged := make([]overviewItem, 0, min(limit, len(old)+len(st.Files)))
	count := 0
	for _, file := range st.Files {
		if query != "" && !strings.Contains(strings.ToLower(file.Name), query) {
			continue
		}
		count++
		row := overviewItem{scope: scope, label: st.Label, file: file}
		for len(merged) < limit && len(old) > 0 && old[0].before(row) {
			merged = append(merged, old[0])
			old = old[1:]
		}
		if len(merged) < limit {
			merged = append(merged, row)
		}
	}
	return append(merged, old[:min(len(old), limit-len(merged))]...), count
}
