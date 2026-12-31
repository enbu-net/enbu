package store_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
	"github.com/enbu-net/miniocir"
	"github.com/enbu-net/miniocir/ghcr"
	"github.com/minio/minio-go/v7"
	"oras.land/oras-go/v2/registry/remote/auth"
)

func TestVerifyOCICopy(t *testing.T) {
	t.Parallel()
	reg := ghcr.New()
	reg.AddUser("owner")
	token, err := reg.AddToken("owner", ghcr.ReadPackages, ghcr.WritePackages)
	good(t, err)
	server := miniocir.RunT(t, miniocir.WithProvider(reg), miniocir.WithTLS())
	cred := auth.StaticCredential("ghcr.io", auth.Credential{Username: "owner", Password: token})
	a, err := store.NewOCI("ghcr.io/owner/src", cred, server.Transport(), nil)
	good(t, err)
	b, err := store.NewOCI("ghcr.io/owner/dst", cred, server.Transport(), nil)
	good(t, err)
	verifyPair(t, a, b)
}

func TestVerifyS3Copy(t *testing.T) {
	t.Parallel()
	client := testS3Client(t)
	const bucket = "copy-test"
	good(t, client.MakeBucket(t.Context(), bucket, minio.MakeBucketOptions{}))
	a, err := store.NewS3(client, bucket, "first")
	good(t, err)
	b, err := store.NewS3(client, bucket, "second")
	good(t, err)
	verifyPair(t, a, b)
}

func verifyPair(t *testing.T, a, b next.Remote) {
	t.Helper()
	ctx := t.Context()
	for _, r := range []next.Remote{a, b} {
		for _, name := range []string{"r-00000000000000000000", "a-entry", "s-snapshot", "b-sample", "e-change"} {
			good(t, r.Create(ctx, name, []byte("value-"+name)))
		}
	}
	for _, r := range []next.Remote{a, b} {
		names, err := r.List(ctx, "b-sample")
		good(t, err)
		if len(names) != 1 || names[0] != "b-sample" {
			t.Fatal("missing chunk prefix", names)
		}
		names, err = r.List(ctx, "b-empty")
		good(t, err)
		if len(names) > 0 {
			t.Fatal("other streams in empty prefix", names)
		}
	}
	good(t, store.VerifyCopy(ctx, a, b))
	good(t, a.Create(ctx, "e-new", []byte("update")))
	if e := store.VerifyCopy(ctx, a, b); !errors.Is(e, next.ErrConflict) {
		t.Fatalf("copied inbox mismatch %v", e)
	}
	good(t, b.Create(ctx, "e-new", []byte("update")))
	good(t, b.Create(ctx, "b-other", []byte("additional")))
	if e := store.VerifyCopy(ctx, a, b); !errors.Is(e, next.ErrConflict) {
		t.Fatalf("copied data mismatch %v", e)
	}
}
