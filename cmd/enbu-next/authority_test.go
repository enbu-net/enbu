package main

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func testMultiRemoval(t *testing.T) (*Desktop, *next.Client, []next.Scope) {
	t.Helper()
	ctx := t.Context()
	remote := store.NewMemory()
	owner, err := next.Init(ctx, remote, store.NewMemory(), testKeys(t))
	must(t, err)
	_, err = owner.NewScope(ctx)
	must(t, err)
	other, err := next.OpenAt(ctx, remote, store.NewMemory(), testKeys(t), owner.Pin())
	must(t, err)
	scopes := owner.Info().Scopes
	for _, scope := range scopes {
		req, e := other.Request(ctx, scope)
		must(t, e)
		must(t, owner.Admit(ctx, scope, req, other.Device(), next.Writer))
	}
	return &Desktop{session: &session{ctx: ctx, c: owner}}, other, scopes
}

func TestNativeDeviceRemoval(t *testing.T) {
	t.Parallel()
	d, other, scopes := testMultiRemoval(t)
	t.Cleanup(d.session.close)
	id := other.Device()
	op := operation{Action: actRemoveAll, Device: hexValue(id[:]), Preview: true}
	run := func() *response {
		t.Helper()
		raw, err := json.Marshal(&op)
		must(t, err)
		return d.execute(string(raw))
	}
	_, err := other.Upload(t.Context(), scopes[0], next.Edit{Name: "test.bin"}, strings.NewReader(strings.Repeat("b", next.ChunkSize*4+1)))
	must(t, err)
	p := run()
	if !p.OK || p.ID == "" || len(p.Affected) != 2 || p.Affected[0].ID == p.Affected[1].ID {
		t.Fatal("missing scope details", p.Code)
	}
	op.Preview, op.Review = false, p.ID
	if run().Code != "confirmation_required" {
		t.Fatal("removed without confirmation")
	}
	op.Confirm = true
	held := run()
	if held.Code != "review_required" || held.Count != 1 || held.ID == "" || held.ID == p.ID || len(held.Affected) != 2 {
		t.Fatal("hold not disclosed", held.Code)
	}
	for _, scope := range scopes {
		_, err = other.Sync(t.Context(), scope)
		must(t, err)
	}
	op.Review = held.ID
	if r := run(); !r.OK {
		t.Fatal(r.Code)
	}
	for _, scope := range scopes {
		if _, e := other.Sync(t.Context(), scope); !errors.Is(e, next.ErrDenied) {
			t.Fatal("access after removal", e)
		}
	}
}

func TestRPCDowngradeReview(t *testing.T) {
	t.Parallel()
	d, other, scopes := testMultiRemoval(t)
	t.Cleanup(d.session.close)
	id := other.Device()
	scope := scopes[0]
	_, err := other.Upload(t.Context(), scope, next.Edit{Name: "test.bin"}, strings.NewReader(strings.Repeat("v", next.ChunkSize*4+1)))
	must(t, err)
	op := operation{Action: actRole, Device: hexValue(id[:]), Scope: hexValue(scope[:]), From: string(next.Writer), Role: string(next.Reader), Confirm: true}
	p := d.session.call(&op)
	if p.Code != "review_required" || len(p.Affected) != 1 || p.Affected[0].ID != op.Scope {
		t.Fatal("missing review", p.Code)
	}
	op.Review = p.ID
	op.Role, op.Remove = "", true
	if d.session.call(&op).Code != "invalid" {
		t.Fatal("reused downgrade review for removal")
	}
	op.Role, op.Remove = string(next.Reader), false
	if r := d.session.call(&op); !r.OK {
		t.Fatal(r.Code)
	}
	for i, s := range scopes {
		st, e := other.Sync(t.Context(), s)
		must(t, e)
		if st.Members[id] != []next.Role{next.Reader, next.Writer}[i] {
			t.Fatal("incorrect roles")
		}
	}
}

func TestNoInvitationToArchivedEnvironment(t *testing.T) {
	t.Parallel()
	d, _, scopes := testMultiRemoval(t)
	t.Cleanup(d.session.close)
	s := d.session
	s.url = originURL
	info, err := s.c.Describe(t.Context(), scopes[0])
	must(t, err)
	must(t, s.c.ConfigureEnvironment(t.Context(), scopes[0], info.Anchor, "archive", true))
	for i, scope := range scopes {
		got := s.call(&operation{Action: actInvite, Scope: hexValue(scope[:])})
		if i == 0 && got.Code != "denied" || i != 0 && (!got.OK || got.Invite == "") {
			t.Fatal(got.Code)
		}
	}
}
