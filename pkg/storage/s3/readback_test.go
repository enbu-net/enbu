package s3

import (
	"bytes"
	"errors"
	"fmt"
	"io"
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

type requestCounts struct{ put, head, get atomic.Int64 }

func readbackFixture(tb testing.TB, expected, body []byte, exists bool) (s3, *requestCounts) {
	tb.Helper()
	counts := &requestCounts{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Last-Modified", time.Unix(0, 0).UTC().Format(http.TimeFormat))
		w.Header().Set("ETag", `"0123456789abcdef0123456789abcdef"`)
		switch r.Method {
		case http.MethodPut:
			counts.put.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			if exists {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = io.WriteString(w, "<Error><Code>PreconditionFailed</Code></Error>")
			} else {
				w.WriteHeader(http.StatusOK)
			}
		case http.MethodHead:
			counts.head.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(expected)))
		case http.MethodGet:
			counts.get.Add(1)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			if r.Header.Get("Range") != "" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(body)-1, len(body)))
				w.WriteHeader(http.StatusPartialContent)
			}
			_, _ = w.Write(body)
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
	return s3{client: client, bucket: "enbu-test", prefix: "workspace"}, counts
}

func TestReadBackUsesOneGetAndRejectsShortOrDifferentObjects(t *testing.T) {
	t.Parallel()
	data := make([]byte, (128<<10)+1)
	data[0] = 1
	for _, tc := range []struct {
		name string
		body []byte
		want error
	}{
		{"equal", data, nil},
		{"short-zero-tail", data[:len(data)-1], storage.ErrCorrupt},
		{"wrong-tail", append(bytes.Clone(data[:len(data)-1]), 2), storage.ErrCorrupt},
		{"longer", append(bytes.Clone(data), 1), storage.ErrCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, counts := readbackFixture(t, data, tc.body, true)
			o := storage.Object{Kind: storage.ArtifactControl, Rev: storage.Sum(data), Head: data}
			err := store.Publish(t.Context(), o)
			if !errors.Is(err, tc.want) {
				t.Fatalf("publish: %v; want %v", err, tc.want)
			}
			if counts.put.Load() != 1 || counts.head.Load() != 0 || counts.get.Load() != 1 {
				t.Fatalf("requests: PUT %d HEAD %d GET %d", counts.put.Load(), counts.head.Load(), counts.get.Load())
			}
		})
	}
}

func TestWinningPublicationAlsoReadsBackExactlyOnce(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{3}, 96<<10)
	for _, changed := range []bool{false, true} {
		copyBody := bytes.Clone(data)
		if changed {
			copyBody[len(copyBody)-1] = 4
		}
		store, counts := readbackFixture(t, data, copyBody, false)
		o := storage.Object{Kind: storage.ArtifactControl, Rev: storage.Sum(data), Head: data}
		err := store.Publish(t.Context(), o)
		if changed && !errors.Is(err, storage.ErrCorrupt) || !changed && err != nil {
			t.Fatalf("changed %v: %v", changed, err)
		}
		if counts.put.Load() != 1 || counts.head.Load() != 0 || counts.get.Load() != 1 {
			t.Fatalf("requests: PUT %d HEAD %d GET %d", counts.put.Load(), counts.head.Load(), counts.get.Load())
		}
	}
}

func BenchmarkReadBackExistingObject(b *testing.B) {
	data := bytes.Repeat([]byte{9}, 640<<10)
	store, _ := readbackFixture(b, data, data, true)
	o := storage.Object{Kind: storage.ArtifactControl, Rev: storage.Sum(data), Head: data}
	b.ReportAllocs()
	for b.Loop() {
		if err := store.Publish(b.Context(), o); err != nil {
			b.Fatal(err)
		}
	}
}
