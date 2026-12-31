package store_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/miniocir"
	"github.com/enbu-net/miniocir/ghcr"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/yashikota/minis3"
	"oras.land/oras-go/v2/registry/remote/auth"
)

func good(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestGHCR(t *testing.T) {
	t.Parallel()
	reg := ghcr.New()
	reg.AddUser("owner")
	token, err := reg.AddToken("owner", ghcr.ReadPackages, ghcr.WritePackages, ghcr.DeletePackages)
	good(t, err)
	server := miniocir.RunT(t, miniocir.WithProvider(reg), miniocir.WithTLS())
	credential := auth.StaticCredential("ghcr.io", auth.Credential{Username: "owner", Password: token})
	repo, err := store.NewOCI("ghcr.io/owner/work", credential, server.Transport(), func() (string, error) { return token, nil })
	good(t, err)
	roundTrip(t, repo)
	marker, err := repo.Get(t.Context(), "e-format")
	good(t, err)
	if string(marker) != "enbu.next.inbox.5" {
		t.Fatal("incorrect inbox format")
	}
}

// minis3 v1.1.0 installs a process-wide handler. Keep independent
// fixture lifetimes disjoint even when tests run in parallel.
var fixtureLock sync.Mutex

func testS3Client(t *testing.T) *minio.Client {
	t.Helper()
	fixtureLock.Lock()
	t.Cleanup(fixtureLock.Unlock)
	s, err := minis3.Run()
	good(t, err)
	t.Cleanup(func() { _ = s.Close() })
	client, err := minio.New(s.Addr(), &minio.Options{
		Region: "us-east-1", BucketLookup: minio.BucketLookupPath,
		Creds: credentials.NewStaticV4("test", "test", ""), Transport: &http.Transport{ResponseHeaderTimeout: 10 * time.Second},
	})
	good(t, err)
	return client
}

func TestS3(t *testing.T) {
	t.Parallel()
	client := testS3Client(t)
	good(t, client.MakeBucket(t.Context(), "enbu-test", minio.MakeBucketOptions{}))
	r, err := store.NewS3(client, "enbu-test", "myteam")
	good(t, err)
	roundTrip(t, r)
	_, err = client.StatObject(t.Context(), "enbu-test", "myteam/enbu-next-5/r-00000000000000000000", minio.StatObjectOptions{})
	good(t, err)
}

func newTestKeys(t *testing.T) next.Keys {
	t.Helper()
	pair, err := age.GenerateKeyPair()
	good(t, err)
	seed := make([]byte, 32)
	rand.Read(seed)
	signer, err := signing.NewSoftwareSigner(seed)
	good(t, err)
	t.Cleanup(func() { _ = signer.Close() })
	return next.Keys{Identity: pair.Identity, Signer: signer, Recipient: pair.PublicKey}
}

func roundTrip(t *testing.T, r next.Remote) {
	t.Helper()
	k := newTestKeys(t)
	ctx := t.Context()
	dir := t.TempDir()
	disk, err := store.OpenDisk(dir)
	good(t, err)
	c, err := next.Init(ctx, r, disk, k)
	good(t, err)
	if err := r.Create(ctx, "r-00000000000000000000", []byte("different")); !errors.Is(err, next.ErrFork) {
		t.Fatalf("conflicting slot accepted: %v", err)
	}
	scope := c.Info().Scopes[0]
	data := bytes.Repeat([]byte("example"), 11000)
	_, err = c.Share(ctx, scope, []next.Edit{{Name: "sample", Data: data}})
	good(t, err)
	good(t, c.Cut(ctx, scope))
	_, more, err := c.Prune(ctx, 10)
	good(t, err)
	if more {
		t.Fatal("unexpected queue")
	}
	good(t, disk.Close())
	disk, err = store.OpenDisk(dir)
	good(t, err)
	defer func() { _ = disk.Close() }()
	c, err = next.Open(ctx, r, disk, k, next.ID{})
	good(t, err)
	fresh, err := next.OpenAt(ctx, r, store.NewMemory(), k, c.Pin())
	good(t, err)
	actual, err := fresh.Read(ctx, scope, "sample", next.ID{})
	good(t, err)
	if !bytes.Equal(actual, data) {
		t.Fatal("read after prune")
	}
	rotationRoundTrip(t, r, c, scope, data)
}

func rotationRoundTrip(t *testing.T, r next.Remote, c *next.Client, scope next.Scope, data []byte) {
	t.Helper()
	ctx := t.Context()
	d, err := next.OpenAt(ctx, r, store.NewMemory(), newTestKeys(t), c.Pin())
	good(t, err)
	req, err := d.Request(ctx, scope)
	good(t, err)
	good(t, c.Admit(ctx, scope, req, d.Device(), next.Writer))
	good(t, c.SetRole(ctx, scope, d.Device(), next.Writer, next.Reader))
	st, err := d.Sync(ctx, scope)
	good(t, err)
	if st.Members[d.Device()] != next.Reader {
		t.Fatal("stale rights")
	}
	good(t, c.Offboard(ctx, scope, st.Anchor, d.Device(), next.Reader))
	_, err = d.Read(ctx, scope, "sample", next.ID{})
	if !errors.Is(err, next.ErrDenied) {
		t.Fatalf("removed reader access: %v", err)
	}
	st, err = c.Sync(ctx, scope)
	good(t, err)
	if st.Protection.Deferred != 1 {
		t.Fatal("missing rotation")
	}
	good(t, c.StartRekey(ctx, scope, st.Anchor))
	good(t, c.RekeyStep(ctx, scope, 1))
	_, _, err = c.Prune(ctx, 512)
	good(t, err)
	actual, err := c.Read(ctx, scope, "sample", next.ID{})
	good(t, err)
	if !bytes.Equal(actual, data) {
		t.Fatal("lost data after rotation")
	}
}
