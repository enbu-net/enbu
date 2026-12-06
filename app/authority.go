package app

import (
	"github.com/enbu-net/enbu/pkg/protocol"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// authority is protocol.Authority over this session's Control DAG for
// resource, keeping its answers until the session loads the DAG again.
func (s *session) authority(resource string) *protocol.Authority {
	if s.writers == nil {
		s.writers = map[string]map[protocol.Between]bool{}
	}
	memo := s.writers[resource]
	if memo == nil {
		memo = map[protocol.Between]bool{}
		s.writers[resource] = memo
	}
	get := func(c string) (*wsp.Verified, bool) { return s.view.Get(digest.Digest(c)) }
	return &protocol.Authority{
		Since: func(from, head string) []string {
			controls := s.view.Since(digest.Digest(from), digest.Digest(head))
			out := make([]string, len(controls))
			for i, c := range controls {
				out[i] = string(c.Digest)
			}
			return out
		},
		Parents: func(c string) []string {
			if v, ok := get(c); ok {
				return digestStrings(v.Parents)
			}
			return nil
		},
		CountedParents: func(c string) []string {
			if v, ok := get(c); ok {
				return digestStrings(s.view.CountedParents(v))
			}
			return nil
		},
		Known: func(c string) bool {
			_, ok := get(c)
			return ok
		},
		MayWrite: func(c, device string) (bool, error) {
			v, ok := get(c)
			if !ok {
				return false, nil
			}
			return s.mayWriteAt(v, signing.DeviceID(device), resource)
		},
		TakeoverHeads: func(c string) []string {
			if v, ok := get(c); ok {
				return digestStrings(v.TakeoverHeads(resource))
			}
			return nil
		},
		Records: func(c string) []string {
			if v, ok := get(c); ok {
				return digestStrings(v.CompactionRecords(resource))
			}
			return nil
		},
		Memo: memo,
	}
}

// authored is st as protocol.Authority judges it.
func authored(st *wsp.VerifiedState) protocol.Authored {
	return protocol.Authored{Rev: string(st.Digest), Author: string(st.Author), Control: string(st.Control)}
}
