package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestRoleRequiresCurrentReview(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote := store.NewMemory()
	owner, err := next.Init(ctx, remote, store.NewMemory(), testKeys(t))
	must(t, err)
	other, err := next.OpenAt(ctx, remote, store.NewMemory(), testKeys(t), owner.Pin())
	must(t, err)
	scope, id := owner.Info().Scopes[0], other.Device()
	join := func() {
		t.Helper()
		request, err := other.Request(ctx, scope)
		must(t, err)
		must(t, owner.Admit(ctx, scope, request, id, next.Reader))
	}
	join()
	s := &session{ctx: ctx, c: owner}
	t.Cleanup(s.close)
	d := Desktop{session: s}
	op := operation{Action: actRole, Scope: hexValue(scope[:]), From: string(next.Reader), Device: hexValue(id[:]), Remove: true, Confirm: true}
	execute := func() *response {
		t.Helper()
		raw, err := json.Marshal(&op)
		must(t, err)
		return d.execute(string(raw))
	}
	first, err := owner.Sync(ctx, scope)
	must(t, err)
	if execute().Code != "invalid" || !s.call(&op).OK {
		t.Fatal("only a direct CLI request may omit the reviewed snapshot")
	}
	if _, err := other.Sync(ctx, scope); !errors.Is(err, next.ErrDenied) {
		t.Fatal("removed device retained access", err)
	}
	join()
	current, err := owner.Sync(ctx, scope)
	must(t, err)
	for _, role := range []string{"", string(next.Writer)} {
		op.Role, op.Remove = role, role == ""
		for _, a := range []next.ID{first.Anchor, {}} {
			op.Anchor = hexValue(a[:])
			if execute().Code != "conflict" {
				t.Fatal("review from a previous membership or zero anchor accepted")
			}
		}
	}
	op.Role, op.Anchor = string(next.Writer), hexValue(current.Anchor[:])
	if !execute().OK {
		t.Fatal("current review refused")
	}
	st, err := other.Sync(ctx, scope)
	must(t, err)
	if st.Members[id] != next.Writer {
		t.Fatal("reviewed role change not applied")
	}
}

func TestDesktopAutomaticProtection(t *testing.T) {
	t.Parallel()
	d := Desktop{session: testSession(t)}
	for _, action := range []string{actOffboard, actStartRekey, actRekey, actCut, actPrune} {
		raw, err := json.Marshal(&operation{Action: action, Confirm: true, StorageRevoked: action == actOffboard})
		must(t, err)
		if r := d.execute(string(raw)); r.OK || r.Code != "invalid" {
			t.Fatal("desktop accepted manual maintenance", action)
		}
	}
}

func TestNativeStopSharingStartsProtection(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	scope := s.c.Info().Scopes[0]
	_, err := s.c.Upload(s.ctx, scope, next.Edit{Name: "shared"}, strings.NewReader("source"))
	must(t, err)
	must(t, s.c.Cut(s.ctx, scope))
	d := Desktop{session: s}
	before := d.execute(`{"action":"status"}`)
	if !before.OK {
		t.Fatal(before.Code)
	}
	op := operation{Action: actRole, Scope: before.View.Environment.ID, Anchor: before.View.Anchor, From: string(next.Reader), Remove: true, Confirm: true}
	for _, m := range before.View.Members {
		if m.Role == next.Reader {
			op.Device = m.ID
		}
	}
	raw, err := json.Marshal(&op)
	must(t, err)
	if result := d.execute(string(raw)); !result.OK {
		t.Fatal(result.Code)
	}
	if !d.needsWarning() {
		t.Fatal("allowed closing before the first protection step")
	}
	st, err := s.c.Sync(s.ctx, scope)
	must(t, err)
	if len(st.Members) != 1 || st.Protection.Active != 1 || st.Protection.Due != 0 {
		t.Fatal("ordinary stop must remove access and schedule immediate protection")
	}
	if result := d.execute(`{"action":"maintain","confirm":true}`); !result.OK || !result.Changed {
		t.Fatal("automatic maintenance did not progress", result.Code)
	}
	st, err = s.c.Sync(s.ctx, scope)
	must(t, err)
	if d.needsWarning() || st.Protection.Active != 0 || st.Protection.Deferred != 0 {
		t.Fatal("automatic maintenance failed to protect the shared file")
	}
	contents, err := s.c.Read(s.ctx, scope, "shared", next.ID{})
	must(t, err)
	if string(contents) != "source" {
		t.Fatal("file changed")
	}
}
