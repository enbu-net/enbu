package next_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type failedSource struct{}

func (failedSource) Read(b []byte) (int, error) {
	copy(b, "partial")
	return min(7, len(b)), io.ErrUnexpectedEOF
}

func TestShortStreamIsNotEOF(t *testing.T) {
	t.Parallel()
	f := setup(t)
	e := next.Edit{Name: "source"}
	_, err := f.admin.Upload(f.ctx, f.s, e, failedSource{})
	want(t, err, io.ErrUnexpectedEOF)
	if len(f.status(f.admin).Files) != 0 {
		t.Fatal("truncated file was published")
	}
	p, exists := f.admin.Progress()
	if !exists || p.Confirmed != 0 {
		t.Fatal("missing resume intent")
	}
	ok(t, f.admin.Cut(f.ctx, f.s))
	_, err = f.admin.Upload(f.ctx, f.s, e, strings.NewReader("new bytes"))
	want(t, err, next.ErrLate)
	want(t, f.admin.CancelUpload(p), next.ErrConflict)
	current, _ := f.admin.Progress()
	ok(t, f.admin.CancelUpload(current))
	_, err = f.admin.Upload(f.ctx, f.s, e, strings.NewReader("new bytes"))
	ok(t, err)
	if string(f.read(f.admin, e.Name)) != "new bytes" {
		t.Fatal("wrong replacement")
	}
}

func TestEmergencyRemovalCannotCertifyMissingContents(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Writer)
	_, err := f.admin.Share(f.ctx, f.s, write("confirmed", ""))
	ok(t, err)
	old := f.status(f.admin)
	ok(t, f.admin.Cut(f.ctx, f.s))
	e := next.Edit{Name: secretFile, Expected: f.status(b).Files[0].Token}
	_, err = b.Upload(f.ctx, f.s, e, strings.NewReader("interrupted"))
	ok(t, err)
	names, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if len(names) != 1 {
		t.Fatal(names)
	}
	ok(t, f.repo.Remove(names[0]))
	// An outage is not proof that the content is gone.
	down, err := next.Open(f.ctx, &offline{Memory: f.repo, prefix: "b-"}, f.admin.local, f.admin.keys, next.ID{})
	ok(t, err)
	want(t, down.SetRole(f.ctx, f.s, b.Device(), next.Writer, ""), next.ErrIncomplete)
	want(t, f.admin.EmergencyRemove(f.ctx, f.s, old.Anchor, b.Device(), next.Writer), next.ErrConflict)
	current := f.status(f.admin)
	ok(t, f.admin.EmergencyRemove(f.ctx, f.s, current.Anchor, b.Device(), next.Writer))
	f.prune(20)
	if string(f.read(f.admin, secretFile)) != "confirmed" {
		t.Fatal("lost last complete version")
	}
	_, err = b.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
	if p := b.Pending(); len(p) != 1 || !p[0].Review {
		t.Fatal("draft acknowledged without proof")
	}
}

func TestRekeyRestartRetainsAlreadyUploadedParts(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Reader)
	data := bytes.Repeat([]byte{0xea, 0, 0xff}, 3000000)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
	ok(t, err)
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	r := &interrupted{Memory: f.repo}
	reopen := func() *next.Client {
		t.Helper()
		c, err := next.Open(f.ctx, r, f.admin.local, f.admin.keys, f.admin.Genesis())
		ok(t, err)
		return c
	}
	want(t, reopen().Rekey(f.ctx, f.s, 1), errOffline)
	f.admin.Client = reopen()
	ok(t, f.admin.Rekey(f.ctx, f.s, 1))
	f.prune(2)
	names, err := f.repo.List(f.ctx, "b-")
	ok(t, err)
	if r.parts != 3 || len(names) != 3 || !bytes.Equal(f.read(f.admin, secretFile), data) {
		t.Fatalf("rewrite duplicated parts or changed bytes, %d puts, %d parts", r.parts, len(names))
	}
}

type measured struct {
	*store.Memory
	access   int
	bodies   int
	controls int
}

func (r *measured) Get(ctx context.Context, name string) ([]byte, error) {
	switch {
	case strings.HasPrefix(name, "r-"):
		r.controls++
	case strings.HasPrefix(name, "a-"):
		r.access++
	case strings.HasPrefix(name, "b-"):
		r.bodies++
	}
	return r.Memory.Get(ctx, name)
}

func TestCachedMembershipStillRequiresCurrentAccess(t *testing.T) {
	t.Parallel()
	f := setup(t)
	b := f.newDevice()
	f.join(b, f.s, next.Reader)
	r := &measured{Memory: f.repo}
	open := func() {
		t.Helper()
		c, err := next.Open(f.ctx, r, b.local, b.keys, next.ID{})
		ok(t, err)
		b.Client = c
	}
	open()
	_ = f.status(b)
	open()
	_ = f.status(b)
	if r.access != 1 {
		t.Fatal("re-downloaded unchanged roster")
	}
	names, err := b.local.List(f.ctx, "cache-")
	ok(t, err)
	if len(names) != 1 {
		t.Fatal("unexpected cache")
	}
	ok(t, b.local.Write(names[0], []byte("damaged")))
	open()
	_ = f.status(b)
	if r.access != 2 {
		t.Fatal("damaged cache was trusted")
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, b.Device(), next.Reader, ""))
	_, err = b.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
}

func TestMembershipCannotChangeUnderFileConfirmation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	first := f.status(f.admin)
	b := f.newDevice()
	f.join(b, f.s, next.Reader)
	_, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: "private", Anchor: first.Anchor}, strings.NewReader("restricted"))
	want(t, err, next.ErrLate)
	if _, started := f.admin.Progress(); started || len(f.status(b).Files) != 0 {
		t.Fatal("shared with an unapproved audience")
	}
}
