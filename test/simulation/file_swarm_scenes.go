package simulation

import (
	"context"
	"encoding/base64"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// settleFileConflict reads the outcome of writers racing on path: the writers whose
// push returned without error published, and if more than one did, the
// environment must hold every one of their versions as a conflict until a
// person settles it. It settles on want, a version that published.
func (w *World) settleFileConflict(ctx context.Context, path string, published map[app.ConflictCandidate]bool, want app.ConflictCandidate) error {
	_, err := w.Devices[0].App.ListFiles(ctx, fileEnv)
	if err == nil {
		if len(published) > 1 {
			return &Violation{Kind: "file/conflict-lost", Detail: fmt.Errorf("%d versions of %s published side by side, none conflicts", len(published), path)}
		}
		return nil
	}
	if ErrorCode(err) != string(apperr.CodeEditConflict) {
		return err
	}
	if len(published) < 2 {
		return &Violation{Kind: "file/conflict-unexplained", Detail: fmt.Errorf("%s conflicts with %d published versions", path, len(published))}
	}
	for i, d := range w.Devices {
		set, err := d.App.ListConflicts(ctx, fileEnv)
		if err != nil {
			return err
		}
		got := map[app.ConflictCandidate]bool{}
		keys := map[string]bool{}
		for _, conflict := range set.Conflicts {
			keys[conflict.Key] = true
			for _, candidate := range conflict.Candidates {
				got[decodeCandidate(candidate)] = true
			}
		}
		if err := w.Tape.Observe("file-conflict", []any{i, path}, candidateList(got)); err != nil {
			return err
		}
		if len(keys) != 1 || !reflect.DeepEqual(got, published) {
			return &Violation{Kind: "file/conflict-candidates", Detail: fmt.Errorf("device %d: keys %v candidates %v want %v", i, keys, got, published)}
		}
	}
	set, err := w.Devices[0].App.ListConflicts(ctx, fileEnv)
	if err != nil {
		return err
	}
	choice := app.ConflictChoice{Key: set.Conflicts[0].Key, Delete: want.Deleted}
	if !want.Deleted {
		choice.Value = encodedLike(set.Conflicts[0].Candidates, want.Value)
	}
	return w.Devices[0].App.ResolveConflicts(ctx, fileEnv, set.Heads, []app.ConflictChoice{choice})
}

// candidateList orders candidates for the tape, which records JSON.
func candidateList(set map[app.ConflictCandidate]bool) []app.ConflictCandidate {
	out := make([]app.ConflictCandidate, 0, len(set))
	for c := range set {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Deleted != out[j].Deleted {
			return out[i].Deleted
		}
		return out[i].Value < out[j].Value
	})
	return out
}

// decodeCandidate shows a file candidate as its text when it is base64.
func decodeCandidate(c app.ConflictCandidate) app.ConflictCandidate {
	if c.Deleted {
		return c
	}
	if data, err := base64.StdEncoding.DecodeString(c.Value); err == nil {
		return app.ConflictCandidate{Value: string(data)}
	}
	return c
}

// encodedLike gives value in the form the candidates use.
func encodedLike(candidates []app.ConflictCandidate, value string) string {
	for _, c := range candidates {
		if c.Value == value {
			return value
		}
	}
	return base64.StdEncoding.EncodeToString([]byte(value))
}

// fileSameLine has every device change the same line of one file and push at
// once. Exactly the pushes that returned published; a refused push changed
// nothing here; after settling, everyone gets one of the published versions.
func (w *World) fileSameLine(ctx context.Context) error {
	const path = "config/shared.txt"
	if err := w.fileSetup(ctx, path, "first\nsecond\nthird\n"); err != nil {
		return err
	}
	versions := make([]string, len(w.Devices))
	for i := range w.Devices {
		versions[i] = fmt.Sprintf("first\nsecond from %d\nthird\n", i)
		if err := w.writeFolder(i, path, versions[i]); err != nil {
			return err
		}
	}
	ops := make([]func(int) error, len(w.Devices))
	for i := range ops {
		ops[i] = func(actor int) error {
			_, err := w.Devices[actor].App.PushFiles(ctx, app.Env(fileEnv), app.PushOptions{})
			return err
		}
	}
	results, err := w.runBatch(ctx, "publish", ops)
	if err != nil {
		return err
	}
	published := map[app.ConflictCandidate]bool{}
	winner := -1
	for i, result := range results {
		switch {
		case result == nil:
			published[app.ConflictCandidate{Value: versions[i]}] = true
			if winner < 0 {
				winner = i
			}
		case ErrorCode(result) == string(apperr.CodeFileConflict):
		default:
			return &Violation{Kind: "file/same-line-push/" + ErrorCode(result), Detail: fmt.Errorf("device %d: %w", i, result)}
		}
		if got, _, err := w.readFolder(i, path); err != nil || got != versions[i] {
			return &Violation{Kind: "file/same-line-copy-changed", Detail: fmt.Errorf("device %d: %q (%v)", i, got, err)}
		}
	}
	if winner < 0 {
		return &Violation{Kind: "file/same-line-none-published", Detail: fmt.Errorf("every push refused: %v", results)}
	}
	if err := w.settleFileConflict(ctx, path, published, app.ConflictCandidate{Value: versions[winner]}); err != nil {
		return err
	}
	for i := range w.Devices {
		// A pull keeps a change here that no push took; --replace takes
		// the environment's. A version that published is enbu's to
		// replace with the settled one.
		keep := map[string]bool{}
		if results[i] != nil {
			keep[path] = true
		}
		if _, err := w.pullAll(ctx, i, false, keep); err != nil {
			return err
		}
		if _, err := w.pullAll(ctx, i, true, nil); err != nil {
			return err
		}
		if got, _, err := w.readFolder(i, path); err != nil || got != versions[winner] {
			return &Violation{Kind: "file/same-line-converge", Detail: fmt.Errorf("device %d: %q want %q (%v)", i, got, versions[winner], err)}
		}
	}
	return nil
}

// fileRemoveEdit has device 0 stop sharing a file while device 1 changes and
// pushes it. The removal always wins: it is refused to the push, removes the
// pushed change after it, or settles the conflict of the two.
func (w *World) fileRemoveEdit(ctx context.Context) error {
	const path = "keys/service.pem"
	original := "-----BEGIN KEY-----\nAAAA\n-----END KEY-----\n"
	if err := w.fileSetup(ctx, path, original); err != nil {
		return err
	}
	edited := strings.Replace(original, "AAAA", "BBBB", 1)
	if err := w.writeFolder(1, path, edited); err != nil {
		return err
	}
	ops := []func(int) error{
		func(int) error { return w.Devices[0].App.RemoveFiles(ctx, app.Env(fileEnv), []string{path}) },
		func(int) error {
			_, err := w.Devices[1].App.PushFiles(ctx, app.Env(fileEnv), app.PushOptions{})
			return err
		},
	}
	// Odd seeds let the scheduler order the two freely; even seeds hold
	// both publishes until both have read, forcing a fork.
	hold := "publish"
	if w.Tape.Recording.Seed%2 == 1 {
		hold = ""
	}
	results, err := w.runBatch(ctx, hold, ops)
	if err != nil {
		return err
	}
	if results[0] != nil {
		return &Violation{Kind: "file/rm-edit-remove/" + ErrorCode(results[0]), Detail: results[0]}
	}
	published := map[app.ConflictCandidate]bool{{Deleted: true}: true}
	switch {
	case results[1] == nil:
		published[app.ConflictCandidate{Value: edited}] = true
	case ErrorCode(results[1]) != string(apperr.CodeFileConflict):
		return &Violation{Kind: "file/rm-edit-push/" + ErrorCode(results[1]), Detail: results[1]}
	}
	// A push that published may have done so before the removal, which then
	// removed it: only a fork of the two shows as a conflict.
	if _, err := w.Devices[0].App.ListFiles(ctx, fileEnv); err != nil {
		if err := w.settleFileConflict(ctx, path, published, app.ConflictCandidate{Deleted: true}); err != nil {
			return err
		}
	}
	// A refused change stays in device 1's folder. A change that published
	// before the removal is what enbu last wrote there, so the pull that
	// brings the removal removes it too: the environment's history has it.
	refused := results[1] != nil
	for i := range w.Devices {
		keep := map[string]bool{}
		if i == 1 && refused {
			keep[path] = true
		}
		if _, err := w.pullAll(ctx, i, false, keep); err != nil {
			return err
		}
		listed, err := w.Devices[i].App.ListFiles(ctx, fileEnv)
		if err != nil {
			return err
		}
		for _, f := range listed {
			if f.Path == path {
				return &Violation{Kind: "file/rm-edit-revived", Detail: fmt.Errorf("device %d still lists %s", i, path)}
			}
		}
		got, ok, err := w.readFolder(i, path)
		if err != nil {
			return err
		}
		switch i {
		case 0:
			if !ok || got != original {
				return &Violation{Kind: "file/rm-edit-remover-copy", Detail: fmt.Errorf("remover's copy = %v %q", ok, got)}
			}
		case 1:
			if refused && (!ok || got != edited) || !refused && ok {
				return &Violation{Kind: "file/rm-edit-editor-copy", Detail: fmt.Errorf("editor's copy (refused %v) = %v %q", refused, ok, got)}
			}
		default:
			if ok {
				return &Violation{Kind: "file/rm-edit-stale-copy", Detail: fmt.Errorf("device %d kept %q", i, got)}
			}
		}
	}
	return nil
}
