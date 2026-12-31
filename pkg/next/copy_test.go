package next_test

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

const savedPath = "/private/saved"
const originText = "09:00\nStation\n"
const localText = "10:00\nStation\n"
const remoteText = "09:00\nPark\n"

func (f *team) exportCopy(d *device) {
	f.t.Helper()
	var saved bytes.Buffer
	tracked, err := d.Export(f.ctx, f.s, secretFile, next.ID{}, savedPath, func(write func(io.Writer) error) error { return write(&saved) })
	ok(f.t, err)
	if !tracked || saved.String() != originText {
		f.t.Fatal("wrong saved version")
	}
	keys, err := d.local.List(f.ctx, "copy-")
	ok(f.t, err)
	if len(keys) != 1 {
		f.t.Fatal("expected one encrypted receipt")
	}
	b, err := d.local.Read(keys[0])
	ok(f.t, err)
	if bytes.Contains(b, []byte("Station")) || bytes.Contains(b, []byte(savedPath)) {
		f.t.Fatal("unprotected receipt")
	}
}

func (f *team) observed() next.Edit {
	status := f.status(f.admin)
	return next.Edit{Anchor: status.Anchor, Name: secretFile, Expected: status.Files[0].Token}
}

func (f *team) remoteEdit(text string) {
	f.t.Helper()
	_, err := f.admin.Share(f.ctx, f.s, write(text, f.observed().Expected))
	ok(f.t, err)
	ok(f.t, f.admin.Cut(f.ctx, f.s))
}

func TestDSTOfflineCopy(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"restart", "changed-source", "changed-remote", "regrant", "expired", "recreated", "bad-review"} {
		t.Run(stage, func(t *testing.T) { t.Parallel(); exerciseCopy(t, stage) })
	}
}

func exerciseCopy(t *testing.T, stage string) {
	t.Helper()
	f := setup(t)
	d := f.newDevice()
	f.join(d, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write(originText, ""))
	ok(t, err)
	f.exportCopy(d)
	f.restart(d)
	f.remoteEdit(remoteText)
	e := f.observed()
	preview, err := d.Compare(f.ctx, f.s, e, savedPath, strings.NewReader(localText))
	ok(t, err)
	if preview.Decision != "merge" || string(preview.Text) != "10:00\nPark\n" {
		t.Fatalf("preview %+v", preview)
	}
	local := localText
	switch stage {
	case "changed-source":
		local = "12:00\nStation\n"
	case "changed-remote":
		f.remoteEdit("09:00\nRemote\n")
	case "bad-review":
		preview.Review[0] ^= 1
	case "regrant":
		ok(t, f.admin.SetRole(f.ctx, f.s, d.Device(), next.Writer, ""))
		f.join(d, f.s, next.Writer)
	case "expired":
		for range 4 {
			f.remoteEdit(remoteText)
		}
	case "recreated":
		e.Delete = true
		_, err = f.admin.Share(f.ctx, f.s, []next.Edit{e})
		ok(t, err)
		f.remoteEdit(remoteText)
	}
	f.restart(d)
	before := string(f.read(f.admin, secretFile))
	_, _, err = d.UploadCopy(f.ctx, f.s, e, savedPath, strings.NewReader(local), preview.Review)
	if stage == "restart" {
		ok(t, err)
		if !bytes.Equal(f.read(f.admin, secretFile), preview.Text) {
			t.Fatal("accepted different bytes")
		}
		return
	}
	if err == nil || string(f.read(f.admin, secretFile)) != before {
		t.Fatal("stale acceptance")
	}
	if stage == "expired" || stage == "recreated" {
		p, err := d.Compare(f.ctx, f.s, f.observed(), savedPath, strings.NewReader(local))
		ok(t, err)
		if p.Decision != "separate" {
			t.Fatal("speculative ancestry")
		}
	}
}

func TestOfflineAlternatives(t *testing.T) {
	t.Parallel()
	f := setup(t)
	_, tracked, err := f.admin.UploadCopy(f.ctx, f.s, next.Edit{Name: secretFile}, savedPath, strings.NewReader(originText), next.ID{})
	ok(t, err)
	if !tracked {
		t.Fatal("first upload was not tracked")
	}
	f.remoteEdit(remoteText)
	e := f.observed()
	for _, c := range []struct{ path, text, decision string }{
		{savedPath, "09:00\nOffice\n", "separate"}, {savedPath, "\x00binary", "separate"},
		{savedPath, strings.Repeat("a", 1<<20+1), "separate"},
		{savedPath, originText, "unchanged"}, {savedPath, remoteText, "unchanged"},
		{"/different", localText, "unknown"},
	} {
		p, err := f.admin.Compare(f.ctx, f.s, e, c.path, strings.NewReader(c.text))
		ok(t, err)
		if p.Decision != c.decision || len(p.Text) != 0 || p.Review != (next.ID{}) {
			t.Fatalf("got %s want %s", p.Decision, c.decision)
		}
	}
	e.Resolve = true
	_, _, err = f.admin.UploadCopy(f.ctx, f.s, e, savedPath, strings.NewReader(localText), next.ID{})
	want(t, err, next.ErrConflict)
}

func TestAdmissionWhileWorking(t *testing.T) {
	t.Parallel()
	f := setup(t)
	a, b, d := f.newDevice(), f.newDevice(), f.newDevice()
	req, err := b.Request(f.ctx, f.s)
	ok(t, err)
	pending, err := d.Request(f.ctx, f.s)
	ok(t, err)
	f.join(a, f.s, next.Reader)
	_, err = f.admin.Share(f.ctx, f.s, write(originText, ""))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.restart(f.admin)
	ok(t, f.admin.Admit(f.ctx, f.s, req, b.Device(), next.Writer))
	want(t, f.admin.Admit(f.ctx, f.s, req, b.Device(), next.Reader), next.ErrConflict)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Writer, next.Reader))
	want(t, f.admin.Admit(f.ctx, f.s, pending, d.Device(), next.Reader), next.ErrLate)
}

func TestBatchUndo(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var add, del []next.Edit
	for i := range 65 {
		add = append(add, next.Edit{Name: fmt.Sprintf("note-%d", i), Data: []byte("x")})
	}
	_, err := f.admin.Share(f.ctx, f.s, add)
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	for _, x := range f.status(f.admin).Files {
		del = append(del, next.Edit{Name: x.Name, Expected: x.Token, Delete: true, Recycle: true})
	}
	_, err = f.admin.Share(f.ctx, f.s, del)
	ok(t, err)
	st := f.status(f.admin)
	count := 0
	for _, x := range st.Files {
		if x.Restorable {
			count++
		}
	}
	t.Logf("deleted=%d, restorable immediately=%d", len(st.Files), count)
	if len(st.Files) != 65 || count != 65 {
		t.Fatal("retention changed")
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.restart(f.admin)
	st = f.status(f.admin)
	for _, x := range st.Files {
		if !x.Restorable {
			t.Fatal("lost after restart")
		}
	}
	for range 8 {
		ok(t, f.admin.Cut(f.ctx, f.s))
	}
	for _, x := range f.status(f.admin).Files {
		if x.Restorable {
			t.Fatal("retained beyond advertised limit")
		}
	}
}

func TestInviteThroughOrdinaryUpdates(t *testing.T) {
	t.Parallel()
	f := setup(t)
	pin := f.admin.Pin()
	a := f.newDevice()
	f.join(a, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write(originText, ""))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	for _, n := range []int{0, 64} {
		if n != 0 {
			for range 64 {
				ok(t, f.admin.Cut(f.ctx, f.s))
			}
			pin = f.admin.Pin()
			ok(t, f.admin.Cut(f.ctx, f.s))
		}
		open := func(p next.Pin) error {
			c, err := next.OpenAt(f.ctx, f.repo, store.NewMemory(), keys(t), p)
			if err == nil && c.Pin() != f.admin.Pin() {
				t.Fatal("missed verified successor")
			}
			return err
		}
		want(t, open(pin), next.ErrLate)
		ok(t, open(pin.ForAdmission()))
		bad := pin
		bad.Head[0] ^= 1
		if open(bad.ForAdmission()) == nil {
			t.Fatal("wrong invitation hash")
		}
		ok(t, f.admin.SetRole(f.ctx, f.s, a.Device(), next.Writer, next.Reader))
		want(t, open(pin.ForAdmission()), next.ErrLate)
		ok(t, f.admin.SetRole(f.ctx, f.s, a.Device(), next.Reader, next.Writer))
	}
}
