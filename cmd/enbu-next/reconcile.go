package main

import "github.com/enbu-net/enbu/pkg/next"

func (s *session) resolve(o *operation, r *response, scope next.Scope) error {
	e, err := o.edit()
	if err != nil {
		return err
	}
	var digest, id next.ID
	switch o.Action {
	case actSuggest:
		if o.Preview && o.ShowInputs {
			p, err := s.c.PreviewSiblings(s.ctx, scope, e)
			if err != nil {
				return err
			}
			defer clear(p.Text)
			r.Inputs, r.Decision, r.Text = p.Inputs, p.Decision, string(p.Text)
			if p.Review != (next.ID{}) {
				r.ID = hexValue(p.Review[:])
			}
			return nil
		}
		data, h, err := s.c.Suggest(s.ctx, scope, e)
		if err != nil {
			return err
		}
		defer clear(data)
		r.ID = hexValue(h[:])
		if o.Preview {
			r.Text = string(data)
		}
		return nil
	case actMerge:
		if parseHex(o.ID, digest[:]) != nil {
			return next.ErrInvalid
		}
		id, err = s.c.Accept(s.ctx, scope, e, digest)
	case actSelect:
		if parseHex(o.Version, digest[:]) != nil || digest == (next.ID{}) {
			return next.ErrInvalid
		}
		id, err = s.c.Select(s.ctx, scope, e, digest, o.CopyAs)
	case actUndo:
		id, err = s.c.Select(s.ctx, scope, e, next.ID{}, "")
	default:
		return next.ErrInvalid
	}
	if err == nil {
		r.ID = hexValue(id[:])
	}
	return err
}

// Warn on a busy operation, stale draft, unconfirmed change or unfinished
// cleanup. TryLock avoids waiting for a blocked transfer from a UI callback.
func (d *Desktop) needsWarning() bool {
	if !d.mu.TryLock() {
		return true
	}
	defer d.mu.Unlock()
	if d.session == nil || d.session.c == nil {
		return false
	}
	return d.session.c.Unfinished()
}
