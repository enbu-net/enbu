package main

import (
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

type environment struct {
	Archived bool      `json:"archived,omitempty"`
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Role     next.Role `json:"role"`
}

type view struct {
	Multiple    bool            `json:"multiple,omitempty"`
	Unfinished  bool            `json:"unfinished,omitempty"`
	Catalog     string          `json:"catalog,omitempty"`
	Total       int             `json:"total,omitempty"`
	Store       string          `json:"store"`
	Environment environment     `json:"environment"`
	Device      string          `json:"device"`
	Owner       string          `json:"owner"`
	Guardians   []string        `json:"guardians,omitempty"`
	Anchor      string          `json:"anchor"`
	Files       []fileInfo      `json:"files"`
	Members     []member        `json:"members"`
	Applied     int             `json:"applied"`
	Invalid     int             `json:"invalid"`
	Waiting     int             `json:"waiting"`
	Withheld    []withheld      `json:"withheld,omitempty"`
	Cleanup     uint64          `json:"cleanup"`
	Rewriting   int             `json:"rewriting"`
	Protection  next.Protection `json:"protection"`
	Pending     []pending       `json:"pending"`
}

type member struct {
	ID    string    `json:"id"`
	Label string    `json:"label"`
	Role  next.Role `json:"role"`
}
type fileInfo struct {
	Scope      string    `json:"scope,omitempty"`
	Label      string    `json:"label,omitempty"`
	Restorable bool      `json:"restorable,omitempty"`
	Related    bool      `json:"related,omitempty"`
	Name       string    `json:"name"`
	Expected   string    `json:"expected"`
	Versions   []version `json:"versions"`
}
type version struct {
	ID      string `json:"id"`
	Author  string `json:"author"`
	Size    string `json:"size"`
	Deleted bool   `json:"deleted"`
}
type pending struct {
	MoveFrom   string   `json:"moveFrom,omitempty"`
	Remote     bool     `json:"remote,omitempty"`
	Paused     bool     `json:"paused,omitempty"`
	Names      []string `json:"names,omitempty"`
	Deletions  int      `json:"deletions,omitempty"`
	Unreadable bool     `json:"unreadable,omitempty"`
	ID         string   `json:"id"`
	Scope      string   `json:"scope"`
	Name       string   `json:"name,omitempty"`
	Confirmed  string   `json:"confirmed,omitempty"`
	Published  bool     `json:"published"`
	Review     bool     `json:"review"`
}

func hexValue(id []byte) string { return hex.EncodeToString(id) }
func parseHex(value string, buf []byte) error {
	if len(value) != len(buf)*2 {
		return next.ErrInvalid
	}
	if _, err := hex.Decode(buf, []byte(value)); err != nil {
		return next.ErrInvalid
	}
	return nil
}
func parseScope(value string) (next.Scope, error) {
	var s next.Scope
	err := parseHex(value, s[:])
	return s, err
}

func (s *session) env(st *next.Status) environment {
	return environment{ID: hexValue(st.Scope[:]), Label: st.Label, Archived: st.Archived, Role: st.Members[s.c.Device()]}
}

func (s *session) environments(r *response) error {
	if err := s.c.Refresh(s.ctx); err != nil {
		return err
	}
	for _, scope := range s.c.Info().Scopes {
		st, err := s.c.Describe(s.ctx, scope)
		if errors.Is(err, next.ErrDenied) {
			continue
		}
		if err != nil {
			return err
		}
		r.Environments = append(r.Environments, s.env(st))
	}
	return nil
}

// A foreground operation may have learned a newer membership before
// this tick. Compare against the visible view, not just the previous tick.
func (s *session) maintain(o *operation, r *response) error {
	before := s.c.Info()
	busy, cleanup := s.c.Unfinished(), s.c.CleanupRemaining()
	m, err := s.c.Maintain(s.ctx)
	r.Count, r.More = m.Deleted, m.More
	r.Withheld = projectWithheld(m.Withheld)
	after := s.c.Info()
	r.Changed = m.Retried > 0 || busy != s.c.Unfinished() || cleanup != s.c.CleanupRemaining() || before.Pending != after.Pending
	if o.Scope == "" || o.Anchor == "" {
		r.Changed = r.Changed || m.Advanced || before.Number != after.Number || m.Deleted > 0
	} else {
		// A writer may have a newly stale draft in a different environment.
		r.Changed = r.Changed || s.stale(o) || (after.Pending > 0 && before.Number != after.Number)
	}
	if err == nil && !r.Changed && o.Scope != "" && o.Anchor != "" {
		scope, parseErr := parseScope(o.Scope)
		if parseErr != nil {
			return parseErr
		}
		r.Changed, err = s.c.ListingDue(s.ctx, scope)
	}
	return err
}

func (s *session) stale(o *operation) bool {
	if o.Scope == "" || o.Anchor == "" {
		return false
	}
	id, err := parseScope(o.Scope)
	var a next.ID
	return err != nil || parseHex(o.Anchor, a[:]) != nil || !s.c.AtAnchor(id, a)
}

func (s *session) status(o *operation, r *response) error {
	scope := o.Scope
	load := s.c.Sync
	if o.Paged {
		load = s.c.Listing
	}
	var scopes []next.Scope
	if scope == "" {
		if err := s.c.Refresh(s.ctx); err != nil {
			return err
		}
		scopes = s.c.Info().Scopes
	} else {
		id, err := parseScope(scope)
		if err != nil {
			return err
		}
		scopes = []next.Scope{id}
	}
	for _, id := range scopes {
		st, err := load(s.ctx, id)
		if errors.Is(err, next.ErrDenied) {
			// Neither cursor may expose the previous listing after revocation.
			s.index, s.visible = nil, nil
			if scope == "" {
				continue
			}
		}
		if err != nil {
			return err
		}
		r.View = s.project(st)
		return nil
	}
	// A revoked device must still be able to recover its own drafts.
	r.View = &view{Unfinished: s.c.Unfinished(), Store: s.url, Cleanup: s.c.CleanupRemaining(), Pending: s.pending(), Files: []fileInfo{}, Members: []member{}}
	return nil
}

func (s *session) project(st *next.Status) *view {
	info := s.c.Info()
	me := s.c.Device()
	v := &view{Multiple: len(info.Scopes) > 1, Unfinished: s.c.Unfinished(), Store: s.url, Cleanup: s.c.CleanupRemaining(), Device: hexValue(me[:]), Owner: hexValue(info.Owner[:]), Environment: s.env(st),
		Anchor: hexValue(st.Anchor[:]), Files: make([]fileInfo, 0, len(st.Files)),
		Members: make([]member, 0, len(st.Members)), Applied: st.Applied, Invalid: st.Invalid,
		Waiting: st.Waiting, Withheld: projectWithheld(st.Withheld), Protection: st.Protection, Rewriting: st.Rewriting, Pending: s.pending()}
	for _, g := range info.Guardians {
		v.Guardians = append(v.Guardians, hexValue(g[:]))
	}
	for id, role := range st.Members {
		v.Members = append(v.Members, member{ID: hexValue(id[:]), Label: st.Labels[id], Role: role})
	}
	slices.SortFunc(v.Members, func(a, b member) int { return strings.Compare(a.ID, b.ID) })
	for _, f := range st.Files {
		v.Files = append(v.Files, projectFile(f))
	}
	return v
}
func projectFile(f next.File) fileInfo {
	row := fileInfo{Restorable: f.Restorable, Related: f.Related, Name: f.Name, Expected: f.Token, Versions: make([]version, 0, len(f.Versions))}
	for _, x := range f.Versions {
		row.Versions = append(row.Versions, version{ID: hexValue(x.ID[:]), Author: hexValue(x.Author[:]), Deleted: x.Deleted, Size: strconv.FormatUint(x.Size, 10)})
	}
	return row
}

func (s *session) pending() []pending {
	list := []pending{}
	if p, ok := s.c.Progress(); ok {
		list = append(list, pending{MoveFrom: p.MoveFrom, ID: hexValue(p.ID[:]), Scope: hexValue(p.Scope[:]), Name: p.Name, Confirmed: strconv.FormatUint(p.Confirmed, 10), Review: p.NeedsReview})
	}
	drafts := s.c.Drafts()
	for i := range drafts {
		p := &drafts[i]
		var name string
		if len(p.Names) == 1 && p.Deletions == 0 {
			name = p.Names[0]
		}
		list = append(list, pending{
			Remote: p.Remote, Paused: p.Paused, Name: name, ID: hexValue(p.ID[:]), Scope: hexValue(p.Scope[:]), Published: p.Published, Review: p.Review,
			Names: p.Names, Deletions: p.Deletions, Unreadable: p.Unreadable,
		})
	}
	return list
}
