package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func groupCall(t *testing.T, d *Desktop, o *operation) *response {
	t.Helper()
	raw, err := json.Marshal(o)
	must(t, err)
	return d.execute(string(raw))
}

func TestFolderTickets(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	current := s.call(&operation{Action: actStatus}).View
	dir := filepath.Join(t.TempDir(), "folder")
	must(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o700))
	contents := []byte{0, 255, 0}
	item := filepath.Join(dir, "sub", "二つ.bin")
	for _, path := range []string{item, filepath.Join(dir, "a"), filepath.Join(dir, ".hidden")} {
		must(t, os.WriteFile(path, contents, 0o600))
	}
	d := &Desktop{session: s, directory: func() (string, error) { return dir, nil }}
	op := &operation{Action: actBulk, Preview: true, Folder: true, Scope: current.Environment.ID, Anchor: current.Anchor}
	preview := groupCall(t, d, op)
	if !preview.OK || preview.Count != 2 || preview.Skipped != 1 || preview.Names[1] != "folder/sub/二つ.bin" {
		t.Fatal(preview)
	}
	op.ID, op.Preview, op.Confirm = preview.ID, false, true
	must(t, os.WriteFile(filepath.Join(dir, "unseen"), contents, 0o600))
	op.Scope = "wrong"
	if groupCall(t, d, op).OK {
		t.Fatal("scope changed")
	}
	op.Scope = current.Environment.ID
	sent := groupCall(t, d, op)
	if !sent.OK || sent.Count != 2 || sent.Skipped != 1 {
		t.Fatal(sent)
	}
	if groupCall(t, d, op).OK {
		t.Fatal("ticket replay")
	}
	st, err := s.c.Sync(s.ctx, s.c.Info().Scopes[0])
	must(t, err)
	if len(st.Files) != 2 {
		t.Fatal("published an unselected file")
	}
	must(t, os.WriteFile(item, []byte("new data"), 0o600))
	retry := s.call(&operation{Action: actBulk, Files: []string{dir}, Folder: true, Confirm: true, Anchor: current.Anchor})
	if !retry.OK || retry.Count != 1 || retry.Skipped != 3 {
		t.Fatal(retry)
	}
	got, err := s.c.Read(s.ctx, st.Scope, "folder/sub/二つ.bin", next.ID{})
	must(t, err)
	if !bytes.Equal(got, contents) {
		t.Fatal("silently replaced an existing file")
	}
}

func TestMultiSelectionGuards(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	current := s.call(&operation{Action: actStatus}).View
	file := filepath.Join(t.TempDir(), "a")
	must(t, os.WriteFile(file, []byte("old"), 0o600))
	d := &Desktop{session: s, many: func() ([]string, error) { return []string{file}, nil }}
	op := &operation{Action: actBulk, Preview: true, Scope: current.Environment.ID, Anchor: current.Anchor}
	preview := groupCall(t, d, op)
	if !preview.OK || preview.Count != 1 {
		t.Fatal(preview)
	}
	op.ID, op.Preview = preview.ID, false
	if groupCall(t, d, op).OK {
		t.Fatal("missing confirmation")
	}
	op.Confirm = true
	op.Files = []string{file}
	if groupCall(t, d, op).OK {
		t.Fatal("webview supplied a path")
	}
	op.Files = nil
	must(t, os.WriteFile(file, []byte("replacement"), 0o600))
	if reply := groupCall(t, d, op); reply.OK || reply.Code != "conflict" {
		t.Fatal(reply)
	}
}

func TestCombinedExport(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	a := s.c.Info().Scopes[0]
	b, err := s.c.CreateEnvironment(s.ctx, "another")
	must(t, err)
	var scopes []string
	const name = "docs/report"
	for _, id := range []next.Scope{a, b} {
		scopes = append(scopes, hexValue(id[:]))
		_, err = s.c.Share(s.ctx, id, []next.Edit{{Name: name, Data: id[:]}})
		must(t, err)
	}
	res := s.call(&operation{Action: actOverview, Scopes: scopes, Name: "REPORT"})
	if !res.OK || len(res.Rows) != 2 || res.Rows[0].Scope == res.Rows[1].Scope {
		t.Fatal(res)
	}
	op := &operation{Action: actSaveGroup, Confirm: true}
	for _, f := range res.Rows {
		op.Selections = append(op.Selections, selection{Scope: f.Scope, Name: f.Name, Version: f.Versions[0].ID})
	}
	dir := t.TempDir()
	d := &Desktop{session: s, directory: func() (string, error) { return dir, nil }}
	result := groupCall(t, d, op)
	if !result.OK || result.Count != 2 {
		t.Fatal(result)
	}
	for _, scope := range scopes {
		raw, err := os.ReadFile(filepath.Join(dir, result.Name, scope, name))
		must(t, err)
		if hexValue(raw) != scope {
			t.Fatal("crossed environment names")
		}
	}
	if s.call(&operation{Action: actOverview, Scopes: []string{scopes[0], scopes[0]}}).OK {
		t.Fatal("duplicate scope")
	}
}

func TestStorageProbe(t *testing.T) {
	t.Parallel()
	_, err := awsClient(&operation{User: "only"}, new(place))
	if !errors.Is(err, errAWS) {
		t.Fatal(err)
	}
	_, err = awsClient(&operation{User: "user", Token: "secret", SessionToken: "temporary"}, new(place))
	must(t, err)
	remote := store.NewMemory()
	r := new(response)
	if !errors.Is(probe(t.Context(), remote, r), next.ErrMissing) {
		t.Fatal("reported empty store as ready")
	}
	must(t, remote.Write("r-00000000000000000000", []byte("testing access only")))
	must(t, probe(t.Context(), remote, r))
	if n, _ := remote.Size(); n != 1 || r.Message == "" {
		t.Fatal(r)
	}
}
