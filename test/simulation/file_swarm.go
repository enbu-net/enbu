package simulation

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// FileSwarmCase is a run of the file workflow (add, push, pull, rm) by every
// device at once, each in its own folder.
type FileSwarmCase struct {
	// Scene is random (disjoint changes in random rounds, which must all
	// merge), same-line (every device changes one line of one file) or
	// rm-edit (one device removes a file another changes).
	Scene  string
	Rounds int
}

// FileScenes are the FileSwarmCase scenes.
var FileScenes = []string{"random", "same-line", "rm-edit"}

const fileEnv = "default"

// fileOwner is what one device intends: its own variables in the .env and
// its own files. Devices never touch each other's, so every change must merge
// and reach every device.
type fileOwner struct {
	vars    map[string]string // its variables in the shared .env
	files   map[string]string // its files the environment shares, by path
	removed map[string]string // its files it stopped sharing; the copy stays here
	dirty   map[string]bool   // paths changed here and not pushed yet
	next    int
}

// FileSwarm runs a FileSwarmCase. The oracle reads the folders, not only the
// return values: a pull never replaces a change made here, a push never loses
// a change made elsewhere, a conflict keeps every side, and once everyone
// has pushed and pulled, every folder holds the same files as the model.
func (w *World) FileSwarm(ctx context.Context, c FileSwarmCase) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	switch c.Scene {
	case "random":
		return w.fileRandom(ctx, c.Rounds)
	case "same-line":
		return w.fileSameLine(ctx)
	case "rm-edit":
		return w.fileRemoveEdit(ctx)
	}
	return fmt.Errorf("unknown file scene %q", c.Scene)
}

func (w *World) folderFile(i int, path string) string {
	return filepath.Join(w.Devices[i].App.RepositoryDir, filepath.FromSlash(path))
}

func (w *World) readFolder(i int, path string) (string, bool, error) {
	data, err := os.ReadFile(w.folderFile(i, path))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	return string(data), err == nil, err
}

func (w *World) writeFolder(i int, path, content string) error {
	file := w.folderFile(i, path)
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(content), 0600)
}

// pullAll saves the environment in device i's folder, agreeing to every new
// path, and checks that no file listed in keep changed.
func (w *World) pullAll(ctx context.Context, i int, replace bool, keep map[string]bool) (*app.WrittenFile, error) {
	before := map[string]string{}
	for path := range keep {
		content, _, err := w.readFolder(i, path)
		if err != nil {
			return nil, err
		}
		before[path] = content
	}
	written, err := w.Devices[i].App.PullToFolder(ctx, fileEnv, app.PullOptions{ConfirmAll: true, Replace: replace})
	if err != nil {
		return nil, fmt.Errorf("device %d pull: %w", i, err)
	}
	for path, content := range before {
		after, _, err := w.readFolder(i, path)
		if err != nil {
			return nil, err
		}
		if after != content {
			return nil, &Violation{Kind: "file/pull-replaced-change", Detail: fmt.Errorf("device %d: pull replaced %s changed here: %q became %q", i, path, content, after)}
		}
		if slices.Contains(written.Files.Written, path) {
			return nil, &Violation{Kind: "file/pull-reported-write", Detail: fmt.Errorf("device %d: pull reported writing %s changed here", i, path)}
		}
	}
	return written, nil
}

// editVariables sets (or with value "" removes) variables in the copy of the
// .env here, line by line, leaving the other lines as they are.
func editVariables(content string, set map[string]string) string {
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	if content == "" {
		lines = nil
	}
	done := map[string]bool{}
	out := lines[:0:0]
	for _, line := range lines {
		key, _, _ := strings.Cut(line, "=")
		value, ok := set[key]
		switch {
		case !ok:
			out = append(out, line)
		case value != "":
			out = append(out, key+"="+value)
			done[key] = true
		default:
			done[key] = true
		}
	}
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !done[key] && set[key] != "" {
			out = append(out, key+"="+set[key])
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n") + "\n"
}

func (w *World) fileSetup(ctx context.Context, path, content string) error {
	if err := w.writeFolder(0, path, content); err != nil {
		return err
	}
	if err := w.Devices[0].App.AddFile(ctx, app.Env(fileEnv), path, []byte(content)); err != nil {
		return err
	}
	for i := range w.Devices {
		if _, err := w.pullAll(ctx, i, false, nil); err != nil {
			return err
		}
		if got, _, err := w.readFolder(i, path); err != nil || got != content {
			return fmt.Errorf("device %d after setup: %s = %q, %v", i, path, got, err)
		}
	}
	return nil
}

func (w *World) fileRandom(ctx context.Context, rounds int) error {
	if rounds <= 0 {
		rounds = 4
	}
	rng := rand.New(rand.NewPCG(w.Tape.Recording.Seed, 0x46494c4553))
	if err := w.fileSetup(ctx, ".env", "SHARED=base\n"); err != nil {
		return err
	}
	owners := make([]*fileOwner, len(w.Devices))
	for i := range owners {
		owners[i] = &fileOwner{vars: map[string]string{}, files: map[string]string{}, removed: map[string]string{}, dirty: map[string]bool{}}
	}
	for round := range rounds {
		// Each device changes its own things here; adding and removing a
		// file go to the environment at once, like add and rm.
		for i, o := range owners {
			if err := w.fileLocalStep(ctx, rng, i, o, round); err != nil {
				return fmt.Errorf("round %d device %d: %w", round, i, err)
			}
		}
		// Some devices push at once.
		var devices []int
		for i := range owners {
			if rng.IntN(3) != 0 {
				devices = append(devices, i)
			}
		}
		ops := make([]func(int) error, len(devices))
		for k := range devices {
			ops[k] = func(actor int) error {
				_, err := w.Devices[actor].App.PushFiles(ctx, app.Env(fileEnv), app.PushOptions{})
				return err
			}
		}
		results, err := w.runDeviceBatch(ctx, "publish", devices, ops)
		if err != nil {
			return err
		}
		for k, i := range devices {
			if results[k] != nil {
				return &Violation{Kind: "file/disjoint-push-failed/" + ErrorCode(results[k]), Detail: fmt.Errorf("round %d device %d: %w", round, i, results[k])}
			}
			if err := w.checkOwnVariables(i, owners[i]); err != nil {
				return err
			}
			clear(owners[i].dirty)
		}
		// Some devices pull; what they changed and did not push stays.
		for i, o := range owners {
			if rng.IntN(2) == 0 {
				continue
			}
			if _, err := w.pullAll(ctx, i, false, o.dirty); err != nil {
				return err
			}
			if err := w.checkOwnVariables(i, o); err != nil {
				return err
			}
		}
	}
	// Everyone pushes, then everyone pulls, twice: a device that pushed
	// before another's push must still end with both changes.
	for range 2 {
		for i := range owners {
			if _, err := w.Devices[i].App.PushFiles(ctx, app.Env(fileEnv), app.PushOptions{}); err != nil {
				return &Violation{Kind: "file/final-push-failed/" + ErrorCode(err), Detail: fmt.Errorf("device %d: %w", i, err)}
			}
			clear(owners[i].dirty)
		}
		for i := range owners {
			if _, err := w.pullAll(ctx, i, false, nil); err != nil {
				return err
			}
		}
	}
	return w.checkFileModel(ctx, owners)
}

// fileLocalStep makes one random change of device i's own things.
func (w *World) fileLocalStep(ctx context.Context, rng *rand.Rand, i int, o *fileOwner, round int) error {
	a := w.Devices[i].App
	paths := func(m map[string]string) []string {
		out := make([]string, 0, len(m))
		for p := range m {
			out = append(out, p)
		}
		sort.Strings(out)
		return out
	}
	switch rng.IntN(6) {
	case 0, 1: // set a variable of its own
		key := fmt.Sprintf("D%d_%d", i, rng.IntN(3))
		value := fmt.Sprintf("r%dv%d", round, rng.IntN(100))
		content, _, err := w.readFolder(i, ".env")
		if err != nil {
			return err
		}
		o.vars[key] = value
		o.dirty[".env"] = true
		return w.writeFolder(i, ".env", editVariables(content, map[string]string{key: value}))
	case 2: // remove a variable of its own
		keys := paths(o.vars)
		if len(keys) == 0 {
			return nil
		}
		key := keys[rng.IntN(len(keys))]
		content, _, err := w.readFolder(i, ".env")
		if err != nil {
			return err
		}
		delete(o.vars, key)
		o.dirty[".env"] = true
		return w.writeFolder(i, ".env", editVariables(content, map[string]string{key: ""}))
	case 3: // add a new file
		path := fmt.Sprintf("dev%d/file-%d.txt", i, o.next)
		o.next++
		content := fmt.Sprintf("device %d\nround %d\n", i, round)
		if err := w.writeFolder(i, path, content); err != nil {
			return err
		}
		if err := a.AddFile(ctx, app.Env(fileEnv), path, []byte(content)); err != nil {
			return &Violation{Kind: "file/add-failed/" + ErrorCode(err), Detail: err}
		}
		o.files[path] = content
	case 4: // change a file of its own
		files := paths(o.files)
		if len(files) == 0 {
			return nil
		}
		path := files[rng.IntN(len(files))]
		content := o.files[path] + fmt.Sprintf("edit %d\n", round)
		if err := w.writeFolder(i, path, content); err != nil {
			return err
		}
		o.files[path] = content
		o.dirty[path] = true
	case 5: // stop sharing a file of its own
		files := paths(o.files)
		if len(files) == 0 {
			return nil
		}
		path := files[rng.IntN(len(files))]
		// rm sends nothing of the copy here: push a change first.
		if o.dirty[path] {
			if _, err := a.PushFiles(ctx, app.Env(fileEnv), app.PushOptions{Paths: []string{path}}); err != nil {
				return &Violation{Kind: "file/push-before-rm/" + ErrorCode(err), Detail: err}
			}
			delete(o.dirty, path)
		}
		if err := a.RemoveFiles(ctx, app.Env(fileEnv), []string{path}); err != nil {
			return &Violation{Kind: "file/rm-failed/" + ErrorCode(err), Detail: err}
		}
		o.removed[path] = o.files[path]
		delete(o.files, path)
		if got, ok, err := w.readFolder(i, path); err != nil || !ok || got != o.removed[path] {
			return &Violation{Kind: "file/rm-dropped-copy", Detail: fmt.Errorf("device %d: %s = %q (%v, %v)", i, path, got, ok, err)}
		}
	}
	return nil
}

// checkOwnVariables checks the .env here still holds the device's own
// variables: neither a push nor a pull may drop or revert them.
func (w *World) checkOwnVariables(i int, o *fileOwner) error {
	content, _, err := w.readFolder(i, ".env")
	if err != nil {
		return err
	}
	got, err := dotenv.Parse([]byte(content))
	if err != nil {
		return err
	}
	for key, value := range o.vars {
		if got[key] != value {
			return &Violation{Kind: "file/own-variable-lost", Detail: fmt.Errorf("device %d: %s = %q want %q in %q", i, key, got[key], value, content)}
		}
	}
	for key := range got {
		if strings.HasPrefix(key, fmt.Sprintf("D%d_", i)) {
			if _, ok := o.vars[key]; !ok {
				return &Violation{Kind: "file/own-variable-revived", Detail: fmt.Errorf("device %d: %s came back in %q", i, key, content)}
			}
		}
	}
	return nil
}

// checkFileModel compares every folder, the environment's file list, the
// variables and every device's status with the model.
func (w *World) checkFileModel(ctx context.Context, owners []*fileOwner) error {
	vars := map[string]string{"SHARED": "base"}
	files := map[string]string{}
	for _, o := range owners {
		for k, v := range o.vars {
			vars[k] = v
		}
		for p, c := range o.files {
			files[p] = c
		}
	}
	w.Model[fileEnv] = vars
	if err := w.Check(ctx, fileEnv); err != nil {
		return err
	}
	wantPaths := []string{".env"}
	for p := range files {
		wantPaths = append(wantPaths, p)
	}
	sort.Strings(wantPaths)
	for i, d := range w.Devices {
		listed, err := d.App.ListFiles(ctx, fileEnv)
		if err != nil {
			return err
		}
		var got []string
		for _, f := range listed {
			got = append(got, f.Path)
		}
		sort.Strings(got)
		if err := w.Tape.Observe("file-list", []any{i, wantPaths}, got); err != nil {
			return err
		}
		if !reflect.DeepEqual(got, wantPaths) {
			return &Violation{Kind: "file/model-list", Detail: fmt.Errorf("device %d lists %v want %v", i, got, wantPaths)}
		}
		if err := w.checkOutput(fmt.Sprintf("converged-%d", i), w.folderFile(i, ".env"), vars); err != nil {
			return &Violation{Kind: "file/model-dotenv", Detail: err}
		}
		for p, c := range files {
			if got, _, err := w.readFolder(i, p); err != nil || got != c {
				return &Violation{Kind: "file/model-content", Detail: fmt.Errorf("device %d: %s = %q want %q (%v)", i, p, got, c, err)}
			}
		}
		for owner, o := range owners {
			for p, c := range o.removed {
				got, ok, err := w.readFolder(i, p)
				if err != nil {
					return err
				}
				// The device that removed it keeps its copy; the others drop
				// theirs, which nobody changed there.
				if owner == i && (!ok || got != c) || owner != i && ok {
					return &Violation{Kind: "file/model-removed", Detail: fmt.Errorf("device %d: removed %s (owner %d) here = %v %q", i, p, owner, ok, got)}
				}
			}
		}
		status, err := d.App.FileStatus(ctx, fileEnv)
		if err != nil {
			return err
		}
		for _, f := range status.Files {
			if f.State == app.FileSynced {
				continue
			}
			return &Violation{Kind: "file/model-status/" + f.State, Detail: fmt.Errorf("device %d: %s is %s", i, f.Path, f.State)}
		}
	}
	return nil
}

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
	if ErrorCode(err) != string(apperr.CodeSecretConflict) {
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
	choice := app.SecretChoice{Key: set.Conflicts[0].Key, Delete: want.Deleted}
	if !want.Deleted {
		choice.Value = encodedLike(set.Conflicts[0].Candidates, want.Value)
	}
	return w.Devices[0].App.ResolveSecrets(ctx, fileEnv, set.Heads, []app.SecretChoice{choice})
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
