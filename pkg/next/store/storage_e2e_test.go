//go:build storagee2e

package store_test

import (
	"context"
	"os"
	"testing"
	"uuid"

	"github.com/enbu-net/enbu/pkg/next/store"
	"github.com/enbu-net/enbu/pkg/storage/s3"
	"github.com/minio/minio-go/v7"
)

// The independent storage contract creates its test bucket first.
// Only write to a fresh prefix in the loopback Docker fixture.
func TestNextRustFS(t *testing.T) {
	t.Parallel()
	endpoint := os.Getenv("ENBU_TEST_S3_ENDPOINT")
	if endpoint != "http://localhost:9002" {
		t.Skip("requires the storage test fixture")
	}
	client, err := s3.NewClient(endpoint, "", true)
	good(t, err)
	bucket := os.Getenv("ENBU_TEST_S3_BUCKET")
	prefix := "next-contract/" + uuid.NewV4().String()
	r, err := store.NewS3(client, bucket, prefix)
	good(t, err)
	t.Cleanup(func() {
		ctx := context.Background()
		for entry := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: prefix + "/", Recursive: true}) {
			if entry.Err != nil {
				t.Error(entry.Err)
				return
			}
			if err := client.RemoveObject(ctx, bucket, entry.Key, minio.RemoveObjectOptions{}); err != nil {
				t.Error(err)
			}
		}
	})
	roundTrip(t, r)
}
