package next_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// Two ordinary single-version soft deletes are independently persisted
// before either reaches the shared inbox.
func TestTwoDeletes(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, strings.NewReader(originText))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	e := observed(f)
	e.Delete = true
	e.Recycle = true
	first, err := d.Stage(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	single := f.status(f.admin).Files[0]
	if !single.Restorable {
		t.Fatal("single delete did not permit undo")
	}
	ok(t, d.Send(f.ctx, first))
	both := f.status(f.admin).Files[0]
	if len(both.Versions) != 1 || !both.Versions[0].Deleted || !both.Restorable || both.Token == single.Token {
		t.Fatal("changed double delete", both)
	}
	before, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(64)
	f.restart(f.admin)
	after, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	both = f.status(f.admin).Files[0]
	if len(before) != 1 || len(after) != 1 || !both.Restorable {
		t.Fatal("lost undo data", len(before), len(after))
	}
	stale := observed(f)
	stale.Expected = single.Token
	_, err = f.admin.Select(f.ctx, f.s, stale, next.ID{}, "")
	want(t, err, next.ErrConflict)
	_, err = f.admin.Select(f.ctx, f.s, observed(f), next.ID{}, "")
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(64)
	f.restart(d)
	if string(f.read(d, secretFile)) != originText || len(f.status(d).Files[0].Versions) != 1 {
		t.Fatal("restoration did not resolve both deletes")
	}
}

func TestDeletePlusEdit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, err := f.admin.Share(f.ctx, f.s, write(originText, ""))
	ok(t, err)
	e := observed(f)
	edit, err := f.admin.Stage(f.ctx, f.s, write(localText, e.Expected))
	ok(t, err)
	e.Delete, e.Recycle = true, true
	id, err := f.admin.Stage(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	ok(t, f.admin.Send(f.ctx, id))
	ok(t, f.admin.Send(f.ctx, edit))
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(32)
	s := f.status(f.admin).Files[0]
	if s.Restorable || len(s.Versions) != 3 {
		t.Fatal("a live change was hidden")
	}
	b, err := f.admin.Read(f.ctx, f.s, secretFile, edit)
	ok(t, err)
	if string(b) != localText {
		t.Fatal("lost live change")
	}
}

// Saved file is edited, merged, then edited again without re-downloading.
func TestRepeatedEdit(t *testing.T) {
	t.Parallel()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write(originText, ""))
	ok(t, err)
	f.exportCopy(d)
	f.remoteEdit(remoteText)
	e := f.observed()
	p, err := d.Compare(f.ctx, f.s, e, savedPath, strings.NewReader(localText))
	ok(t, err)
	if p.Decision != "merge" {
		t.Fatal("first proposal", p.Decision)
	}
	_, _, err = d.UploadCopy(f.ctx, f.s, e, savedPath, strings.NewReader(localText), p.Review)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.restart(d)
	current := string(f.read(d, secretFile))
	if current != "10:00\nPark\n" {
		t.Fatal("first merge", current)
	}
	nextEdit := f.observed()
	_, _, err = d.UploadCopy(f.ctx, f.s, nextEdit, savedPath, strings.NewReader(localText), next.ID{})
	want(t, err, next.ErrConflict)
	for i, local := range []string{"11:00\nStation\n", originText} {
		result, err := d.Compare(f.ctx, f.s, nextEdit, savedPath, strings.NewReader(local))
		ok(t, err)
		if result.Decision != "merge" || string(result.Text) != []string{"11:00\nPark\n", remoteText}[i] || len(result.Inputs) != 3 || result.Inputs[2] != localText {
			t.Fatal("lost prior local input or remote change", result.Decision, string(result.Text))
		}
	}
}

// A historical receipt cannot implicitly resurrect an expired shared file.
func TestReuseAfterUndoExpiry(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, tracked, err := f.admin.UploadCopy(f.ctx, f.s, next.Edit{Name: secretFile}, savedPath, strings.NewReader(originText), next.ID{})
	ok(t, err)
	if !tracked {
		t.Fatal("origin not recorded")
	}
	e := observed(f)
	e.Delete = true
	e.Recycle = true
	_, err = f.admin.Share(f.ctx, f.s, []next.Edit{e})
	ok(t, err)
	for range 10 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	f.prune(16)
	f.restart(f.admin)
	st := f.status(f.admin)
	if len(st.Files) != 0 {
		t.Fatal("still retained")
	}
	e = next.Edit{Anchor: st.Anchor, Name: secretFile}
	p, err := f.admin.Compare(f.ctx, f.s, e, savedPath, strings.NewReader(localText))
	ok(t, err)
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, savedPath, strings.NewReader(localText), next.ID{})
	want(t, err, next.ErrConflict)
	if p.Decision != "recreate" {
		t.Fatal("missing recreation confirmation")
	}
	e.Resolve = true
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, savedPath, strings.NewReader(localText), next.ID{})
	ok(t, err)
	if string(f.read(f.admin, secretFile)) != localText {
		t.Fatal("explicit recreation failed")
	}
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, savedPath, strings.NewReader(remoteText), next.ID{})
	want(t, err, next.ErrConflict)
}

// Check all slots before eviction and confirm oldest-first replacement.
func TestSavedCopies64(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var batch []next.Edit
	for i := range 64 {
		batch = append(batch, next.Edit{Name: fmt.Sprintf("note-%d.txt", i), Data: []byte(originText)})
	}
	_, err := f.admin.Share(f.ctx, f.s, batch)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	st := f.status(f.admin)
	for _, x := range st.Files {
		tracked, err := f.admin.Export(f.ctx, f.s, x.Name, next.ID{}, "/downloads/"+x.Name, func(write func(io.Writer) error) error { return write(io.Discard) })
		ok(t, err)
		if !tracked {
			t.Fatal("tracking failed")
		}
	}
	f.restart(f.admin)
	for _, x := range st.Files {
		p, err := f.admin.Compare(f.ctx, f.s, next.Edit{Anchor: st.Anchor, Name: x.Name, Expected: x.Token}, "/downloads/"+x.Name, strings.NewReader(localText))
		ok(t, err)
		if p.Decision != "current" {
			t.Fatal("lost association before reaching limit", x.Name)
		}
	}
	x := st.Files[0]
	tracked, err := f.admin.Export(f.ctx, f.s, x.Name, next.ID{}, "/extra", func(write func(io.Writer) error) error { return write(io.Discard) })
	ok(t, err)
	if !tracked {
		t.Fatal("new receipt not stored")
	}
	f.restart(f.admin)
	for i, file := range st.Files {
		name, err := f.admin.CopyTarget(f.s, "/downloads/"+file.Name)
		ok(t, err)
		if i == 0 && name != "" || i != 0 && name != file.Name {
			t.Fatal("eviction order", i, name)
		}
	}
	other, err := f.admin.NewScope(f.ctx)
	ok(t, err)
	target, err := f.admin.CopyTarget(other, "/extra")
	ok(t, err)
	if target != "" {
		t.Fatal("alias leaked across environments")
	}
}

func TestAmbiguousPositions(t *testing.T) {
	const old = "1\n0\n0\n0\n"
	const local = "1\n0\n1\n0\n"
	const remote = "0\n0\n0\n1\n"
	t.Parallel()

	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write(old, ""))
	ok(t, err)
	_, err = d.Export(f.ctx, f.s, secretFile, next.ID{}, savedPath, func(w func(io.Writer) error) error { return w(io.Discard) })
	ok(t, err)
	e := f.observed()
	branch, err := d.Stage(f.ctx, f.s, write(local, e.Expected))
	ok(t, err)
	_, err = f.admin.Share(f.ctx, f.s, write(remote, e.Expected))
	ok(t, err)
	p, err := d.Compare(f.ctx, f.s, f.observed(), savedPath, strings.NewReader(local))
	ok(t, err)
	if p.Decision != "separate" || len(p.Inputs) != 3 || p.Inputs[2] != old || p.Review != (next.ID{}) || len(p.Text) != 0 {
		t.Fatalf("changed proposal %s %q", p.Decision, p.Text)
	}
	if string(f.read(f.admin, secretFile)) != remote {
		t.Fatal("preview unexpectedly changed shared data")
	}
	ok(t, d.Send(f.ctx, branch))
	x, err := f.admin.PreviewSiblings(f.ctx, f.s, f.observed())
	ok(t, err)
	if x.Decision != "separate" || len(x.Inputs) != 3 || x.Inputs[2] != old || x.Review != (next.ID{}) || len(x.Text) != 0 {
		t.Fatalf("changed sibling proposal: %s %q", x.Decision, x.Text)
	}
	if len(f.status(f.admin).Files[0].Versions) != 2 {
		t.Fatal("preview replaced originals")
	}
}
