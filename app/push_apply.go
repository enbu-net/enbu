package app

import (
	"context"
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

// readPushable reads resource for a push: found is false when it has no
// revision yet, and it fails while the resource holds conflicts.
func (s *session) readPushable(ctx context.Context, resource string) (read *resourceRead, found bool, err error) {
	read, err = s.readResource(ctx, resource, nil, true)
	if err != nil {
		if IsNotFoundError(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if err := conflictError(read.conflicts); err != nil {
		return nil, false, err
	}
	return read, true, nil
}

// pushNothing settles a push with no file to send, which still merges several
// heads, takes over a head no current writer signed, or replaces a key wrapped
// for other readers than the policy's, so a member who cannot read the
// environment yet only needs a reader to push. done is false while the heads
// still need a write.
func (s *session) pushNothing(ctx context.Context, read *resourceRead, resource string) (rotated, done bool, err error) {
	if read == nil {
		return false, true, nil
	}
	if len(read.heads) != 1 || !s.headCurrent(read.heads[0]) {
		return false, false, nil
	}
	current, err := s.keysCurrent(ctx, resource)
	if err != nil || current {
		return false, true, err
	}
	rotated, err = s.ensureKeys(ctx, resource)
	return rotated, true, err
}
