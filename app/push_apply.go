package app

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
)

// pushApply writes the planned files of a push into the secrets of each
// attempt, keeping what it sent in final and result.
type pushApply struct {
	plans  []pushPlan
	force  bool
	final  map[string][]byte
	result *PushResult
}

// change is the mutation of one attempt: it starts again from the plans, as
// the secrets of every attempt may differ.
func (p *pushApply) change(secrets map[string]string) error {
	clear(p.final)
	p.result.Pushed, p.result.Merged = []string{}, []string{}
	var conflicts []string
	changed := false
	for _, plan := range p.plans {
		key := fileKey(plan.path)
		local := base64.StdEncoding.EncodeToString(plan.local)
		current, has := secrets[key]
		if has && current == local {
			p.final[plan.path] = plan.local
			continue
		}
		next, ok := pushedValue(plan, key, local, current, has, p.force)
		if !ok {
			conflicts = append(conflicts, plan.path)
			continue
		}
		if next != local {
			p.result.Merged = append(p.result.Merged, plan.path)
		}
		data, err := base64.StdEncoding.DecodeString(next)
		if err != nil {
			return err
		}
		p.final[plan.path] = data
		secrets[key] = next
		p.result.Pushed = append(p.result.Pushed, plan.path)
		changed = true
		if err := checkFiles(secrets, plan.path); err != nil {
			return err
		}
	}
	if len(conflicts) > 0 {
		paths := strings.Join(conflicts, ", ")
		return apperr.New(apperr.CodeFileConflict, fmt.Sprintf("%s changed here and in the environment differently", paths),
			apperr.Params{"paths": paths})
	}
	if !changed {
		return errNoChange
	}
	return nil
}

// pushedValue is what plan writes under key over current, the environment's
// content (has: it holds the file), given local, the copy here; ok is false
// when the two do not merge.
func pushedValue(plan pushPlan, key, local, current string, has, force bool) (string, bool) {
	switch {
	case force, !has && (!plan.known || plan.named), plan.hasBase && current == plan.base:
		// Forced, added (again, if someone removed it), or unchanged there
		// since this device took it.
		return local, true
	case plan.hasBase && has:
		return mergeFileContents(key, plan.base, local, current)
	default:
		// Removed from the environment, or changed there with no base to
		// merge against.
		return "", false
	}
}

// cleanPaths is the set of the paths a person named, each checked.
func cleanPaths(paths []string) (map[string]bool, error) {
	clean := map[string]bool{}
	for _, p := range paths {
		c, err := cleanFilePath(p)
		if err != nil {
			return nil, err
		}
		clean[c] = true
	}
	return clean, nil
}
