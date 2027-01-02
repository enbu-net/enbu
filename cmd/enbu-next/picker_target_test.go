package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// Real native entrypoint, with the file pickers restricted to the test's local directory.
func TestSaveAsFollowup(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	const name = "notes.txt"
	_, err := admin.Share(s.ctx, scope, []next.Edit{{Name: name, Data: []byte("09:00\nStation\n")}})
	must(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	d := Desktop{session: s, open: func() (string, error) { return path, nil }, save: func(string) (string, error) { return path, nil }}
	call := func(o *operation) *response {
		t.Helper()
		b, err := json.Marshal(o)
		must(t, err)
		return d.execute(string(b))
	}
	mergeAndDownload(t, call, admin, s, scope, name, &path)
	checkAlias(t, call, admin, s, scope, name, path)
}

type pickerCall func(*operation) *response

func mergeAndDownload(t *testing.T, call pickerCall, admin *next.Client, s *session, scope next.Scope, name string, path *string) {
	t.Helper()
	before := call(&operation{Action: actStatus}).View
	download := func(v *view) *response {
		return call(&operation{Action: actDownload, Name: name, Version: v.Files[0].Versions[0].ID})
	}
	if r := download(before); !r.OK {
		t.Fatal(r.Message)
	}
	must(t, os.WriteFile(*path, []byte("10:00\nStation\n"), 0600))
	_, err := admin.Share(s.ctx, scope, []next.Edit{{Name: name, Data: []byte("09:00\nPark\n"), Expected: before.Files[0].Expected}})
	must(t, err)
	fresh := call(&operation{Action: actStatus}).View
	pick := call(&operation{Action: "choose"})
	o := &operation{Action: actCompare, Name: pick.Name, ID: pick.ID, Anchor: fresh.Anchor, Expected: fresh.Files[0].Expected, Confirm: true, Preview: true}
	preview := call(o)
	if !preview.OK || preview.Decision != "merge" {
		t.Fatal("no proposal", preview.Message)
	}
	if len(preview.Inputs) != 0 {
		t.Fatal("implicit original disclosure")
	}
	o.ShowInputs = true
	if r := call(o); len(r.Inputs) != 3 || r.Inputs[2] != "09:00\nStation\n" {
		t.Fatal("original missing")
	}
	o.Action, o.Review = actUpload, preview.ID
	if r := call(o); !r.OK {
		t.Fatal(r.Message)
	}
	merged := call(&operation{Action: actStatus}).View
	exists := download(merged)
	if exists.Code != "exists" {
		t.Fatal("source path was unexpectedly reused", exists.Message)
	}
	*path = filepath.Join(filepath.Dir(*path), "notes (1).txt")
	if r := download(merged); !r.OK {
		t.Fatal(r.Message)
	}
}

func checkAlias(t *testing.T, call pickerCall, admin *next.Client, s *session, scope next.Scope, name, path string) {
	t.Helper()
	must(t, os.WriteFile(path, []byte("11:00\nPark\n"), 0600))
	pick := call(&operation{Action: "choose"})
	if pick.Name != name || pick.LocalName != filepath.Base(path) {
		t.Fatal("picker target", pick)
	}
	merged := call(&operation{Action: actStatus}).View
	again := &operation{Action: actCompare, Name: pick.Name, ID: pick.ID, Anchor: merged.Anchor, Expected: merged.Files[0].Expected, Preview: true}
	if p := call(again); p.Decision != "current" {
		t.Fatal("wrong mapping", p.Decision)
	}
	again.Name = pick.LocalName
	if r := call(again); r.Code != "denied" {
		t.Fatal("redirected picker", r.Code)
	}
	again.Name, again.Action, again.Confirm = name, actUpload, true
	if r := call(again); !r.OK {
		t.Fatal("update", r.Message)
	}
	a, err := admin.Read(s.ctx, scope, name, next.ID{})
	must(t, err)
	if string(a) != "11:00\nPark\n" || len(call(&operation{Action: actStatus}).View.Files) != 1 {
		t.Fatal("unexpected new file")
	}
}

func TestKeepBothNative(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	const name = "notes.txt"
	const other = "notes-alt.txt"
	_, err := admin.Share(s.ctx, scope, []next.Edit{{Name: name, Data: []byte("original")}})
	must(t, err)
	path := filepath.Join(t.TempDir(), name)
	must(t, os.WriteFile(path, []byte("edited"), 0600))
	d := Desktop{session: s, open: func() (string, error) { return path, nil }}
	call := func(o *operation) *response {
		t.Helper()
		b, err := json.Marshal(o)
		must(t, err)
		return d.execute(string(b))
	}
	upload := func(alias string) (*response, *response) {
		t.Helper()
		v := call(&operation{Action: actStatus}).View
		pick := call(&operation{Action: "choose"})
		o := &operation{Action: actCompare, Name: pick.Name, ID: pick.ID, Anchor: v.Anchor, Preview: true}
		for _, f := range v.Files {
			if f.Name == pick.Name {
				o.Expected = f.Expected
			}
		}
		p := call(o)
		o.Action, o.Confirm, o.CopyAs = actUpload, true, alias
		return p, call(o)
	}
	p, first := upload(other)
	if p.Decision != "unknown" || !first.OK {
		t.Fatal("first share", p.Message, first.Message)
	}
	must(t, os.WriteFile(path, []byte("second edit"), 0600))
	p, second := upload("")
	if p.Decision != "current" || !second.OK {
		t.Fatal("retry", p.Message, second.Message)
	}
	b, err := admin.Read(s.ctx, scope, other, next.ID{})
	must(t, err)
	if string(b) != "second edit" {
		t.Fatal("lost alias")
	}
	a, err := admin.Read(s.ctx, scope, name, next.ID{})
	must(t, err)
	if string(a) != "original" {
		t.Fatal("original overwritten")
	}
}
