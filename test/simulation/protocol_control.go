package simulation

import (
	"maps"
	"slices"
	"strconv"
)

// controlChanged is s after a Control change made by in: a change that
// started before the latest one returned may have published beside it, so
// the Control forked, or the later one saw the earlier.
func controlChanged(s protocolState, in protocolInput) []protocolState {
	forked := in.Call < s.ControlUntil
	s.ControlUntil = max(s.ControlUntil, in.Return)
	if !forked || s.Forked {
		return []protocolState{s}
	}
	f := s.clone()
	f.Forked = true
	return []protocolState{s, f}
}

// setAside adds to states those where the change in set aside a write of the
// device it is about that raced it, if nothing was written on top of that
// write since.
func setAside(states []protocolState, shadows []shadow, in protocolInput) []protocolState {
	for i, sh := range shadows {
		if sh.Device != in.Target || in.Kind == "grant" ||
			in.Kind == "revoke" && (in.Role == "viewer" || in.Role == "member" && sh.Env != defaultEnv || in.Role == "editor" && sh.Env != vaultEnv) {
			continue
		}
		for _, st := range slices.Clone(states) {
			if st.Envs[sh.Env].String() == sh.Post {
				alt := st.clone()
				alt.Shadows[i].Aside = in.Return
				alt.Envs[sh.Env] = sh.Pre
				states = append(states, alt)
				continue
			}
			k := st.Envs[sh.Env][sh.Key]
			if len(k.Candidates) == 1 && k.Candidates[0] == sh.Value {
				// Writes beside it, of other keys, stay: only its key
				// goes back.
				alt := st.clone()
				alt.Shadows[i].Aside = in.Return
				env := maps.Clone(alt.Envs[sh.Env])
				if pre, ok := sh.Pre[sh.Key]; ok {
					env[sh.Key] = pre
				} else {
					delete(env, sh.Key)
				}
				alt.Envs[sh.Env] = env
				states = append(states, alt)
				continue
			}
			// A write that forked beside the set-aside one leaves a
			// conflict that loses the set-aside value.
			if len(k.Candidates) > 1 && slices.Contains(k.Candidates, sh.Value) {
				n := k
				n.Candidates = slices.DeleteFunc(slices.Clone(k.Candidates), func(v string) bool { return v == sh.Value })
				alt := st.clone()
				alt.Shadows[i].Aside = in.Return
				alt.Envs[sh.Env] = alt.Envs[sh.Env].with(sh.Key, n)
				states = append(states, alt)
			}
		}
	}
	return states
}

// revive adds to states those where the Control change in, by an admin who
// started it before another change set a write aside and could read that
// write, published on top of it: the write counts again, beside whatever
// was written of its key since.
func revive(states []protocolState, s protocolState, in protocolInput) []protocolState {
	for _, sh := range s.Shadows {
		if sh.Aside == 0 || in.Call >= sh.Aside || sh.Value == deleted || in.Client == sh.Device || !s.reads(in.Client, sh.Env) {
			continue
		}
		for _, st := range slices.Clone(states) {
			k := st.Envs[sh.Env][sh.Key]
			if slices.Contains(k.Candidates, sh.Value) {
				continue
			}
			// Its value conflicts with whatever was written since, unless
			// nothing was: a write that brought the key back to its old
			// value may or may not have been seen by the admin.
			forks := []bool{!slices.Equal(k.Candidates, sh.Pre[sh.Key].Candidates)}
			if !forks[0] && k.Until > sh.Aside {
				forks = append(forks, true)
			}
			for _, fork := range forks {
				alt := st.clone()
				alt.Envs[sh.Env] = alt.Envs[sh.Env].with(sh.Key, k.next(sh.Value, fork, in.Return))
				states = append(states, alt)
			}
		}
	}
	return states
}

// took is the key of Took for the role change in.
func took(in protocolInput) string {
	return strconv.Itoa(in.Target) + "/" + in.Role
}
