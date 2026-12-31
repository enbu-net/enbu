package main

import "github.com/enbu-net/enbu/pkg/next"

// withheld names work that a published checkpoint left out. The device
// that made it keeps a draft. Never drop such a change without a notice.
type withheld struct {
	Scope    string   `json:"scope"`
	Author   string   `json:"author"`
	Names    []string `json:"names"`
	Unusable bool     `json:"unusable,omitempty"`
}

func projectWithheld(list []next.Withheld) []withheld {
	out := make([]withheld, 0, len(list))
	for i := range list {
		w := &list[i]
		out = append(out, withheld{Scope: hexValue(w.Scope[:]), Author: hexValue(w.Author[:]), Names: w.Names, Unusable: w.Unusable})
	}
	return out
}

// An operation can publish a checkpoint and then fail, so report both.
func (s *session) reportWithheld(r *response) *response {
	if s.c != nil {
		r.Withheld = append(r.Withheld, projectWithheld(s.c.TakeWithheld())...)
	}
	return r
}
