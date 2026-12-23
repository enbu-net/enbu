package policy

import (
	"fmt"
	"maps"
	"slices"
)

// CheckWidening enforces the rule no policy can lift: a change that lets a
// device newly read or write an environment must be signed by a
// device that could already read it. Otherwise an admin who cannot read prod
// could sign "I may read prod", and the next honest writer would hand over
// the key. It holds for every environment, listed or not: an environment a
// roster does not list is read by whoever reads UnlistedEnv, so a change
// that lists one, stops listing one, or lets a device read the unlisted ones
// is judged by who could read that environment before. Nobody can tell a new
// environment from one storage already holds, so whoever creates one for a
// device must already read the unlisted ones.
func CheckWidening(was, now *Decision, signers []string) error {
	for _, action := range []Action{EnvRead, EnvWrite} {
		var failed *WideningError
		now.eachNewGrant(action, []*Decision{was}, func(device, env string) bool {
			target := Target{Env: env}
			if slices.ContainsFunc(signers, func(s string) bool { return was.Allowed(s, EnvRead, target) }) {
				return true
			}
			failed = &WideningError{Env: env, Device: device, Action: action}
			return false
		})
		if failed != nil {
			return failed
		}
	}
	return nil
}

// NewReader returns a device d lets read an environment that none of others
// does, and that environment, over every environment any of them lists and
// the unlisted ones; ok is false when there is none.
func (d *Decision) NewReader(others []*Decision) (device, env string, ok bool) {
	d.EachNewReader(others, func(dev, e string) bool {
		device, env, ok = dev, e, true
		return false
	})
	return device, env, ok
}

// EachNewReader calls yield, until it returns false, for each device and
// environment d lets the device read while none of others does. The
// environments are the ones d lists, UnlistedEnv, and the ones only others
// list, which d answers as UnlistedEnv.
func (d *Decision) EachNewReader(others []*Decision, yield func(device, env string) bool) {
	d.eachNewGrant(EnvRead, others, yield)
}

func (d *Decision) eachNewGrant(action Action, others []*Decision, yield func(device, env string) bool) {
	isNew := func(device, env string) bool {
		target := Target{Env: env}
		return !slices.ContainsFunc(others, func(o *Decision) bool { return o.Allowed(device, action, target) })
	}
	for _, g := range d.Grants {
		if g.Action == action && isNew(g.Device, g.Target.Env) && !yield(g.Device, g.Target.Env) {
			return
		}
	}
	// Only unlisted grants can be expanded to environments listed by
	// other decisions. Avoid building that union when there are none.
	if !slices.ContainsFunc(d.unlisted, func(g Grant) bool { return g.Action == action }) {
		return
	}
	envs := d.unlistedEnvironments(others)
	for _, g := range d.unlisted {
		if g.Action != action {
			continue
		}
		for _, env := range envs {
			if isNew(g.Device, env) && !yield(g.Device, env) {
				return
			}
		}
	}
}

// unlistedEnvironments returns the ordered union of the unlisted sentinel
// and environments only the previous decisions list.
func (d *Decision) unlistedEnvironments(others []*Decision) []string {
	envs := []string{UnlistedEnv}
	if len(others) == 1 {
		// CheckWidening has one previous decision, whose map already
		// contains unique environment IDs.
		for env := range others[0].listed {
			if env != UnlistedEnv && !d.listed[env] {
				envs = append(envs, env)
			}
		}
	} else if len(others) > 1 {
		seen := map[string]struct{}{UnlistedEnv: {}}
		for _, o := range others {
			for env := range o.listed {
				if !d.listed[env] {
					seen[env] = struct{}{}
				}
			}
		}
		envs = slices.AppendSeq(make([]string, 0, len(seen)), maps.Keys(seen))
	}
	slices.Sort(envs)
	return envs
}

// WideningError says that a change lets Device read or write Env without the
// signature of anyone who could read Env before.
type WideningError struct {
	Env    string
	Device string
	Action Action
}

func (e *WideningError) Error() string {
	return fmt.Sprintf("the change grants %s %s on %s, but nobody who could read it signed it", e.Device, e.Action, e.Env)
}
