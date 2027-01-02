package next_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func TestSharedNameSpelling(t *testing.T) {
	t.Parallel()
	for name, problem := range map[string]next.NameProblem{
		"資料/ガイド.txt": "", "家族👨‍👩‍👧.jpg": "", "👩🏽‍💻.txt": "", "❤️‍🔥": "", "1️⃣.txt": "", "全角　空白.txt": "",
		"カ\u3099イド": next.NameForm, "a\u200db": next.NameHidden, "👨\u200d": next.NameHidden, "\u200d👨": next.NameHidden,
		"a\ufe0f": next.NameHidden, "👨\u200d\u200d👩": next.NameHidden, "a\u3164b": next.NameHidden, "a\u2028b": next.NameHidden,
		"a\u2029b": next.NameHidden, "a\u202eb": next.NameHidden, "a\u2800b": next.NameHidden, "葛\U000e0100": next.NameHidden,
		"a:b": next.NameSeparator, "a//b": next.NameEmpty, "a/../b": next.NameReserved, strings.Repeat(" ", 2) + "a": next.NameSpace,
		"\xff": next.NameEncoding, strings.Repeat("a", 513): next.NameTooLong,
	} {
		err := next.CheckFileName(name)
		var got next.NameProblem
		if bad, ok := errors.AsType[*next.NameError](err); ok {
			got = bad.Problem
			want(t, err, next.ErrInvalid)
		}
		if got != problem || (err == nil) != (problem == "") {
			t.Errorf("%q: got %q, want %q", name, got, problem)
		}
	}
	if next.NormalizeName("カ\u3099") != "ガ" {
		t.Error("macOS spelling kept")
	}
}

// deleted leaves b as a deletion and a as a shared file.
func deletedName(t *testing.T) (*team, *next.Status, string, string) {
	t.Helper()
	f := setup(t)
	_, err := f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "a", Data: []byte("A")}, {Name: "b", Data: []byte("B")}})
	ok(t, err)
	tokens := map[string]string{}
	for _, x := range f.status(f.admin).Files {
		tokens[x.Name] = x.Token
	}
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "b", Delete: true, Recycle: true, Expected: tokens["b"]}})
	ok(t, err)
	st := f.status(f.admin)
	return f, st, st.Files[0].Token, st.Files[1].Token
}

func TestDeletedNameCanBeSharedAgain(t *testing.T) {
	t.Parallel()
	f, st, _, gone := deletedName(t)
	e := next.Edit{Anchor: st.Anchor, Name: "b", Expected: gone}
	p, err := f.admin.Compare(f.ctx, f.s, e, "/b", strings.NewReader("new"))
	ok(t, err)
	if p.Decision != "recreate" {
		t.Fatal(p.Decision)
	}
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, "/b", strings.NewReader("new"), next.ID{})
	want(t, err, next.ErrConflict)
	e.Resolve = true
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, "/b", strings.NewReader("new"), next.ID{})
	ok(t, err)
	if string(f.read(f.admin, "b")) != "new" {
		t.Fatal("not shared again")
	}
	// The same approval cannot replace the file that now exists.
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, "/b", strings.NewReader("other"), next.ID{})
	want(t, err, next.ErrConflict)
}

// The path still has a record of the version that was deleted.
func TestDeletedNameFromTrackedCopy(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a := f.status(f.admin).Anchor
	e := next.Edit{Anchor: a, Name: "x"}
	_, _, err := f.admin.UploadCopy(f.ctx, f.s, e, "/x", strings.NewReader("1"), next.ID{})
	ok(t, err)
	e.Expected = f.status(f.admin).Files[0].Token
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "x", Delete: true, Expected: e.Expected}})
	ok(t, err)
	e.Resolve = true
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, "/x", strings.NewReader("2"), next.ID{})
	want(t, err, next.ErrConflict)
	e.Expected = f.status(f.admin).Files[0].Token
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, "/x", strings.NewReader("2"), next.ID{})
	ok(t, err)
	if string(f.read(f.admin, "x")) != "2" {
		t.Fatal("not shared again")
	}
}

func TestRenameToDeletedName(t *testing.T) {
	t.Parallel()
	f, st, source, _ := deletedName(t)
	deleted := st.Files[tokenOf(t, st, "b")].Token
	e := next.Edit{Anchor: st.Anchor, Name: "a", Expected: source}
	_, err := f.admin.Rename(f.ctx, f.s, e, "b")
	want(t, err, next.ErrDeletedName) // Undo of "b" must not end unseen.
	e.Reuse = source
	_, err = f.admin.Rename(f.ctx, f.s, e, "b")
	want(t, err, next.ErrConflict)
	e.Reuse = deleted
	_, err = f.admin.Rename(f.ctx, f.s, e, "b")
	ok(t, err)
	if string(f.read(f.admin, "b")) != "A" {
		t.Fatal("wrong content")
	}
	st = f.status(f.admin)
	_, err = f.admin.Rename(f.ctx, f.s, next.Edit{Anchor: st.Anchor, Name: "b", Expected: st.Files[tokenOf(t, st, "b")].Token, Reuse: st.Files[tokenOf(t, st, "a")].Token}, "a")
	ok(t, err) // Renaming back uses the name left behind by the first move.
	if string(f.read(f.admin, "a")) != "A" {
		t.Fatal("wrong content after moving back")
	}
}

func TestCopyVersionToDeletedName(t *testing.T) {
	t.Parallel()
	f, _, source, _ := deletedName(t)
	w := f.newDevice()
	f.join(w, f.s, next.Writer)
	f.status(w)
	first, err := f.admin.Stage(f.ctx, f.s, []next.Edit{{Name: "a", Data: []byte("1"), Expected: source}})
	ok(t, err)
	_, err = w.Share(f.ctx, f.s, []next.Edit{{Name: "a", Data: []byte("2"), Expected: source}})
	ok(t, err)
	ok(t, f.admin.Send(f.ctx, first))
	st := f.status(f.admin)
	i := tokenOf(t, st, "a")
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "c"}})
	ok(t, err)
	st = f.status(f.admin)
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{{Name: "c", Delete: true, Expected: st.Files[tokenOf(t, st, "c")].Token}})
	ok(t, err)
	st = f.status(f.admin)
	_, err = f.admin.Select(f.ctx, f.s, next.Edit{Anchor: st.Anchor, Name: "a", Expected: st.Files[i].Token, Reuse: st.Files[tokenOf(t, st, "c")].Token}, first, "c")
	ok(t, err)
	if string(f.read(f.admin, "c")) != "1" {
		t.Fatal("wrong copy")
	}
}

func tokenOf(t *testing.T, st *next.Status, name string) int {
	t.Helper()
	for i := range st.Files {
		if st.Files[i].Name == name {
			return i
		}
	}
	t.Fatal("missing", name)
	return -1
}
