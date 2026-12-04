package storage

import (
	"slices"
	"sync"
)

// Listing keeps one listing of every name in a storage and answers the
// questions of one operation from it. A backend whose only listing is of
// everything (an OCI registry lists all tags of the repository) would
// otherwise page through all of it for each kind and scope it is asked about.
//
// A question asked a second time lists again: whoever asks twice is checking
// for something new, as a write does just before it publishes. Every other
// question is answered as of the newest listing, which is as stale as a
// listing may be anyway, and names this store published or deleted since are
// added and dropped, so a store always sees its own writes. The zero value is
// ready to use; one Listing serves one operation.
type Listing struct {
	mu    sync.Mutex
	names []string
	have  bool
	asked map[string]bool
}

// Names returns every name in storage for question, calling list when there
// is no listing yet or question was already answered from this one. The
// caller must not change the slice.
func (l *Listing) Names(question string, list func() ([]string, error)) ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.have || l.asked[question] {
		names, err := list()
		if err != nil {
			return nil, err
		}
		l.names, l.have, l.asked = names, true, map[string]bool{}
	}
	l.asked[question] = true
	return l.names, nil
}

// Known answers question from the listing there is, without listing: false
// when there is none or it already answered question.
func (l *Listing) Known(question string) ([]string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.have || l.asked[question] {
		return nil, false
	}
	l.asked[question] = true
	return l.names, true
}

// Published adds a name this store published.
func (l *Listing) Published(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.have && !slices.Contains(l.names, name) {
		// A new slice: an answer already given stays as it was.
		l.names = append(slices.Clone(l.names), name)
	}
}

// Deleted drops a name this store deleted.
func (l *Listing) Deleted(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if i := slices.Index(l.names, name); i >= 0 {
		l.names = slices.Delete(slices.Clone(l.names), i, i+1)
	}
}
