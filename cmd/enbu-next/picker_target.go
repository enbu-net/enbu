package main

import (
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/next"
)

// Bind the visible destination to the selected scope and native path.
// A renamed download or a previous "keep both" can have a different local name.
type pickerTarget struct {
	scope     next.Scope
	name      string
	localName string
}

func (s *session) pickerTarget(scope, path string) (pickerTarget, error) {
	if s.c == nil {
		return pickerTarget{}, next.ErrDenied
	}
	id, err := s.selected(scope)
	if err != nil {
		return pickerTarget{}, err
	}
	name, err := s.c.CopyTarget(id, path)
	if err != nil {
		return pickerTarget{}, err
	}
	base := next.NormalizeName(filepath.Base(path))
	if name == "" {
		if err := next.CheckFileName(base); err != nil {
			return pickerTarget{}, err
		}
	}
	if name == "" || name == base {
		return pickerTarget{scope: id, name: base}, nil
	}
	return pickerTarget{scope: id, name: name, localName: base}, nil
}

func (p pickerTarget) matches(s *session, o *operation) bool {
	if s.c == nil || o.Name != p.name {
		return false
	}
	id, err := s.selected(o.Scope)
	return err == nil && id == p.scope
}
