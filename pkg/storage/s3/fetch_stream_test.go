package s3

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func fetchFixture(tb testing.TB, data []byte, chunked bool, delay time.Duration) (s3, *atomic.Int64, *atomic.Int64) {
	tb.Helper()
	var heads, gets atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if delay > 0 {
			time.Sleep(delay)
		}
		w.Header().Set("Last-Modified", time.Unix(0, 0).UTC().Format(http.TimeFormat))
		w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
		switch r.Method {
		case http.MethodHead:
			heads.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		case http.MethodGet:
			gets.Add(1)
			if chunked {
				w.(http.Flusher).Flush()
			} else {
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			}
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(data)-1, len(data)))
				w.WriteHeader(http.StatusPartialContent)
			}
			_, _ = w.Write(data)
		default:
			tb.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	tb.Cleanup(server.Close)
	client, err := minio.New(server.Listener.Addr().String(), &minio.Options{Region: "us-east-1", Creds: credentials.NewStaticV4("test", "test", ""), BucketLookup: minio.BucketLookupPath})
	if err != nil {
		tb.Fatal(err)
	}
	return s3{client: client, bucket: "enbu-test", prefix: "workspace"}, &heads, &gets
}

func TestFetchHeadUsesOneGetAndVerifiesStream(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{9}, 64<<10)
	for _, tc := range []struct {
		name    string
		body    []byte
		chunked bool
		want    error
	}{
		{"sized", data, false, nil}, {"chunked", data, true, nil},
		{"wrong", append(bytes.Clone(data[:len(data)-1]), 8), false, storage.ErrCorrupt},
		{"short", data[:len(data)-1], true, storage.ErrCorrupt},
		{"empty", nil, false, storage.ErrCorrupt},
		{"oversize", bytes.Repeat([]byte{9}, int(storage.ArtifactControl.HeadLimit())+1), false, storage.ErrTooLarge},
		{"oversize-chunked", bytes.Repeat([]byte{9}, int(storage.ArtifactControl.HeadLimit())+1), true, storage.ErrTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, heads, gets := fetchFixture(t, tc.body, tc.chunked, 0)
			got, err := store.FetchHead(t.Context(), storage.ArtifactControl, storage.Sum(data))
			if !errors.Is(err, tc.want) || err == nil && !bytes.Equal(got, data) || err != nil && got != nil {
				t.Fatalf("got size %d, err %v, want %v", len(got), err, tc.want)
			}
			if heads.Load() != 0 || gets.Load() != 1 {
				t.Fatalf("HEAD %d GET %d", heads.Load(), gets.Load())
			}
		})
	}
}

func BenchmarkFetchHeadSingleGet(b *testing.B) { benchmarkFetchHead(b, 0) }

func BenchmarkFetchHeadSingleGetLatency(b *testing.B) { benchmarkFetchHead(b, 20*time.Millisecond) }

func benchmarkFetchHead(b *testing.B, delay time.Duration) {
	b.Helper()
	data := bytes.Repeat([]byte{9}, 640<<10)
	store, _, _ := fetchFixture(b, data, false, delay)
	rev := storage.Sum(data)
	b.ReportAllocs()
	for b.Loop() {
		got, err := store.FetchHead(b.Context(), storage.ArtifactControl, rev)
		if err != nil || !bytes.Equal(got, data) {
			b.Fatal(err)
		}
	}
}
