package store_test

import (
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next/store"
	"github.com/minio/minio-go/v7"
)

func TestS3ForeignNamesDoNotHideInbox(t *testing.T) {
	t.Parallel()
	client := testS3Client(t)
	ctx := t.Context()
	const bucket = "foreign-names"
	good(t, client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}))
	r, err := store.NewS3(client, bucket, "team")
	good(t, err)
	good(t, r.Create(ctx, "e-one", []byte("x")))
	for _, name := range []string{"e-UPPER", "e-dir/nested", "e-" + strings.Repeat("a", 200)} {
		_, err = client.PutObject(ctx, bucket, "team/enbu-next-5/"+name, strings.NewReader("x"), 1, minio.PutObjectOptions{})
		good(t, err)
	}
	names, err := r.List(ctx, "e-")
	good(t, err)
	if len(names) != 1 || names[0] != "e-one" {
		t.Fatal("unexpected listing", names)
	}
}
