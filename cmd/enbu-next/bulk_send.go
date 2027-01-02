package main

import "github.com/enbu-net/enbu/pkg/next"

// deletedNames maps each name to its token when only deletions remain, or to
// an empty token when it still holds a shared file.
func deletedNames(st *next.Status) map[string]string {
	names := make(map[string]string, len(st.Files))
	for _, f := range st.Files {
		names[f.Name] = f.Token
		for _, v := range f.Versions {
			if !v.Deleted {
				names[f.Name] = ""
				break
			}
		}
	}
	return names
}

// observeGroup remembers which selected names were deleted when the person
// reviewed the list. Only those exact deletions may be replaced later.
func (s *session) observeGroup(g *fileGroup) error {
	scope, err := parseScope(g.scope)
	if err != nil {
		return err
	}
	st, err := s.inspectFiles(scope)
	if err != nil {
		return err
	}
	g.observe(st)
	return nil
}

func (g *fileGroup) observe(st *next.Status) {
	g.observed = map[string]string{}
	names := deletedNames(st)
	for _, item := range g.items {
		if token := names[item.name]; token != "" {
			g.observed[item.name] = token
		}
	}
}

type groupSender struct {
	s       *session
	group   *fileGroup
	current map[string]string
	scope   next.Scope
	anchor  next.ID
	waiting int
	owner   bool
}

func (s *session) sendGroup(o *operation, r *response, st *next.Status) error {
	// The CLI scans the files again, so it has no reviewed deletions.
	b := &groupSender{s: s, group: o.group, current: deletedNames(st), scope: st.Scope, anchor: st.Anchor,
		waiting: st.Applied, owner: st.Members[s.c.Device()] == next.Owner}
	for _, item := range o.group.items {
		// A live file is never replaced, nor is a deletion nobody reviewed.
		if token, known := b.current[item.name]; known && (token == "" || token != o.group.observed[item.name]) {
			r.Skipped++
			continue
		}
		r.Name = item.name
		if err := b.checkpoint(); err != nil {
			return err
		}
		token := b.current[item.name]
		op := &operation{source: item.info, Name: item.name, Path: item.path, Anchor: hexValue(b.anchor[:]), Expected: token, Resolve: token != ""}
		if _, err := s.upload(op, r, b.scope); err != nil {
			return err
		}
		r.Count++
		b.waiting++
	}
	r.Name = ""
	return nil
}

// A checkpoint can also forget old deletions. Read them again so a reviewed
// name that is now simply absent is created instead of reported as changed.
func (b *groupSender) checkpoint() error {
	if b.waiting < next.CutThreshold || !b.owner {
		return nil
	}
	anchor, err := b.s.c.CheckpointBatch(b.s.ctx, b.scope, b.anchor)
	if err != nil {
		return err
	}
	b.anchor, b.waiting = anchor, 0
	if len(b.group.observed) == 0 {
		return nil
	}
	st, err := b.s.inspectFiles(b.scope)
	if err != nil {
		return err
	}
	if st.Anchor != anchor {
		return next.ErrLate
	}
	b.current = deletedNames(st)
	return nil
}
