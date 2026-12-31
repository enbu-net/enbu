package main

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/storage/s3"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var errAWS = errors.New("AWS credentials incomplete")
var errConnection = errors.New("storage read or listing unavailable")

// errEndpoint stops before this computer's own AWS profile, environment or
// IAM credentials reach a server that the address (often an invite) chose.
var errEndpoint = errors.New("confirm sending system credentials to a custom endpoint")

func awsClient(o *operation, p *place) (*minio.Client, error) {
	region := cmp.Or(o.Region, p.Region)
	if o.User == "" && o.Token == "" && o.SessionToken == "" {
		if p.Endpoint != "" && !o.SystemCredentials {
			return nil, errEndpoint
		}
		return s3.NewClient(p.Endpoint, region, p.PathStyle)
	}
	if o.User == "" || o.Token == "" {
		return nil, errAWS
	}
	host, secure := amazonHost, true
	if p.Endpoint != "" {
		scheme, rest, _ := strings.Cut(p.Endpoint, "://")
		host, secure = rest, scheme == schemeHTTPS
	}
	lookup := minio.BucketLookupAuto
	if p.PathStyle {
		lookup = minio.BucketLookupPath
	}
	return minio.New(host, &minio.Options{
		Secure: secure, Region: region, BucketLookup: lookup, Creds: credentials.NewStaticV4(o.User, o.Token, o.SessionToken),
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
