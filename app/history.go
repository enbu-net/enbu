package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/enbu-net/enbu/pkg/config"
	"maps"
	"slices"
	"sort"
	"time"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

type HistoryEntry struct {
	Index     int       `json:"index"`
	Timestamp time.Time `json:"timestamp"`
	Tag       string    `json:"tag"`
}

type Diff struct {
	Added    []string `json:"added"`
	Removed  []string `json:"removed"`
	Modified []string `json:"modified"`
}

// ListHistory lists the retained revisions of env that changed its secrets,
// oldest first. It is a change log bounded by what storage still holds, not an
// audit log. Revisions that only re-encrypted the same content are left out, as
// are revisions this device cannot decrypt (written before it was a member).
//
// Telling those apart needs each revision decrypted once. What was learned is
// kept in a local index (two flags per revision, never content), so later
// listings decrypt only revisions that are new since.
func (a *App) ListHistory(ctx context.Context, env string) (history []HistoryEntry, err error) {
	defer apperr.NormalizeInto(&err)
	h, err := a.openHistory(ctx, env)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	return h.entries, nil
}

// historyView is the history of one environment with its session still open,
// so the content of an entry is decrypted only when it is asked for.
type historyView struct {
	s        *session
	resource string
	output   string // the environment's .env file now
	entries  []HistoryEntry
	states   map[digest.Digest]*wsp.VerifiedState
	plain    map[digest.Digest]map[string]string // decrypted during this call only
}

func (h *historyView) Close() {
	if h.s != nil {
		h.s.Close()
	}
}

// contentAt is content for a listed entry, counting from 1.
func (h *historyView) contentAt(ctx context.Context, idx int) (map[string]string, error) {
	if idx < 1 || idx > len(h.entries) {
		return nil, invalidHistoryIndexError(idx, len(h.entries))
	}
	d := digest.NewDigestFromEncoded(digest.SHA256, h.entries[idx-1].Tag)
	return h.content(ctx, d)
}

// content returns what restoring revision d brings back: its variables and
// files, without the environment's own name.
func (h *historyView) content(ctx context.Context, d digest.Digest) (map[string]string, error) {
	if m, ok := h.plain[d]; ok {
		return m, nil
	}
	m, err := h.s.decrypt(ctx, h.states[d])
	if err != nil {
		return nil, err
	}
	m = maps.Clone(m)
	// The .env file of a revision from before a rename is the one the
	// environment has now.
	if from := fileKey(envOutput(m)); from != fileKey(h.output) {
		if data, ok := m[from]; ok {
			if _, taken := m[fileKey(h.output)]; !taken {
				m[fileKey(h.output)] = data
				delete(m, from)
			}
		}
	}
	m = withoutEnvMeta(m)
	h.plain[d] = m
	return m, nil
}

func (a *App) openHistory(ctx context.Context, env string) (*historyView, error) {
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	return openHistoryView(ctx, s, resolved.Name)
}

func openHistoryView(ctx context.Context, s *session, env string) (*historyView, error) {
	h := &historyView{s: s, resource: s.resource(env), output: config.DefaultOutput(env), plain: map[digest.Digest]map[string]string{}}
	if err := h.load(ctx, h.resource); err != nil {
		h.Close()
		return nil, err
	}
	return h, nil
}

func (h *historyView) load(ctx context.Context, resource string) error {
	s := h.s
	sv, err := s.loadResource(ctx, resource)
	if IsNotFoundError(err) {
		return nil
	}
	if err != nil {
		return err
	}
	accepted, err := s.cps.Accepted(resource)
	if err != nil {
		return err
	}
	h.states = historyStates(sv, s.trustedHeads(sv, accepted))
	index := s.app.openHistoryIndex(s, resource)
	known := index.load()
	// unreadable notes revisions found unreadable in this call before their
	// flags are complete; known holds only complete flags.
	unreadable := map[digest.Digest]bool{}
	readable := func(d digest.Digest) (bool, error) {
		if f, ok := known[d]; ok {
			return f.Readable, nil
		}
		if unreadable[d] {
			return false, nil
		}
		_, err := h.content(ctx, d)
		var noMatch *agecrypto.NoIdentityMatchError
		if errors.As(err, &noMatch) {
			unreadable[d] = true
			return false, nil
		}
		return err == nil, err
	}
	var listed []digest.Digest
	// Stable traversal makes external reads and failure locations reproducible.
	for _, d := range slices.Sorted(maps.Keys(h.states)) {
		f, ok := known[d]
		if f.Repeats {
			// A cached repeat becomes visible if compaction removed the
			// parent whose content it repeated.
			_, ok = h.states[f.RepeatParent]
		}
		if !ok {
			r, err := readable(d)
			if err != nil {
				return err
			}
			f = historyFlags{}
			if r {
				var complete bool
				if f, complete, err = h.flags(ctx, d, readable); err != nil {
					return err
				}
				if complete {
					known[d] = f
				}
			}
			// What depends on an unreadable revision is not remembered: a key
			// bundle written later can chain its key to this device.
		}
		if !f.Readable {
			continue
		}
		if !f.Repeats {
			listed = append(listed, d)
		}
	}
	index.save(known, h.states)
	keep := map[digest.Digest]bool{}
	for _, d := range listed {
		keep[d] = true
	}
	// An unreadable key epoch still links its readable ancestors and
	// descendants. Filter visibility after sorting the complete verified DAG.
	for _, d := range chronological(h.states) {
		if keep[d] {
			st := h.states[d]
			h.entries = append(h.entries, HistoryEntry{Index: len(h.entries) + 1, Timestamp: time.Unix(st.CreatedAt, 0).UTC(), Tag: d.Encoded()})
		}
	}
	return nil
}

// flags works out whether a readable revision only repeats the content of one
// of its parents, as a re-encryption does. complete is false when a parent it
// could repeat was unreadable, so the answer may change once it is readable.
func (h *historyView) flags(ctx context.Context, d digest.Digest, readable func(digest.Digest) (bool, error)) (f historyFlags, complete bool, err error) {
	f = historyFlags{Readable: true}
	complete = true
	mine, err := h.content(ctx, d)
	if err != nil {
		return f, false, err
	}
	for _, p := range h.states[d].Parents {
		if _, ok := h.states[p]; !ok {
			continue
		}
		ok, err := readable(p)
		if err != nil {
			return f, false, err
		}
		if !ok {
			complete = false
			continue
		}
		parent, err := h.content(ctx, p)
		if err != nil {
			return f, false, err
		}
		if maps.Equal(parent, mine) {
			f.Repeats = true
			f.RepeatParent = p
			return f, true, nil
		}
	}
	return f, complete, nil
}

// historyStates keeps the revisions that lead to the current content: the heads
// a read trusts and their ancestors. Any member can sign a revision that names
// an older Control, so a removed member who can still write to storage can
// publish one; reading sets it aside as a head, and history must too, or
// restoring it would publish its content under the restorer's signature.
func historyStates(sv *wsp.StateView, heads []*wsp.VerifiedState) map[digest.Digest]*wsp.VerifiedState {
	out := map[digest.Digest]*wsp.VerifiedState{}
	for _, h := range heads {
		for d := range sv.Graph.Ancestors(h.Digest) {
			if st, ok := sv.States[d]; ok {
				out[d] = st
			}
		}
	}
	return out
}

// chronological orders revisions so that every revision comes after its
// parents. Between revisions that do not depend on each other it follows the
// recorded time, then the digest, so the order is the same on every device.
// The clock only breaks ties; it can never put a child before its parent.
func chronological(revisions map[digest.Digest]*wsp.VerifiedState) []digest.Digest {
	waiting := map[digest.Digest]int{}
	children := map[digest.Digest][]digest.Digest{}
	var ready []digest.Digest
	for d, r := range revisions {
		for _, p := range r.Parents {
			if _, ok := revisions[p]; ok {
				waiting[d]++
				children[p] = append(children[p], d)
			}
		}
		if waiting[d] == 0 {
			ready = append(ready, d)
		}
	}
	less := func(a, b digest.Digest) bool {
		ta, tb := revisions[a].CreatedAt, revisions[b].CreatedAt
		if ta != tb {
			return ta < tb
		}
		return a < b
	}
	var order []digest.Digest
	for len(ready) > 0 {
		sort.Slice(ready, func(i, j int) bool { return less(ready[i], ready[j]) })
		d := ready[0]
		ready = ready[1:]
		order = append(order, d)
		for _, c := range children[d] {
			if waiting[c]--; waiting[c] == 0 {
				ready = append(ready, c)
			}
		}
	}
	return order
}

func (a *App) DiffHistory(ctx context.Context, env string, fromIdx, toIdx int) (diff *Diff, err error) {
	defer apperr.NormalizeInto(&err)
	h, err := a.openHistory(ctx, env)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	for _, idx := range []int{fromIdx, toIdx} {
		if idx < 1 || idx > len(h.entries) {
			return nil, invalidHistoryIndexError(idx, len(h.entries))
		}
	}
	from, err := h.contentAt(ctx, fromIdx)
	if err != nil {
		return nil, err
	}
	to, err := h.contentAt(ctx, toIdx)
	if err != nil {
		return nil, err
	}
	return diffSecrets(displayKeys(from, h.output), displayKeys(to, h.output)), nil
}

// RestoreHistory publishes the content of a retained revision as a new revision.
func (a *App) RestoreHistory(ctx context.Context, env string, idx int) (err error) {
	defer apperr.NormalizeInto(&err)
	h, err := a.openHistory(ctx, env)
	if err != nil {
		return err
	}
	defer h.Close()
	snapshot, err := h.contentAt(ctx, idx)
	if err != nil {
		return err
	}
	return a.restoreHistory(ctx, h, snapshot)
}

// RestoreHistoryRevision publishes exactly the retained revision shown by the GUI.
func (a *App) RestoreHistoryRevision(ctx context.Context, target EnvironmentTarget, tag string) (err error) {
	defer apperr.NormalizeInto(&err)
	d := digest.NewDigestFromEncoded(digest.SHA256, tag)
	if err := d.Validate(); err != nil || target.WorkspaceID == "" || target.Environment == "" {
		return apperr.New(apperr.CodeInvalidArgument, "a history revision and its environment are required", nil)
	}
	s, resolved, err := a.openEnvironment(ctx, target.Environment)
	if err != nil {
		return err
	}
	if !s.matchesEnvironment(target) {
		s.Close()
		return apperr.New(apperr.CodeConflict, "the history target changed; look at the history again", nil)
	}
	h, err := openHistoryView(ctx, s, resolved.Name)
	if err != nil {
		return err
	}
	defer h.Close()
	for _, entry := range h.entries {
		if entry.Tag == tag {
			snapshot, err := h.content(ctx, d)
			if err != nil {
				return err
			}
			return a.restoreHistory(ctx, h, snapshot)
		}
	}
	return apperr.New(apperr.CodeConflict, "the selected revision is no longer in history; look at the history again", nil)
}

func (a *App) restoreHistory(ctx context.Context, h *historyView, snapshot map[string]string) error {
	s := h.s
	h.s = nil // changeResource closes the session when it finishes.
	cfg := s.cfg
	reopen := func(ctx context.Context) (*session, error) { return a.openSessionWith(ctx, cfg) }
	return a.changeResource(ctx, s, reopen, h.resource, "restore", nil, nil, nil, func(current map[string]string) error {
		// The environment keeps its current name: restoring a revision from
		// before a rename must not undo the rename.
		maps.DeleteFunc(current, func(k, _ string) bool { return !isEnvMetaKey(k) })
		for k, v := range snapshot {
			current[k] = v
		}
		return nil
	})
}

func invalidHistoryIndexError(index, count int) error {
	return apperr.New(
		apperr.CodeInvalidArgument,
		fmt.Sprintf("version %d not found (history has %d entries)", index, count),
		apperr.Params{"index": fmt.Sprint(index)},
	)
}

func diffSecrets(from, to map[string]string) *Diff {
	d := &Diff{}
	for k := range to {
		if _, ok := from[k]; !ok {
			d.Added = append(d.Added, k)
		} else if from[k] != to[k] {
			d.Modified = append(d.Modified, k)
		}
	}
	for k := range from {
		if _, ok := to[k]; !ok {
			d.Removed = append(d.Removed, k)
		}
	}
	sort.Strings(d.Added)
	sort.Strings(d.Removed)
	sort.Strings(d.Modified)
	return d
}
