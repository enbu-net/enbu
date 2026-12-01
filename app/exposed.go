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

// ExposedDevice is a device that could read an exposed value.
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
				r = &formerReader{device: ExposedDevice{DeviceID: string(id), Fingerprint: id.Fingerprint()}, bundles: map[digest.Digest]bool{}}
				if p, ok := s.head.Principal(id); ok {
					r.device.Name, r.device.Member = p.Name, true
				}
				former[id] = r
			}
			if r.device.Name == "" {
				if c, ok := s.view.Get(k.Control); ok {
					if p, ok := c.Principal(id); ok {
						r.device.Name = p.Name
					}
				}
			}
			// The key of a bundle opens every bundle its chain leads to.
			queue := []digest.Digest{d}
			for len(queue) > 0 {
				b := queue[0]
				queue = queue[1:]
				if r.bundles[b] {
					continue
				}
				r.bundles[b] = true
				if parent, ok := bundles[b]; ok {
					queue = append(queue, parent.Parents...)
				}
				// An extension has the same key as the bundle it extends.
				for _, e := range h.s.children(h.resource, b) {
					if e.Extends == b {
						queue = append(queue, e.Digest)
					}
				}
			}
		}
	}
	return former, nil
}

func (h *historyView) exposed(ctx context.Context) ([]ExposedValue, error) {
	former, err := h.formerReaders(ctx)
	if err != nil || len(former) == 0 {
		return nil, err
	}
	read, err := h.s.readResource(ctx, h.resource, nil, false)
	if IsNotFoundError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// While heads conflict, each head's value is a candidate a person may
	// keep, so each is checked.
	var current []map[string]string
	if len(read.conflicts) == 0 {
		current = append(current, withoutEnvMeta(read.secrets))
	} else {
		for _, head := range read.heads {
			// A head published after the history was listed is verified
			// all the same.
			if _, ok := h.states[head.Digest]; !ok {
				h.states[head.Digest] = head
			}
			m, err := h.content(ctx, head.Digest)
			if err != nil {
				return nil, err
			}
			current = append(current, m)
		}
	}

	// seen[device][value]: every value the device could read, under any
	// variable name or file path, since a value moved to another name is
	// just as known.
	seen := map[signing.DeviceID]map[string]bool{}
	note := func(id signing.DeviceID, value string) {
		if seen[id] == nil {
			seen[id] = map[string]bool{}
		}
		seen[id][value] = true
	}
	ids := slices.Sorted(maps.Keys(former))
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
		if err != nil {
			if isNoKey(err) {
				// What this device cannot read it cannot compare either.
				continue
			}
			return nil, err
		}
		vars, err := variablesOf(m, h.output)
		if err != nil {
			return nil, err
		}
		for _, id := range could {
			for k, v := range m {
				if isFileKey(k) && k != fileKey(h.output) {
					note(id, v)
				}
			}
			for _, v := range vars {
				note(id, v)
			}
		}
	}

	exposedTo := map[[2]string]map[signing.DeviceID]bool{}
	add := func(file, variable, value string) {
		if value == "" {
			return
		}
		for _, id := range ids {
			if seen[id][value] {
				at := [2]string{file, variable}
				if exposedTo[at] == nil {
					exposedTo[at] = map[signing.DeviceID]bool{}
				}
				exposedTo[at][id] = true
			}
		}
	}
	for _, now := range current {
		vars, err := variablesOf(now, h.output)
		if err != nil {
			return nil, err
		}
		for name, v := range vars {
			add(h.output, name, v)
		}
		for k, v := range now {
			if isFileKey(k) && k != fileKey(h.output) {
				add(strings.TrimPrefix(k, filePrefix), "", v)
			}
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

func isNoKey(err error) bool {
	var noMatch *agecrypto.NoIdentityMatchError
	return errors.As(err, &noMatch)
}
