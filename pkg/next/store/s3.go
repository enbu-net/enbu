package store

import (
	"bytes"
	"context"
	"errors"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/minio/minio-go/v7"
)

const listLimit = 1 << 17

type S3 struct {
	client *minio.Client
	bucket string
	prefix string
}

// NewS3 requires a dedicated prefix and conditional single-part PUT.
// Keep unrelated objects outside this namespace.
func NewS3(client *minio.Client, bucket, prefix string) (*S3, error) {
	prefix = strings.Trim(prefix, "/")
	if client == nil || bucket == "" || prefix == "" || strings.Contains(prefix, "..") {
		return nil, next.ErrInvalid
	}
	return &S3{client: client, bucket: bucket, prefix: prefix + "/enbu-next-5/"}, nil
}

func validKey(k string) bool {
	if len(k) == 0 || len(k) > 128 {
		return false
	}
	for _, r := range k {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

func (s *S3) Get(ctx context.Context, k string) ([]byte, error) {
	if !validKey(k) {
		return nil, next.ErrInvalid
	}
	core := minio.Core{Client: s.client}
	body, _, _, err := core.GetObject(ctx, s.bucket, s.prefix+k, minio.GetObjectOptions{})
	if err != nil {
		var resp minio.ErrorResponse
		if errors.As(err, &resp) && resp.Code == "NoSuchKey" {
			return nil, next.ErrAbsent
		}
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return bounded(body, next.MaxObject)
}
func (s *S3) Create(ctx context.Context, k string, b []byte) error {
	if !validKey(k) || len(b) > next.MaxObject {
		return next.ErrInvalid
	}
	opts := minio.PutObjectOptions{ContentType: "application/octet-stream", DisableMultipart: true}
	opts.SetMatchETagExcept("*")
	_, err := s.client.PutObject(ctx, s.bucket, s.prefix+k, bytes.NewReader(b), int64(len(b)), opts)
	var resp minio.ErrorResponse
	if errors.As(err, &resp) && (resp.StatusCode == 507 || resp.Code == "QuotaExceeded" || resp.Code == "XMinioStorageFull" || resp.Code == "XMinioBucketQuotaExceeded") {
		return errors.Join(next.ErrFull, err)
	}
	if !errors.As(err, &resp) || resp.Code != "PreconditionFailed" && resp.Code != "ConditionalRequestConflict" {
		return err
	}
	old, err := s.Get(ctx, k)
	if err != nil {
		return err
	}
	if !bytes.Equal(old, b) {
		return next.ErrFork
	}
	return nil
}
func (s *S3) List(ctx context.Context, prefix string) ([]string, error) {
	if !validKey(prefix) {
		return nil, next.ErrInvalid
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var keys []string
	for obj := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.prefix + prefix, Recursive: true}) {
		if obj.Err != nil {
			return nil, obj.Err
		}
		k := strings.TrimPrefix(obj.Key, s.prefix)
		if !strings.HasPrefix(obj.Key, s.prefix+prefix) {
			return nil, next.ErrInvalid
		}
		// enbu never creates such a name. One must not hide the others.
		if !validKey(k) {
			continue
		}
		if len(keys) >= listLimit {
			return nil, next.ErrLimit
		}
		keys = append(keys, k)
	}
	return keys, ctx.Err()
}
func (s *S3) Delete(ctx context.Context, k string) error {
	if !validKey(k) || strings.HasPrefix(k, controlPrefix) {
		return next.ErrDenied
	}
	return s.client.RemoveObject(ctx, s.bucket, s.prefix+k, minio.RemoveObjectOptions{})
}

// A partial or ambiguous response leaves the whole batch retryable.
// This interface is only for discarding unpublished stream parts.
func (s *S3) DeleteParts(ctx context.Context, names []string) error {
	if len(names) == 0 || len(names) > 512 {
		return next.ErrLimit
	}
	for _, key := range names {
		if !validKey(key) || !strings.HasPrefix(key, "b-") {
			return next.ErrDenied
		}
	}
	return s.DeleteRetired(ctx, names)
}

func (s *S3) DeleteRetired(ctx context.Context, names []string) error {
	if len(names) == 0 || len(names) > 512 {
		return next.ErrLimit
	}
	in := make(chan minio.ObjectInfo, len(names))
	for _, key := range names {
		if !validKey(key) || strings.HasPrefix(key, controlPrefix) {
			return next.ErrDenied
		}
		in <- minio.ObjectInfo{Key: s.prefix + key}
	}
	close(in)
	var err error
	for failure := range s.client.RemoveObjects(ctx, s.bucket, in, minio.RemoveObjectsOptions{}) {
		if failure.Err != nil && err == nil {
			err = failure.Err
		}
	}
	return errors.Join(err, ctx.Err())
}
