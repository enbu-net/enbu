package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func TestOverviewPreservesNewFileNotice(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"same", "other", "failed"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			admin, s, scope := participant(t)
			other, err := admin.CreateEnvironment(s.ctx, "別の環境")
			must(t, err)
			if mode != "failed" {
				admitEditor(t, admin, s, other)
			}
			v := s.call(&operation{Action: actStatus, Scope: hexValue(scope[:]), Paged: true}).View
			tick := &operation{Action: actMaintain, Scope: v.Environment.ID, Anchor: v.Anchor, Confirm: true}
			_, err = admin.Share(s.ctx, scope, []next.Edit{{Name: "news", Data: []byte("unconfirmed")}})
			must(t, err)
			for range 9 {
				if r := s.call(tick); !r.OK || r.Changed {
					t.Fatal(r)
				}
			}
			scopes := []string{v.Environment.ID}
			if mode != "same" {
				scopes = append(scopes, hexValue(other[:]))
			}
			if r := s.call(&operation{Action: actOverview, Scopes: scopes}); r.OK != (mode != "failed") {
				t.Fatal(r)
			}
			if r := s.call(tick); !r.OK || !r.Changed {
				t.Fatal("overview lost pending notification", r)
			}
		})
	}
}

func TestFolderFailureTotals(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	v := s.call(&operation{Action: actStatus}).View
	dir := filepath.Join(t.TempDir(), "batch")
	must(t, os.Mkdir(dir, 0o700))
	for _, name := range []string{".skip", "a", "b"} {
		must(t, os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o600))
	}
	d := &Desktop{session: s, directory: func() (string, error) { return dir, nil }}
	op := &operation{Action: actBulk, Preview: true, Folder: true, Scope: v.Environment.ID, Anchor: v.Anchor}
	preview := groupCall(t, d, op)
	if !preview.OK || preview.Count != 2 || preview.Skipped != 1 {
		t.Fatal(preview)
	}
	must(t, os.WriteFile(filepath.Join(dir, "b"), []byte("modified"), 0o600))
	op.ID, op.Preview, op.Confirm = preview.ID, false, true
	r := groupCall(t, d, op)
	if r.OK || r.Count != 1 || r.Skipped != 1 || r.Name != "batch/b" || !strings.Contains(r.Message, "スキップ 1 件") {
		t.Fatal("inconsistent counts", r)
	}
}

func TestCombinedExportPreflight(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	scope := s.c.Info().Scopes[0]
	id, err := s.c.Share(s.ctx, scope, []next.Edit{{Name: "docs"}, {Name: "docs/a"}})
	must(t, err)
	a := selection{Scope: hexValue(scope[:]), Version: hexValue(id[:]), Name: "docs"}
	b := selection{Scope: strings.ToUpper(a.Scope), Version: a.Version, Name: "docs/a"}
	invalid := a
	invalid.Name = "../docs"
	for _, selections := range [][]selection{{a, b}, {b, a}, {a, a}, {a, invalid}} {
		dir := t.TempDir()
		result := s.call(&operation{Action: actSaveGroup, Path: dir, Confirm: true, Selections: selections})
		files, err := os.ReadDir(dir)
		must(t, err)
		if result.OK || result.Count != 0 || len(files) != 0 {
			t.Fatalf("unrepresentable selection wrote files: %+v", result)
		}
	}
}

func TestCombinedExportPartialFolder(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	scope := s.c.Info().Scopes[0]
	id, err := s.c.Share(s.ctx, scope, []next.Edit{{Name: "first", Data: []byte("keep")}})
	must(t, err)
	a := selection{Scope: hexValue(scope[:]), Version: hexValue(id[:]), Name: "first"}
	b := a
	b.Name = "missing"
	dir := t.TempDir()
	result := s.call(&operation{Action: actSaveGroup, Path: dir, Confirm: true, Selections: []selection{a, b}})
	if result.OK || result.Count != 1 || result.Name != "missing" || result.LocalName == "" || !strings.Contains(result.Message, result.LocalName) {
		t.Fatalf("prior saves not located: %+v", result)
	}
	raw, err := os.ReadFile(filepath.Join(dir, result.LocalName, a.Scope, a.Name))
	must(t, err)
	if string(raw) != "keep" {
		t.Fatal("lost prior file")
	}
}

func TestOverviewRevocationDropsCursor(t *testing.T) {
	t.Parallel()
	admin, s, scope := participant(t)
	edits := make([]next.Edit, pageRows+1)
	for i := range edits {
		edits[i].Name = fmt.Sprintf("entry-%03d", i)
	}
	_, err := admin.Share(s.ctx, scope, edits)
	must(t, err)
	v := s.call(&operation{Action: actStatus, Scope: hexValue(scope[:]), Paged: true}).View
	if v.Catalog == "" {
		t.Fatal("expected a paginated result")
	}
	must(t, admin.SetRole(s.ctx, scope, s.c.Device(), next.Writer, ""))
	if r := s.call(&operation{Action: actOverview, Scopes: []string{v.Environment.ID}}); r.Code != "denied" {
		t.Fatal(r)
	}
	r := s.call(&operation{Action: actBrowse, Catalog: v.Catalog, Scope: v.Environment.ID, Anchor: v.Anchor, Offset: pageRows})
	if r.OK || len(r.Rows) != 0 {
		t.Fatal("secondary view learned revocation but left a readable main catalog")
	}
}

func TestOverviewPageBound(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	a := s.c.Info().Scopes[0]
	b, err := s.c.CreateEnvironment(s.ctx, "another")
	must(t, err)
	edits := make([]next.Edit, pageRows+1)
	for i := range edits {
		edits[i].Name = fmt.Sprintf("entry-%03d", i)
	}
	for _, scope := range []next.Scope{a, b} {
		_, err = s.c.Share(s.ctx, scope, edits)
		must(t, err)
	}
	op := &operation{Action: actOverview, Scopes: []string{hexValue(b[:]), hexValue(a[:])}}
	for _, offset := range []int{0, 99, 200, math.MaxInt} {
		op.Offset = offset
		result := s.call(op)
		n := min(pageRows, max(2*len(edits)-offset, 0))
		if !result.OK || result.Count != 2*len(edits) || len(result.Rows) != n || cap(result.Rows) > pageRows || result.More != (offset+n < result.Count) {
			t.Fatalf("offset=%d count=%d len=%d cap=%d more=%v", offset, result.Count, len(result.Rows), cap(result.Rows), result.More)
		}
		for j, row := range result.Rows {
			if row.Name != edits[(offset+j)/2].Name || j != 0 && result.Rows[j-1].Name == row.Name && result.Rows[j-1].Scope == row.Scope {
				t.Fatal("duplicate or misordered page", offset, j)
			}
		}
	}
	op.Offset, op.Name = 0, "ENTRY-10"
	if r := s.call(op); !r.OK || r.Count != 2 || len(r.Rows) != 2 || r.Rows[0].Scope == r.Rows[1].Scope {
		t.Fatal("lost same-name results", r)
	}
}

func TestCombinedExportEditKeepsOrigin(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	a := s.c.Info().Scopes[0]
	b, err := s.c.CreateEnvironment(s.ctx, "共有先")
	must(t, err)
	const sharedName = "資料/発注書.txt"
	group := &operation{Action: actSaveGroup, Confirm: true, Path: t.TempDir()}
	for _, scope := range []next.Scope{a, b} {
		id, err := s.c.Share(s.ctx, scope, []next.Edit{{Name: sharedName, Data: []byte(hexValue(scope[:]))}})
		must(t, err)
		group.Selections = append(group.Selections, selection{Scope: hexValue(scope[:]), Name: sharedName, Version: hexValue(id[:])})
	}
	result := s.call(group)
	if !result.OK || result.Count != 2 {
		t.Fatal(result)
	}
	origin := filepath.Join(group.Path, result.Name, hexValue(a[:]), sharedName)
	must(t, os.WriteFile(origin, []byte("edited"), 0o600))
	view := s.call(&operation{Action: actStatus, Scope: hexValue(a[:])}).View
	d := &Desktop{session: s, open: func() (string, error) { return origin, nil }}
	picked := d.choose(hexValue(a[:]))
	if !picked.OK || picked.Name != sharedName || picked.LocalName != filepath.Base(origin) {
		t.Fatal(picked)
	}
	upload := &operation{Action: actUpload, Name: picked.Name, ID: picked.ID, Expected: view.Files[0].Expected, Anchor: view.Anchor, Confirm: true, Scope: hexValue(b[:])}
	if r := groupCall(t, d, upload); r.Code != "denied" {
		t.Fatal("reused ticket across scopes", r)
	}
	upload.Scope = hexValue(a[:])
	if r := groupCall(t, d, upload); !r.OK {
		t.Fatal(r)
	}
	x, err := s.c.Read(s.ctx, a, sharedName, next.ID{})
	must(t, err)
	y, err := s.c.Read(s.ctx, b, sharedName, next.ID{})
	must(t, err)
	if string(x) != "edited" || string(y) != hexValue(b[:]) {
		t.Fatal("edited a different file")
	}
}
