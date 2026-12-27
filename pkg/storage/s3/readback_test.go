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
	return readbackFixtureSized(tb, expected, body, exists, len(body))
}

// A negative length sends a chunked response; a larger explicit length
// models an interrupted response carrying the original object's size.
func readbackFixtureSized(tb testing.TB, expected, body []byte, exists bool, declared int) (s3, *requestCounts) {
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
			if declared >= 0 {
				w.Header().Set("Content-Length", strconv.Itoa(declared))
			} else {
				w.(http.Flusher).Flush()
			}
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
	for _, tc := range []struct {
		name    string
		changed bool
	}{{"unchanged", false}, {"changed", true}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			copyBody := bytes.Clone(data)
			if tc.changed {
				copyBody[len(copyBody)-1] = 4
			}
			store, counts := readbackFixture(t, data, copyBody, false)
			o := storage.Object{Kind: storage.ArtifactControl, Rev: storage.Sum(data), Head: data}
			err := store.Publish(t.Context(), o)
			if tc.changed && !errors.Is(err, storage.ErrCorrupt) || !tc.changed && err != nil {
				t.Fatalf("publish: %v", err)
			}
			if counts.put.Load() != 1 || counts.head.Load() != 0 || counts.get.Load() != 1 {
				t.Fatalf("requests: PUT %d HEAD %d GET %d", counts.put.Load(), counts.head.Load(), counts.get.Load())
			}
		})
	}
}

func TestReadBackDistinguishesTransportTruncationFromStoredSize(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{7}, 64<<10)
	for _, tc := range []struct {
		name     string
		body     []byte
		declared int
		want     error
	}{
		{"truncated-transport", data[:len(data)-1], len(data), io.ErrUnexpectedEOF},
		{"chunked-exact", data, -1, nil},
		{"chunked-short", data[:len(data)-1], -1, storage.ErrCorrupt},
		{"chunked-long", append(bytes.Clone(data), 8), -1, storage.ErrCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, counts := readbackFixtureSized(t, data, tc.body, true, tc.declared)
			o := storage.Object{Kind: storage.ArtifactControl, Rev: storage.Sum(data), Head: data}
			err := store.Publish(t.Context(), o)
			if !errors.Is(err, tc.want) || errors.Is(tc.want, io.ErrUnexpectedEOF) && errors.Is(err, storage.ErrCorrupt) {
				t.Fatalf("publish: %v; want %v", err, tc.want)
			}
			if counts.put.Load() != 1 || counts.head.Load() != 0 || counts.get.Load() != 1 {
				t.Fatalf("requests: PUT %d HEAD %d GET %d", counts.put.Load(), counts.head.Load(), counts.get.Load())
			}
		})
	}
}

func BenchmarkReadBackExistingObject(b *testing.B) { benchmarkReadback(b, true) }

func BenchmarkReadBackWinningUpload(b *testing.B) { benchmarkReadback(b, false) }

func benchmarkReadback(b *testing.B, exists bool) {
	b.Helper()
	data := bytes.Repeat([]byte{9}, 640<<10)
	store, _ := readbackFixture(b, data, data, exists)
	o := storage.Object{Kind: storage.ArtifactControl, Rev: storage.Sum(data), Head: data}
	b.ReportAllocs()
	for b.Loop() {
		if err := store.Publish(b.Context(), o); err != nil {
			b.Fatal(err)
		}
	}
}
