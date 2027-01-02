package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type interruptedDesktop struct {
	*store.Memory
	keyPrefix string
	desktop   *Desktop
}

func (r *interruptedDesktop) Create(ctx context.Context, key string, data []byte) error {
	if r.keyPrefix != "" && strings.HasPrefix(key, r.keyPrefix) {
		r.keyPrefix = ""
		r.desktop.Cancel()
	}
	return r.Memory.Create(ctx, key, data)
}
func deliveryClick(t *testing.T, d *Desktop, op *operation) *response {
	t.Helper()
	raw, err := json.Marshal(op)
	must(t, err)
	var responseBody response
	must(t, json.Unmarshal([]byte(d.Execute(string(raw))), &responseBody))
	return &responseBody
}
func TestDesktopPauseAndRoleStop(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	r := &interruptedDesktop{Memory: store.NewMemory()}
	admin, err := next.Init(ctx, r, store.NewMemory(), testKeys(t))
	must(t, err)
	peer, err := next.OpenAt(ctx, r, store.NewMemory(), testKeys(t), admin.Pin())
	must(t, err)
	scope := admin.Info().Scopes[0]
	id := peer.Device()
	req, err := peer.Request(ctx, scope)
	must(t, err)
	must(t, admin.Admit(ctx, scope, req, id, next.Reader))
	s := &session{ctx: ctx, c: admin, url: "s3://example/team"}
	t.Cleanup(s.close)
	path := filepath.Join(t.TempDir(), "notes.txt")
	must(t, os.WriteFile(path, []byte("ordinary notes"), 0600))
	d := &Desktop{session: s, open: func() (string, error) { return path, nil }}
	r.desktop = d
	click := func(op *operation) *response { return deliveryClick(t, d, op) }
	status := operation{Action: actStatus, Scope: hexValue(scope[:]), Paged: true}
	v := click(&status).View
	chosen := click(&operation{Action: "choose"})
	share := operation{Action: actCompare, ID: chosen.ID, Name: chosen.Name, Anchor: v.Anchor, Scope: status.Scope, Preview: true, ShowInputs: true}
	if !click(&share).OK {
		t.Fatal("comparison failed")
	}
	r.keyPrefix = "e-"
	share.Action, share.Confirm = actUpload, true
	paused := click(&share)
	if paused.Code != "paused" {
		t.Fatalf("upload response=%+v", paused)
	}
	transfer := click(&status).View.Pending
	if len(transfer) != 1 || transfer[0].Confirmed != "" || transfer[0].Published || !transfer[0].Remote || !transfer[0].Paused {
		t.Fatal("unexpected transfer")
	}
	first, err := peer.Sync(ctx, scope)
	must(t, err)
	if len(first.Files) != 0 {
		t.Fatal("unexpected remote file")
	}
	if !click(&operation{Action: actMaintain, Anchor: v.Anchor, Scope: status.Scope, Confirm: true}).OK {
		t.Fatal("maintenance failed")
	}
	second, err := peer.Sync(ctx, scope)
	must(t, err)
	if len(second.Files) != 0 {
		t.Fatal("automatic publication after an explicit stop")
	}
	if !click(&operation{Action: actRetry, ID: transfer[0].ID, Confirm: true}).OK {
		t.Fatal("could not resume")
	}
	saved, err := peer.Read(ctx, scope, "notes.txt", next.ID{})
	must(t, err)
	if string(saved) != "ordinary notes" {
		t.Fatal("incorrect contents after manual retry")
	}
	r.keyPrefix = "r-"
	aborted := click(&operation{Action: actRole, Device: hexValue(id[:]), Scope: status.Scope, Anchor: v.Anchor, From: string(next.Reader), Role: string(next.Writer), Confirm: true})
	if aborted.Code != "cancelled" {
		t.Fatalf("role response=%+v", aborted)
	}
	before, err := peer.Sync(ctx, scope)
	must(t, err)
	if !click(&status).OK {
		t.Fatal("status failed")
	}
	after, err := peer.Sync(ctx, scope)
	must(t, err)
	if before.Members[id] != next.Reader || after.Members[id] != next.Reader {
		t.Fatal("status granted write access after a stop")
	}
}
