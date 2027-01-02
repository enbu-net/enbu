package main

import (
	"crypto/rand"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/next"
)

type selection struct {
	Scope   string `json:"scope"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Save only explicitly selected versions in a fresh, private directory.
// A scope component distinguishes identical names. All descendants are
// confined by os.Root.
func (s *session) saveGroup(o *operation, r *response) error {
	if len(o.Selections) == 0 || o.Path == "" {
		return next.ErrInvalid
	}
	items, err := exportPaths(o.Selections)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(o.Path)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	name := "enbu-" + rand.Text()[:12]
	if err := root.Mkdir(name, 0o700); err != nil {
		return err
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	for _, x := range items {
		r.Name = x.name
		if err := s.saveItem(dir, x); err != nil {
			r.LocalName = name
			return err
		}
		r.Count++
	}
	r.Name = name
	return nil
}

type exportItem struct {
	scope      next.Scope
	id         next.ID
	path, name string
}

// Logical names can include both "docs" and "docs/a" in one environment.
// Reject such a selection before publishing any files. A later, concurrent
// filesystem collision is still handled by publishVerified without overwrite.
func exportPaths(selections []selection) ([]exportItem, error) {
	items := make([]exportItem, 0, len(selections))
	seen := make(map[string]bool, len(selections))
	for _, x := range selections {
		scope, err := parseScope(x.Scope)
		var id next.ID
		if err != nil || !next.ValidFileName(x.Name) || parseHex(x.Version, id[:]) != nil || id == (next.ID{}) {
			return nil, next.ErrInvalid
		}
		path, err := filepath.Localize(x.Name)
		if err != nil || !filepath.IsLocal(path) {
			return nil, next.ErrInvalid
		}
		path = filepath.Join(hexValue(scope[:]), path)
		if seen[path] {
			return nil, os.ErrExist
		}
		seen[path] = true
		items = append(items, exportItem{scope: scope, id: id, name: x.Name, path: path})
	}
	for _, item := range items {
		for p := filepath.Dir(item.path); p != "."; p = filepath.Dir(p) {
			if seen[p] {
				return nil, os.ErrExist
			}
		}
	}
	return items, nil
}

func (s *session) saveItem(dir *os.Root, x exportItem) error {
	parent := filepath.Dir(x.path)
	if err := dir.MkdirAll(parent, 0o700); err != nil {
		return err
	}
	folder, err := dir.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer func() { _ = folder.Close() }()
	local, err := filepath.Abs(filepath.Join(dir.Name(), x.path))
	if err != nil {
		return err
	}
	_, err = s.c.Export(s.ctx, x.scope, x.name, x.id, local, func(write func(io.Writer) error) error {
		return publishVerified(folder, filepath.Base(x.path), write)
	})
	return err
}
