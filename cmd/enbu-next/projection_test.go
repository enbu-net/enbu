package main

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func participant(t *testing.T) (*next.Client, *session, next.Scope) {
	t.Helper()
	ctx := t.Context()
	r := store.NewMemory()
	admin, err := next.Init(ctx, r, store.NewMemory(), testKeys(t))
	must(t, err)
	member, err := next.OpenAt(ctx, r, store.NewMemory(), testKeys(t), admin.Pin())
	must(t, err)
	s := &session{ctx: ctx, c: member, url: "s3://example/team"}
	t.Cleanup(s.close)
	scope := admin.Info().Scopes[0]
	admitEditor(t, admin, s, scope)
	return admin, s, scope
}

func admitEditor(t *testing.T, admin *next.Client, s *session, scope next.Scope) {
	t.Helper()
	request, err := s.c.Request(s.ctx, scope)
	must(t, err)
	must(t, admin.Admit(s.ctx, scope, request, s.c.Device(), next.Writer))
}

func TestRevokedViewDropsBothCatalogs(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	edits := make([]next.Edit, pageRows+1)
	for i := range edits {
		edits[i] = next.Edit{Name: fmt.Sprintf("secret-%d", i), Data: []byte("private")}
	}
	_, err := admin.Share(s.ctx, scope, edits)
	must(t, err)
	op := &operation{Action: actStatus, Paged: true, Scope: hexValue(scope[:])}
	first := s.call(op)
	if !first.OK || first.View.Catalog == "" {
		t.Fatal("missing first page", first.Code)
	}
	op.Catalog = first.View.Catalog
	second := s.call(op)
	if !second.OK || second.View.Catalog == "" || s.visible == nil {
		t.Fatal("missing second page", second.Code)
	}
	tick := &operation{Action: actMaintain, Scope: op.Scope, Anchor: first.View.Anchor, Confirm: true}
	if r := s.call(tick); !r.OK || r.Changed {
		t.Fatal("clean listing refreshed unnecessarily", r.Code)
	}
	must(t, admin.SetRole(s.ctx, scope, s.c.Device(), next.Writer, ""))
	must(t, s.c.Refresh(s.ctx))
	if r := s.call(tick); !r.OK || !r.Changed {
		t.Fatal("did not detect stale membership", r.Code)
	}
	if r := s.call(op); r.Code != "denied" {
		t.Fatal("retired environment is still accessible", r.Code)
	}
	for _, id := range []string{first.View.Catalog, second.View.Catalog} {
		r := s.call(&operation{Action: actBrowse, Scope: op.Scope, Anchor: first.View.Anchor, Catalog: id})
		if r.OK || len(r.Rows) != 0 {
			t.Fatal("previous listing still accessible")
		}
	}
}

func TestDraftPickerAfterRevocation(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	_, err := admin.Share(s.ctx, scope, []next.Edit{{Name: "old", Data: []byte("old")}})
	must(t, err)
	st, err := s.c.Sync(s.ctx, scope)
	must(t, err)
	del := next.Edit{Name: "old", Expected: st.Files[0].Token, Delete: true}
	_, err = s.c.Stage(s.ctx, scope, []next.Edit{del})
	must(t, err)
	raw := []byte{0xff, 0, 9, 3}
	id, err := s.c.Stage(s.ctx, scope, []next.Edit{
		{Name: "下書き.bin", Data: raw}, {Name: "写真", Data: []byte("photo")}, del,
	})
	must(t, err)
	must(t, admin.SetRole(s.ctx, scope, s.c.Device(), next.Writer, ""))
	r := s.call(&operation{Action: actStatus})
	if !r.OK || r.View.Environment.ID != "" || len(r.View.Files) != 0 || len(r.View.Pending) != 2 || !r.View.Unfinished {
		t.Fatal("revoked member must still see local drafts", r.Code)
	}
	drop, keep := &r.View.Pending[0], &r.View.Pending[1]
	if drop.Deletions != 1 || drop.Unreadable || len(drop.Names) != 0 {
		t.Fatal("offered to export deleted files")
	}
	if !keep.Review || keep.ID != hexValue(id[:]) || keep.Scope != hexValue(scope[:]) || keep.Deletions != 1 ||
		!slices.Equal(keep.Names, []string{"下書き.bin", "写真"}) {
		t.Fatal("missing draft file selection")
	}
	var out bytes.Buffer
	must(t, s.c.RestoreDraft(s.ctx, id, keep.Names[0], &out))
	if !bytes.Equal(out.Bytes(), raw) {
		t.Fatal("metadata inspection altered the draft")
	}
}

func TestAccessibleEnvironmentAfterRemoval(t *testing.T) {
	t.Parallel()
	admin, s, first := participant(t)
	second, err := admin.CreateEnvironment(s.ctx, "共有")
	must(t, err)
	admitEditor(t, admin, s, second)
	r := s.call(&operation{Action: actStatus, Scope: hexValue(first[:])})
	if !r.OK || !r.View.Multiple {
		t.Fatal("same-name environments need distinct identifiers")
	}
	must(t, admin.SetRole(s.ctx, first, s.c.Device(), next.Writer, ""))
	r = s.call(&operation{Action: actStatus})
	if !r.OK || r.View.Environment.ID != hexValue(second[:]) {
		t.Fatal("could not open remaining environment", r.Code)
	}
}

func TestOtherScopeDoesNotReloadCatalog(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	v := s.call(&operation{Action: actStatus, Scope: hexValue(scope[:]), Paged: true}).View
	tick := &operation{Action: actMaintain, Scope: v.Environment.ID, Anchor: v.Anchor, Confirm: true}
	other, err := admin.NewScope(s.ctx)
	must(t, err)
	must(t, admin.Cut(s.ctx, other))
	if r := s.call(tick); !r.OK || r.Changed {
		t.Fatal("reloaded unaffected environment")
	}
	must(t, admin.Cut(s.ctx, scope))
	if r := s.call(tick); !r.OK || !r.Changed {
		t.Fatal("missed visible change")
	}
}

func TestUnsealedChangesReachOpenWindow(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	v := s.call(&operation{Action: actStatus, Scope: hexValue(scope[:]), Paged: true}).View
	tick := &operation{Action: actMaintain, Scope: v.Environment.ID, Anchor: v.Anchor, Confirm: true}
	_, err := admin.Share(s.ctx, scope, []next.Edit{{Name: "news", Data: []byte("new")}})
	must(t, err)
	for i := range 10 {
		r := s.call(tick)
		if !r.OK || r.Changed != (i == 9) {
			t.Fatal("missed or too frequent poll", i, r.Code)
		}
	}
	r := s.call(&operation{Action: actStatus, Scope: tick.Scope, Paged: true})
	if !r.OK || len(r.View.Files) != 1 || r.View.Files[0].Name != "news" {
		t.Fatal("missing update")
	}
}
