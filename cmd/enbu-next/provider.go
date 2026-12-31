package main

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/storage/s3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var errAWS = errors.New("AWS credentials incomplete")
var errConnection = errors.New("storage read or listing unavailable")

func awsClient(o *operation) (*minio.Client, error) {
	if o.User == "" && o.Token == "" && o.SessionToken == "" {
		return s3.NewClient("", o.Region, false)
	}
	if o.User == "" || o.Token == "" {
		return nil, errAWS
	}
	return minio.New("s3.amazonaws.com", &minio.Options{
		Secure: true, Region: o.Region, Creds: credentials.NewStaticV4(o.User, o.Token, o.SessionToken),
	})
}

func checkStorage(ctx context.Context, o *operation, r *response) error {
	remote, err := backend(o)
	if err != nil {
		return err
	}
	return probe(ctx, remote, r)
}
func probe(ctx context.Context, remote next.Remote, r *response) error {
	if _, err := remote.Get(ctx, "r-00000000000000000000"); err != nil {
		if errors.Is(err, next.ErrAbsent) {
			return next.ErrMissing
		}
		return errors.Join(errConnection, err)
	}
	if _, err := remote.List(ctx, "e-00000000000000000000000000000000"); err != nil {
		return errors.Join(errConnection, err)
	}
	r.Message = "保存先の読み取りと一覧の取得ができました。書き込み・削除の権限は保存先の管理者に確認してください。"
	return nil
}
