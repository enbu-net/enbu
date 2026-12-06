package app

import (
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// keepVouchers adds to kept every revision of resource a Control lists as a
// takeover above floor, with the history between it and floor. A revision
// from floor up may be trusted only because such a Control vouched for it
// through a revision built on it (session.vouched), the floor included,
// whose record counts only while what made it count can still be shown:
// removing that revision, though readers set it aside, would set them aside
// too and roll the environment back.
func (s *session) keepVouchers(sv *wsp.StateView, resource string, floor digest.Digest, kept map[digest.Digest]bool) {
	below := sv.Graph.Ancestors(floor)
	for _, d := range s.view.Digests() {
		c, ok := s.view.Get(d)
		if !ok {
			continue
		}
		for _, listed := range c.TakeoverHeads(resource) {
			history := sv.Graph.Ancestors(listed)
			if !history[floor] {
				continue
			}
			for rev := range history {
				if !below[rev] {
					kept[rev] = true
				}
			}
		}
	}
}
