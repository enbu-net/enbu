package oci

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type endErrorReader struct {
	io.Reader
	err error
}

func (r endErrorReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if errors.Is(err, io.EOF) {
		return n, r.err
	}
	return n, err
}

func TestDescriptorExactSize(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte{1, 2, 3}, 300_000)
	got, err := readDescriptorBody(bytes.NewReader(data), int64(len(data)))
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("valid body: %d, %v", len(got), err)
	}
	for _, n := range []int64{int64(len(data)) - 1, int64(len(data)) + 1} {
		if _, err := readDescriptorBody(bytes.NewReader(data), n); !errors.Is(err, storage.ErrCorrupt) {
			t.Fatalf("wrong size %d: %v", n, err)
		}
	}
	if got, err := readDescriptorBody(bytes.NewReader(nil), 0); err != nil || len(got) != 0 {
		t.Fatalf("empty body: %v %v", got, err)
	}
	if _, err := readDescriptorBody(endErrorReader{bytes.NewReader(data), io.ErrClosedPipe}, int64(len(data))); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("reader error not retained: %v", err)
	}
	r := bytes.NewReader(data)
	if _, err := readDescriptorBody(r, 1); !errors.Is(err, storage.ErrCorrupt) || r.Len() != len(data)-2 {
		t.Fatalf("oversized reader consumed %d bytes, error %v", len(data)-r.Len(), err)
	}
}

func BenchmarkDescriptorRead(b *testing.B) {
	data := make([]byte, 1<<20)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := readDescriptorBody(bytes.NewReader(data), int64(len(data))); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDescriptorReadAllComparison(b *testing.B) {
	data := make([]byte, 1<<20)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := io.ReadAll(io.LimitReader(bytes.NewReader(data), int64(len(data))+1)); err != nil {
			b.Fatal(err)
		}
	}
}

// A tagged manifest goes through the same size-bound read as a layer.
func TestFetchTagChecksManifestBody(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("manifest"), 40_000)
	for _, test := range []struct {
		name   string
		digest digest.Digest
		ok     bool
	}{
		{"valid", digest.FromBytes(data), true},
		{"wrong digest", digest.FromBytes([]byte("different")), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
				w.Header().Set("Content-Length", strconv.Itoa(len(data)))
				w.Header().Set("Docker-Content-Digest", test.digest.String())
				_, _ = w.Write(data)
			}))
			defer server.Close()
			s, err := newOCI(server.Listener.Addr().String()+"/team/repo", nil, true, nil)
			if err != nil {
				t.Fatal(err)
			}
			_, got, err := s.graph().fetchTag(t.Context(), "test")
			if test.ok {
				if err != nil || !bytes.Equal(got, data) {
					t.Fatalf("manifest: %d, %v", len(got), err)
				}
			} else if !errors.Is(err, storage.ErrCorrupt) {
				t.Fatalf("corrupt manifest: %v", err)
			}
		})
	}
}

func BenchmarkFetchTagManifest(b *testing.B) {
	data := bytes.Repeat([]byte("manifest"), 80_000)
	d := digest.FromBytes(data)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ocispec.MediaTypeImageManifest)
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Docker-Content-Digest", d.String())
		_, _ = w.Write(data)
	}))
	defer server.Close()
	s, err := newOCI(server.Listener.Addr().String()+"/team/repo", nil, true, nil)
	if err != nil {
		b.Fatal(err)
	}
	g := s.graph()
	b.ReportAllocs()
	for b.Loop() {
		_, got, err := g.fetchTag(b.Context(), "test")
		if err != nil || len(got) != len(data) {
			b.Fatalf("manifest: %d, %v", len(got), err)
		}
	}
}

// Supply the descriptor and body independently; net/http's real server
// prevents an intentionally inconsistent Content-Length from reaching us.
type manifestSizeTransport struct {
	body *bytes.Reader
	size int64
	rev  digest.Digest
}

func (m manifestSizeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type":          {ocispec.MediaTypeImageManifest},
			"Content-Length":        {strconv.FormatInt(m.size, 10)},
			"Docker-Content-Digest": {m.rev.String()},
		},
		Body:          io.NopCloser(m.body),
		ContentLength: m.size,
		Request:       req,
	}, nil
}

func TestFetchTagRejectsInconsistentManifestSize(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("manifest"), 128)
	for _, delta := range []int64{-10, 10} {
		t.Run(strconv.FormatInt(delta, 10), func(t *testing.T) {
			t.Parallel()
			reader := bytes.NewReader(data)
			size := int64(len(data)) + delta
			transport := manifestSizeTransport{body: reader, size: size, rev: digest.FromBytes(data)}
			s, err := newOCI("registry.invalid/team/repo", nil, true, transport)
			if err != nil {
				t.Fatal(err)
			}
			_, got, err := s.graph().fetchTag(t.Context(), "test")
			if !errors.Is(err, storage.ErrCorrupt) || got != nil {
				t.Fatalf("size mismatch: body %d, error %v", len(got), err)
			}
			// A long response is read only through its first excess byte.
			if delta < 0 && int64(len(data)-reader.Len()) != size+1 {
				t.Fatalf("read %d, want %d", len(data)-reader.Len(), size+1)
			}
		})
	}
}
