package next_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type partialExport struct {
	*team
	reader *next.Client
	remote *interruptGet
	dir    string
	disk   *store.Disk
	id     next.ID
	data   []byte
}

func interruptedExport(t *testing.T) *partialExport {
	t.Helper()
	f := setup(t)
	folder := t.TempDir()
	disk, err := store.OpenDisk(folder)
	ok(t, err)
	t.Cleanup(func() { ok(t, disk.Close()) })
	remote := &interruptGet{Memory: f.repo}
	reader, err := next.OpenAt(f.ctx, remote, disk, keys(t), f.admin.Pin())
	ok(t, err)
	req, err := reader.Request(f.ctx, f.s)
	ok(t, err)
	ok(t, f.admin.Admit(f.ctx, f.s, req, reader.Device(), next.Reader))
	data := bytes.Repeat([]byte{0, 13, 255}, next.ChunkSize/3+53)
	id, err := f.admin.Upload(f.ctx, f.s, next.Edit{Name: secretFile}, bytes.NewReader(data))
	ok(t, err)
	p := &partialExport{team: f, reader: reader, remote: remote, disk: disk, id: id, data: data, dir: folder}
	remote.stop = 2
	var result bytes.Buffer
	want(t, p.save(&result), io.ErrUnexpectedEOF)
	if result.Len() != next.ChunkSize {
		t.Fatal(result.Len())
	}
	remote.count, remote.stop = 0, 0
	return p
}

func (p *partialExport) save(w io.Writer) error {
	_, err := p.reader.Export(p.ctx, p.s, secretFile, p.id, "test", func(write func(io.Writer) error) error { return write(w) })
	return err
}

func (p *partialExport) checkCleared(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(p.dir, "download")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial cache remains", err)
	}
}

func TestDownloadRejectsDamagedResume(t *testing.T) {
	t.Parallel()
	p := interruptedExport(t)
	names, err := p.repo.List(p.ctx, "b-")
	ok(t, err)
	slices.Sort(names)
	if len(names) != 2 {
		t.Fatal(len(names))
	}
	first, err := p.disk.ReadDownload(names[0])
	ok(t, err)
	first[len(first)-1] ^= 1
	ok(t, p.disk.SaveDownload(names[0], first))
	var result bytes.Buffer
	want(t, p.save(&result), next.ErrInvalid)
	if result.Len() != 0 {
		t.Fatal("exposed a damaged cached part")
	}
	p.checkCleared(t)
	ok(t, p.save(&result))
	if p.remote.count != 2 || !bytes.Equal(result.Bytes(), p.data) {
		t.Fatal("failed to redownload clean copy")
	}
}

func TestResumeRequiresCurrentAccess(t *testing.T) {
	t.Parallel()
	p := interruptedExport(t)
	ok(t, p.admin.SetRole(p.ctx, p.s, p.reader.Device(), next.Reader, ""))
	var result bytes.Buffer
	want(t, p.save(&result), next.ErrDenied)
	if result.Len() != 0 || p.remote.count != 0 {
		t.Fatal("retrieved data after revocation")
	}
	ok(t, p.reader.DiscardDownload())
	p.checkCleared(t)
}
