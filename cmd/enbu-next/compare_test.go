package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func TestOfflineNativeTicket(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	ctx := s.ctx
	const name = "notes.txt"
	_, err := admin.Share(s.ctx, scope, []next.Edit{{Name: name, Data: []byte("09:00\nStation\n")}})
	must(t, err)
	path := filepath.Join(t.TempDir(), name)
	d := Desktop{session: s, open: func() (string, error) { return path, nil }, save: func(string) (string, error) { return path, nil }}
	call := func(o *operation) *response {
		t.Helper()
		b, err := json.Marshal(o)
		must(t, err)
		return d.execute(string(b))
	}
	before := call(&operation{Action: actStatus}).View
	call(&operation{Action: actDownload, Name: name, Version: before.Files[0].Versions[0].ID})
	must(t, os.WriteFile(path, []byte("10:00\nStation\n"), 0600))
	_, err = admin.Share(ctx, scope, []next.Edit{{Name: name, Data: []byte("09:00\nPark\n"), Expected: before.Files[0].Expected}})
	must(t, err)
	fresh := call(&operation{Action: actStatus}).View
	if fresh.Files[0].Expected == before.Files[0].Expected {
		t.Fatal("expected intervening edit")
	}

	choose := func() string { return call(&operation{Action: "choose"}).ID }
	o := &operation{Action: actUpload, Name: name, ID: choose(), Anchor: fresh.Anchor, Expected: fresh.Files[0].Expected, Confirm: true}
	if r := call(o); r.Code != "conflict" {
		t.Fatal("blind overwrite", r.Code)
	}
	o.ID, o.Action = choose(), actCompare
	p := call(o)
	if !p.OK || p.Text != "" || p.ID == "" {
		t.Fatal("implicit preview or missing approval")
	}
	o.Preview = true
	preview := call(o)
	if !preview.OK || preview.Text != "10:00\nPark\n" || p.ID != preview.ID {
		t.Fatal("wrong proposed content")
	}
	o.Action, o.Review = actUpload, preview.ID
	if r := call(o); !r.OK || call(o).OK {
		t.Fatal("ticket did not work exactly once", r.Code)
	}
	b, err := admin.Read(s.ctx, scope, name, next.ID{})
	must(t, err)
	if string(b) != preview.Text {
		t.Fatal("wrong shared bytes")
	}
	local, err := os.ReadFile(path)
	must(t, err)
	if bytes.Equal(local, b) {
		t.Fatal("source modified")
	}
}

func TestNativeHeldChanges(t *testing.T) {
	t.Parallel()
	admin, writer, scope := participant(t)
	data := bytes.Repeat([]byte{17}, 4*next.ChunkSize+1)
	_, err := writer.c.Upload(writer.ctx, scope, next.Edit{Name: "pending"}, bytes.NewReader(data))
	must(t, err)
	s := &session{ctx: writer.ctx, c: admin}
	t.Cleanup(s.close)
	id := writer.c.Device()
	v := s.call(&operation{Action: actStatus}).View
	op := &operation{Action: actRole, From: string(next.Writer), Device: hexValue(id[:]), Anchor: v.Anchor, Remove: true, Confirm: true}
	r := s.call(op)
	if r.Code != "review_required" || r.ID == "" || r.Count != 1 {
		t.Fatalf("undisclosed held changes %s", r.Code)
	}
	op.ID, op.Action, op.Remove, op.Confirm = r.ID, actEmergency, false, false
	if s.call(op).Code != "confirmation_required" {
		t.Fatal("unconfirmed removal")
	}
	op.Confirm = true
	if !s.call(op).OK || s.call(op).OK {
		t.Fatal("stale removal")
	}
	if writer.call(&operation{Action: actStatus, Scope: v.Environment.ID}).Code != "denied" {
		t.Fatal("still accessible")
	}
}
