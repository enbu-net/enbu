package main

import "github.com/enbu-net/enbu/pkg/next"

func (s *session) configure(o *operation, scope next.Scope) error {
	e, err := o.edit()
	if err != nil || e.Anchor == (next.ID{}) {
		return next.ErrInvalid
	}
	if o.Action == actRename {
		_, err = s.c.Rename(s.ctx, scope, e, o.CopyAs)
		return err
	}
	return s.c.ConfigureEnvironment(s.ctx, scope, e.Anchor, o.Label, o.Archived)
}
