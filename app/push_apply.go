package app

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// pushApply writes the planned files of a push into the content of each
// attempt, keeping what it sent in final and result.
type pushApply struct {
	plans  []pushPlan
	force  bool
	final  map[string][]byte
	result *PushResult
}

// change is the mutation of one attempt: it starts again from the plans, as
// the content of every attempt may differ.
func (p *pushApply) change(content envContent) error {
	clear(p.final)
	p.result.Pushed, p.result.Merged = []string{}, []string{}
	var conflicts []string
	changed := false
	for _, plan := range p.plans {
		key := fileKey(plan.path)
		local := base64.StdEncoding.EncodeToString(plan.local)
		current, has := content[key]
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
		content[key] = next
		p.result.Pushed = append(p.result.Pushed, plan.path)
		changed = true
		if err := content.checkFiles(plan.path); err != nil {
			return err
		}
	}
	if len(conflicts) > 0 {
		return apperr.New(apperr.CodeFileConflict, strings.Join(conflicts, ", ")+" changed here and in the environment differently",
			apperr.Params{"paths": apperr.List(conflicts)})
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
	case !has && (!plan.known || plan.named), plan.hasBase && current == plan.base:
		// Added (again, if someone removed it), or unchanged there since
		// this device took it.
		return local, true
	case plan.hasBase && has:
		if merged, ok := mergeFileContents(key, plan.base, local, current); ok {
			return merged, true
		}
		if force {
			// Keep the other side's variables where only they changed
			// them: forcing overrides only what the two disagree on.
			if merged, ok := keepOursContents(plan.base, local, current); ok {
				return merged, true
			}
		}
		return local, force
	case force:
		return local, true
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
	read, err = s.readResource(ctx, resource, true)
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
	if len(read.heads) != 1 {
		return false, false, nil
	}
	if ok, err := s.headCurrent(read.heads[0]); !ok || err != nil {
		return false, false, err
	}
	current, err := s.keysCurrent(ctx, resource)
	if err != nil || current {
		return false, true, err
	}
	rotated, err = s.ensureKeys(ctx, resource)
	return rotated, true, err
}

// keepOursContents merges three versions of a key-value file (base64), taking
// ours wherever both sides changed something differently; ok is false when a
// version is not a key-value file.
func keepOursContents(base, ours, theirs string) (string, bool) {
	var parts [3][]byte
	for i, v := range []string{base, ours, theirs} {
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil {
			return "", false
		}
		parts[i] = b
	}
	merged, ok := dotenv.MergeKeepingOurs(parts[0], parts[1], parts[2])
	if !ok || len(merged) > MaxFileBytes {
		return "", false
	}
	return base64.StdEncoding.EncodeToString(merged), true
}
