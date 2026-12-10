package app

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	agecrypto "filippo.io/age"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// ExposedValue is a value of an environment that a device which may no
// longer read it could read while it could. Whoever holds that device may
// still know the value: replacing the key does not take back what was read,
// so a person should change it where it comes from.
type ExposedValue struct {
	File string `json:"file"`
	// Variable is a variable of the environment's .env file, "" when the
	// whole file is exposed.
	Variable string          `json:"variable,omitempty"`
	Devices  []ExposedDevice `json:"devices"`
}

type ExposedDevice struct {
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
	Name        string `json:"name,omitempty"`
	// Member is true for a device still in the workspace that may no longer
	// read the environment, false for a removed one.
	Member bool `json:"member"`
}

// ExposedValues lists the values of env as they are now that a device which
// lost access to env could read before: removed members, and members the
// policy no longer lets read env. A value drops off the list once it changes.
// It is worked out from the signed key bundles (who each key was wrapped
// for) and the retained history, so revisions removed by compaction are not
// considered.
func (a *App) ExposedValues(ctx context.Context, env string) (values []ExposedValue, err error) {
	defer apperr.NormalizeInto(&err)
	h, err := a.openHistory(ctx, env)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	return h.exposed(ctx)
}

// formerReader is a device that may not read the resource now, and the key
// bundles it could open while it could.
type formerReader struct {
	device  ExposedDevice
	bundles map[digest.Digest]bool
}

func (h *historyView) formerReaders(ctx context.Context) (map[signing.DeviceID]*formerReader, error) {
	s := h.s
	if err := s.loadBundles(ctx, h.resource); err != nil {
		return nil, err
	}
	readers, err := s.readers(h.resource)
	if err != nil {
		return nil, err
	}
	current := map[signing.DeviceID]bool{}
	for _, p := range readers {
		current[p.ID] = true
	}
	former := map[signing.DeviceID]*formerReader{}
	bundles := s.ring().bundles
	for _, d := range slices.Sorted(maps.Keys(bundles)) {
		k := bundles[d]
		if k.Resource != h.resource {
			continue
		}
		for _, id := range k.Readers {
			if current[id] {
				continue
			}
			r := former[id]
			if r == nil {
				r = h.newFormerReader(id)
				former[id] = r
			}
			if r.device.Name == "" {
				r.device.Name = h.nameUnder(k.Control, id)
			}
			h.reach(r.bundles, d)
		}
	}
	return former, nil
}

// newFormerReader starts the record of id, a device that may no longer read.
func (h *historyView) newFormerReader(id signing.DeviceID) *formerReader {
	r := &formerReader{device: ExposedDevice{DeviceID: string(id), Fingerprint: id.Fingerprint()}, bundles: map[digest.Digest]bool{}}
	if p, ok := h.s.head.Principal(id); ok {
		r.device.Name, r.device.Member = p.Name, true
	}
	return r
}

// nameUnder is the name of id under the Control control, or "".
func (h *historyView) nameUnder(control digest.Digest, id signing.DeviceID) string {
	if c, ok := h.s.view.Get(control); ok {
		if p, ok := c.Principal(id); ok {
			return p.Name
		}
	}
	return ""
}

// reach adds to reached every bundle the key of d opens: the bundles its
// chain leads to, and the extensions of each, which have the same key.
func (h *historyView) reach(reached map[digest.Digest]bool, d digest.Digest) {
	bundles := h.s.ring().bundles
	queue := []digest.Digest{d}
	for len(queue) > 0 {
		b := queue[0]
		queue = queue[1:]
		if reached[b] {
			continue
		}
		reached[b] = true
		if parent, ok := bundles[b]; ok {
			queue = append(queue, parent.Parents...)
		}
		for _, e := range h.s.children(h.resource, b) {
			if e.Extends == b {
				queue = append(queue, e.Digest)
			}
		}
	}
}

func (h *historyView) exposed(ctx context.Context) ([]ExposedValue, error) {
	former, err := h.formerReaders(ctx)
	if err != nil || len(former) == 0 {
		return nil, err
	}
	read, err := h.s.readResource(ctx, h.resource, false)
	if IsNotFoundError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	current, err := h.currentContents(ctx, read)
	if err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(former))
	seen, err := h.seenValues(ctx, former, ids)
	if err != nil {
		return nil, err
	}
	exposedTo := map[[2]string]map[signing.DeviceID]bool{}
	for _, now := range current {
		if err := h.noteExposed(exposedTo, now, seen, ids); err != nil {
			return nil, err
		}
	}
	var out []ExposedValue
	for at, devices := range exposedTo {
		v := ExposedValue{File: at[0], Variable: at[1]}
		for _, id := range ids {
			if devices[id] {
				v.Devices = append(v.Devices, former[id].device)
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b ExposedValue) int {
		return cmp.Or(strings.Compare(a.File, b.File), strings.Compare(a.Variable, b.Variable))
	})
	return out, nil
}

// currentContents are the current contents of the environment. While heads
// conflict, each head's value is a candidate a person may keep, so each is
// checked.
func (h *historyView) currentContents(ctx context.Context, read *resourceRead) ([]environment.Content, error) {
	if len(read.conflicts) == 0 {
		return []environment.Content{read.content.Body()}, nil
	}
	var current []environment.Content
	for _, head := range read.heads {
		// A head published after the history was listed is verified all
		// the same.
		if _, ok := h.states[head.Digest]; !ok {
			h.states[head.Digest] = head
		}
		m, err := h.content(ctx, head.Digest)
		if err != nil {
			return nil, err
		}
		current = append(current, m)
	}
	return current, nil
}

// seenValues are, per former reader, every value it could read, under any
// variable name or file path, since a value moved to another name is just as
// known.
func (h *historyView) seenValues(ctx context.Context, former map[signing.DeviceID]*formerReader, ids []signing.DeviceID) (map[signing.DeviceID]map[string]bool, error) {
	seen := map[signing.DeviceID]map[string]bool{}
	for _, d := range slices.Sorted(maps.Keys(h.states)) {
		st := h.states[d]
		var could []signing.DeviceID
		for _, id := range ids {
			if former[id].bundles[st.Keys] {
				could = append(could, id)
			}
		}
		if len(could) == 0 {
			continue
		}
		m, err := h.content(ctx, d)
		if isNoKey(err) {
			// What this device cannot read it cannot compare either.
			continue
		}
		if err != nil {
			return nil, err
		}
		values, err := h.values(m)
		if err != nil {
			return nil, err
		}
		for _, id := range could {
			if seen[id] == nil {
				seen[id] = map[string]bool{}
			}
			for _, v := range values {
				seen[id][v.value] = true
			}
		}
	}
	return seen, nil
}

// placedValue is a value with the file, and the variable of the .env, it is
// at.
type placedValue struct{ file, variable, value string }

// values are the variables of m's .env and the contents of its other files.
func (h *historyView) values(m environment.Content) ([]placedValue, error) {
	vars, err := m.Variables(h.output)
	if err != nil {
		return nil, err
	}
	var out []placedValue
	for name, v := range vars {
		out = append(out, placedValue{h.output, name, v})
	}
	for k, v := range m {
		if environment.IsFileKey(k) && k != environment.FileKey(h.output) {
			out = append(out, placedValue{strings.TrimPrefix(k, environment.FilePrefix), "", v})
		}
	}
	return out, nil
}

// noteExposed records in exposedTo which former readers saw each value of now.
func (h *historyView) noteExposed(exposedTo map[[2]string]map[signing.DeviceID]bool, now environment.Content, seen map[signing.DeviceID]map[string]bool, ids []signing.DeviceID) error {
	values, err := h.values(now)
	if err != nil {
		return err
	}
	for _, v := range values {
		if v.value == "" {
			continue
		}
		at := [2]string{v.file, v.variable}
		for _, id := range ids {
			if seen[id][v.value] {
				if exposedTo[at] == nil {
					exposedTo[at] = map[signing.DeviceID]bool{}
				}
				exposedTo[at][id] = true
			}
		}
	}
	return nil
}

func isNoKey(err error) bool {
	var noMatch *agecrypto.NoIdentityMatchError
	return errors.As(err, &noMatch)
}
