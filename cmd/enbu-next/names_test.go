package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func writeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	must(t, os.MkdirAll(dir, 0o700))
	for _, name := range names {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte("data "+name), 0o600))
	}
}

func bulkDesktop(t *testing.T, dir string) (*Desktop, *operation) {
	t.Helper()
	s := testSession(t)
	v := s.call(&operation{Action: actStatus}).View
	return &Desktop{session: s, directory: func() (string, error) { return dir, nil }},
		&operation{Action: actBulk, Preview: true, Folder: true, Scope: v.Environment.ID, Anchor: v.Anchor}
}

func TestUnusableNamesDoNotStopFolder(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "f")
	writeFiles(t, dir, "good", "家族👨\u200d👩\u200d👧.jpg", "x\u202egpj.exe", "ガ", "カ\u3099")
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 5 {
		t.Skip("this filesystem folds Unicode spellings")
	}
	d, op := bulkDesktop(t, dir)
	r := groupCall(t, d, op)
	if !r.OK || r.Count != 2 || r.Blocked != 3 || len(r.Rejected) != 3 {
		t.Fatalf("%+v", r)
	}
	all := ""
	for _, x := range r.Rejected {
		all += x.Name + x.Reason
	}
	if !strings.Contains(all, "x[U+202E]gpj.exe") || strings.ContainsRune(all, '\u202e') || strings.Count(all, "f/ガ") != 2 {
		t.Fatal(all)
	}
	op.ID, op.Preview, op.Confirm = r.ID, false, true
	if r = groupCall(t, d, op); !r.OK || r.Count != 2 || r.Blocked != 3 {
		t.Fatalf("%+v", r)
	}
}

func TestFolderSharesReviewedDeletions(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "f")
	writeFiles(t, dir, "live", "deleted", "later")
	d, op := bulkDesktop(t, dir)
	s := d.session
	scope := s.c.Info().Scopes[0]
	remove := func(name string) {
		st, err := s.c.Sync(s.ctx, scope)
		must(t, err)
		for _, f := range st.Files {
			if f.Name == name {
				_, err = s.c.Share(s.ctx, scope, []next.Edit{{Name: name, Delete: true, Expected: f.Token}})
				must(t, err)
			}
		}
	}
	for _, name := range []string{"f/live", "f/deleted", "f/later"} {
		_, err := s.c.Share(s.ctx, scope, []next.Edit{{Name: name, Data: []byte("old")}})
		must(t, err)
	}
	remove("f/deleted")
	r := groupCall(t, d, op)
	if !r.OK || len(r.Recreated) != 1 || r.Recreated[0] != "f/deleted" {
		t.Fatalf("%+v", r)
	}
	remove("f/later") // Nobody reviewed this deletion.
	op.ID, op.Preview, op.Confirm = r.ID, false, true
	if r = groupCall(t, d, op); !r.OK || r.Count != 1 || r.Skipped != 2 {
		t.Fatalf("%+v", r)
	}
	got, err := s.c.Read(s.ctx, scope, "f/deleted", next.ID{})
	must(t, err)
	if string(got) != "data deleted" {
		t.Fatal(string(got))
	}
}

func TestDecomposedNamesMeet(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	dir := t.TempDir()
	writeFiles(t, dir, "カ\u3099イド.txt", "bad\u3164name")
	d := &Desktop{session: s, open: func() (string, error) { return filepath.Join(dir, "カ\u3099イド.txt"), nil }}
	if r := d.choose(""); !r.OK || r.Name != "ガイド.txt" || r.LocalName != "" {
		t.Fatalf("%+v", r)
	}
	r := s.call(&operation{Action: actUpload, Path: filepath.Join(dir, "カ\u3099イド.txt")})
	if !r.OK {
		t.Fatalf("%+v", r)
	}
	if v := s.call(&operation{Action: actStatus}).View; v.Files[0].Name != "ガイド.txt" {
		t.Fatal(v.Files)
	}
	r = s.call(&operation{Action: actUpload, Path: filepath.Join(dir, "bad\u3164name")})
	if r.OK || r.Name != "bad[U+3164]name" || !strings.Contains(r.Message, "見えない文字") {
		t.Fatalf("%+v", r)
	}
	v := s.call(&operation{Action: actStatus}).View
	r = s.call(&operation{Action: actConfig, Anchor: v.Anchor, Label: "カ\u3099", Confirm: true})
	if !r.OK || s.call(&operation{Action: actStatus}).View.Environment.Label != "ガ" {
		t.Fatalf("%+v", r)
	}
}

func TestCopyAsDeletedName(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	dir := t.TempDir()
	writeFiles(t, dir, "local")
	path := filepath.Join(dir, "local")
	if r := s.call(&operation{Action: actUpload, Path: path, Name: "x"}); !r.OK {
		t.Fatal(r)
	}
	v := s.call(&operation{Action: actStatus}).View
	op := &operation{Action: actUpload, Path: path, Name: "local", CopyAs: "x", Anchor: v.Anchor, Confirm: true}
	if r := s.call(op); r.Code != "conflict" {
		t.Fatalf("replaced a shared file: %+v", r)
	}
	if r := s.call(&operation{Action: actDelete, Name: "x", Expected: v.Files[0].Expected, Confirm: true}); !r.OK {
		t.Fatal(r)
	}
	if r := s.call(op); r.Code != "deleted_name" {
		t.Fatalf("reused an unreviewed deletion: %+v", r)
	}
	seen := s.call(&operation{Action: actStatus}).View.Files[0].Expected
	if r := s.call(&operation{Action: actUpload, Path: path, Name: "x", Expected: seen, Resolve: true, Anchor: v.Anchor, Confirm: true}); !r.OK {
		t.Fatal(r)
	}
	latest := s.call(&operation{Action: actStatus}).View.Files[0].Expected
	if r := s.call(&operation{Action: actDelete, Name: "x", Expected: latest, Confirm: true}); !r.OK {
		t.Fatal(r)
	}
	op.CopyExpected = seen // Another version was shared and deleted meanwhile.
	if r := s.call(op); r.Code != "conflict" {
		t.Fatalf("reused a later deletion: %+v", r)
	}
	op.CopyExpected = s.call(&operation{Action: actStatus}).View.Files[0].Expected
	if r := s.call(op); !r.OK {
		t.Fatalf("%+v", r)
	}
}

func TestCLIFolderKeepsDeletionsUndoable(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	dir := filepath.Join(t.TempDir(), "f")
	writeFiles(t, dir, "gone", "new")
	scope := s.c.Info().Scopes[0]
	_, err := s.c.Share(s.ctx, scope, []next.Edit{{Name: "f/gone", Data: []byte("old")}})
	must(t, err)
	st, err := s.c.Sync(s.ctx, scope)
	must(t, err)
	_, err = s.c.Share(s.ctx, scope, []next.Edit{{Name: "f/gone", Delete: true, Recycle: true, Expected: st.Files[0].Token}})
	must(t, err)
	r := s.call(&operation{Action: actBulk, Folder: true, Files: []string{dir}, Scope: hexValue(scope[:]), Anchor: hexValue(st.Anchor[:]), Confirm: true})
	if !r.OK || r.Count != 1 || r.Skipped != 1 {
		t.Fatalf("%+v", r)
	}
	st, err = s.c.Sync(s.ctx, scope)
	must(t, err)
	for _, f := range st.Files {
		if f.Name == "f/gone" && !f.Restorable {
			t.Fatal("undo ended without review")
		}
	}
}

func TestRecreatedCountCoversEveryPage(t *testing.T) {
	t.Parallel()
	g := &fileGroup{observed: map[string]string{"z": "token"}}
	for range pageRows {
		g.items = append(g.items, pickedItem{name: "a"})
	}
	g.items = append(g.items, pickedItem{name: "z"})
	if r := g.page(0); r.Recreates != 1 || len(r.Recreated) != 0 {
		t.Fatalf("%+v", r)
	}
}
