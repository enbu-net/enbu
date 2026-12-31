package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type batchCase struct {
	s     *session
	scope next.Scope
	ids   [2]next.DeviceID
	op    operation
}

func newBatchCase(t *testing.T) *batchCase {
	t.Helper()
	ctx := t.Context()
	remote := store.NewMemory()
	c, err := next.Init(ctx, remote, store.NewMemory(), testKeys(t))
	must(t, err)
	s := &session{ctx: ctx, c: c}
	t.Cleanup(s.close)
	scope := c.Info().Scopes[0]
	b := &batchCase{s: s, scope: scope, op: operation{Action: actApprove, Scope: hexValue(scope[:]), Confirm: true}}
	dir := t.TempDir()
	for i, role := range []next.Role{next.Reader, next.Writer} {
		client, err := next.OpenAt(ctx, remote, store.NewMemory(), testKeys(t), c.Pin())
		must(t, err)
		raw, err := client.Request(ctx, scope)
		must(t, err)
		req, err := wire.DecodeJoinRequest(raw, joinLimit)
		must(t, err)
		label := []string{"佐藤のPC", "鈴木のPC"}[i]
		path := filepath.Join(dir, label+".bin")
		must(t, saveBytes(path, raw))
		b.ids[i] = client.Device()
		b.op.Batch = append(b.op.Batch, approval{Path: path, Label: label, Role: role, Code: strings.ToUpper(req.ComparisonCode())})
	}
	return b
}

func (b *batchCase) verify(t *testing.T, before next.Pin) {
	t.Helper()
	st, err := b.s.c.Sync(t.Context(), b.scope)
	must(t, err)
	if b.s.c.Pin().Number != before.Number+1 || len(st.Members) != 3 {
		t.Fatal("batch must publish once")
	}
	for i, id := range b.ids {
		if st.Members[id] != b.op.Batch[i].Role || st.Labels[id] != b.op.Batch[i].Label {
			t.Fatal("rights or label from a different application")
		}
	}
}

func TestAtomicBatchApproval(t *testing.T) {
	t.Parallel()
	b := newBatchCase(t)
	before := b.s.c.Pin()
	second := b.op.Batch[1]
	for _, change := range []func(*operation){
		func(o *operation) { o.Confirm = false },
		func(o *operation) { o.Batch[1].Label = "" },
		func(o *operation) { o.Batch[1].Role = next.Owner },
		func(o *operation) { o.Batch[1].Path = o.Batch[0].Path },
		func(o *operation) { o.Batch[1].Code = strings.ToLower(o.Batch[0].Code) },
		func(o *operation) { o.Batch[1].Code = "wrong" },
		func(o *operation) { o.Label = "ambiguous" },
		func(o *operation) { o.Action = actDesignate },
	} {
		o := b.op
		change(&o)
		if b.s.call(&o).OK || b.s.c.Pin() != before {
			t.Fatal("approval changed membership on failure")
		}
		b.op.Batch[1] = second
	}
	raw, err := json.Marshal(&b.op)
	must(t, err)
	o, err := arguments([]string{actApprove, "--json"}, bytes.NewReader(raw))
	must(t, err)
	if len(o.Batch) != 2 || o.Batch[1].Code != second.Code {
		t.Fatal("CLI lost an application")
	}
	var output bytes.Buffer
	must(t, b.s.lines(bytes.NewReader(raw), &output))
	var r response
	must(t, json.Unmarshal(output.Bytes(), &r))
	if !r.OK || strings.Contains(output.String(), second.Code) || strings.Contains(output.String(), second.Path) {
		t.Fatal("bad RPC response", r.Code)
	}
	b.verify(t, before)
}

func TestBatchRejectsExistingDevice(t *testing.T) {
	t.Parallel()
	b := newBatchCase(t)
	second := b.op.Batch[1]
	raw, id, err := checkedRequest(second.Path, second.Code, b.scope)
	must(t, err)
	must(t, b.s.c.Admit(t.Context(), b.scope, raw, id, next.Reader))
	before := b.s.c.Pin()
	if b.s.call(&b.op).OK || b.s.c.Pin() != before {
		t.Fatal("duplicate last member admitted the first")
	}
	st, err := b.s.c.Sync(t.Context(), b.scope)
	must(t, err)
	if len(st.Members) != 2 || st.Members[id] != next.Reader {
		t.Fatal("incorrect roster after failed batch")
	}
}

func TestNativeBatchApproval(t *testing.T) {
	t.Parallel()
	b := newBatchCase(t)
	before := b.s.c.Pin()
	var files []string
	d := Desktop{session: b.s, open: func() (string, error) {
		if len(files) == 0 {
			t.Fatal("unexpected picker")
		}
		path := files[0]
		files = files[1:]
		return path, nil
	}}
	run := func() *response {
		t.Helper()
		raw, err := json.Marshal(&b.op)
		must(t, err)
		return d.execute(string(raw))
	}
	a, z := b.op.Batch[0].Path, b.op.Batch[1].Path
	b.op.Batch[0].Path = ""
	if run().Code != "invalid" {
		t.Fatal("accepted path from webview")
	}
	b.op.Batch[1].Path = ""
	files = []string{z, ""}
	if run().Code != cancelled || b.s.c.Pin() != before {
		t.Fatal("cancelled batch admitted a device")
	}
	files = []string{z, z}
	if run().Code != "denied" || b.s.c.Pin() != before {
		t.Fatal("duplicate file accepted")
	}
	files = []string{z, a}
	if r := run(); !r.OK {
		t.Fatal(r.Code)
	}
	b.verify(t, before)
}
