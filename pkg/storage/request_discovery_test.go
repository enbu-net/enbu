package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/registry/remote/auth"
)

// requestNames are n request names, newest first, the first filed at now.
func requestNames(t *testing.T, n int) ([]string, []RequestRef) {
	t.Helper()
	var names []string
	var refs []RequestRef
	for i := range n {
		ref := RequestRef{Scope: RequestScope(int64(2_000_000_000 - i)), Rev: SumString(fmt.Sprintf("request-budget-%d", i))}
		name, err := Name(KindRequest, ref.Scope, ref.Rev)
		if err != nil {
			t.Fatal(err)
		}
		names, refs = append(names, name), append(refs, ref)
	}
	return names, refs
}

// Request discovery reads the newest requests and stops at the budget, or
// once the listing passes the request names, instead of failing or reading
// every page.
func TestRemoteRequestDiscoveryReadsTheNewest(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"oci", "s3"} {
		for _, mode := range []string{"overflow", "past-requests", "state"} {
			t.Run(backend+"/"+mode, func(t *testing.T) {
				t.Parallel()
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				names, want := requestNames(t, MaxRequestRefs+1)
				var states []digest.Digest
				if mode == "state" {
					names = nil
					scope := StateScope("budget-workspace", "resource")
					for i := range MaxRequestRefs + 1 {
						rev := SumString(fmt.Sprintf("state-%d", i))
						name, err := Name(KindState, scope, rev)
						if err != nil {
							t.Fatal(err)
						}
						names, states = append(names, name), append(states, rev)
					}
				}
				var pages atomic.Int32
				var firstLast atomic.Value
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if pages.Add(1) == 1 {
						firstLast.Store(r.URL.Query().Get("last"))
					}
					page := r.URL.Query().Get("last") + r.URL.Query().Get("continuation-token")
					if page == "unexpected" {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					selected, next := names[:MaxRequestRefs], "second"
					if mode == "past-requests" {
						selected = append(slices.Clone(names[:5]), "s-"+strings.Repeat("0", 28)+"-"+strings.Repeat("0", 96))
						next = "unexpected"
					}
					if page == "second" {
						selected, next = names[MaxRequestRefs:], ""
					}
					if backend == "oci" {
						w.Header().Set("Content-Type", "application/json")
						if next != "" {
							w.Header().Set("Link", `</v2/team/secrets/tags/list?last=`+next+`>; rel="next"`)
						}
						_ = json.NewEncoder(w).Encode(map[string]any{"name": "team/secrets", "tags": selected})
						return
					}
					w.Header().Set("Content-Type", "application/xml")
					_, _ = fmt.Fprintf(w, `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Name>team</Name><IsTruncated>%t</IsTruncated><NextContinuationToken>%s</NextContinuationToken>`, next != "", next)
					for _, name := range selected {
						_, _ = fmt.Fprintf(w, `<Contents><Key>secrets/revisions/%s</Key><LastModified>2026-01-01T00:00:00Z</LastModified><ETag>"fixture"</ETag><Size>1</Size></Contents>`, name)
					}
					_, _ = io.WriteString(w, `</ListBucketResult>`)
				}))
				defer server.Close()
				var store Store
				var err error
				if backend == "oci" {
					store, err = NewOCI(strings.TrimPrefix(server.URL, "http://")+"/team/secrets", func(context.Context, string) (auth.Credential, error) { return auth.EmptyCredential, nil }, true)
				} else {
					var client *minio.Client
					client, err = minio.New(strings.TrimPrefix(server.URL, "http://"), &minio.Options{Region: "us-east-1", BucketLookup: minio.BucketLookupPath, Creds: credentials.NewStaticV4("fixture-access", "fixture-secret", "")})
					if err == nil {
						store = NewS3(client, "team", "secrets")
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				if mode == "state" {
					revs, err := store.Discover(ctx, KindState, StateScope("budget-workspace", "resource"))
					slices.Sort(states)
					if err != nil || !reflect.DeepEqual(revs, states) || pages.Load() != 2 {
						t.Fatalf("state discovery is not budgeted like requests: revs=%d pages=%d err=%v", len(revs), pages.Load(), err)
					}
					return
				}
				refs, err := store.DiscoverRequests(ctx)
				if mode == "past-requests" {
					want = want[:5]
				} else {
					want = want[:MaxRequestRefs]
				}
				if err != nil || !reflect.DeepEqual(refs, want) || pages.Load() != 1 {
					t.Fatalf("request discovery: refs=%d want=%d pages=%d err=%v", len(refs), len(want), pages.Load(), err)
				}
				if backend == "oci" && firstLast.Load() != "r-" {
					t.Fatalf("the tag listing started at %q, not at the request names", firstLast.Load())
				}
			})
		}
	}
}

func TestLocalRequestDiscoveryReadsTheNewest(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	revisions := filepath.Join(dir, revisionDir)
	if err := os.MkdirAll(revisions, 0o700); err != nil {
		t.Fatal(err)
	}
	names, want := requestNames(t, MaxRequestRefs+1)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(revisions, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := NewLocal(dir).DiscoverRequests(t.Context())
	if err != nil || !reflect.DeepEqual(refs, want[:MaxRequestRefs]) {
		t.Fatalf("local discovery: refs=%d err=%v", len(refs), err)
	}
}

func TestRequestScopeOrdersNewestFirst(t *testing.T) {
	t.Parallel()
	older, newer := RequestScope(1_700_000_000), RequestScope(1_800_000_000)
	if newer >= older {
		t.Fatalf("newer %s does not sort before older %s", newer, older)
	}
	for _, at := range []int64{-5, 0, 1_700_000_000, maxRequestTime, maxRequestTime + 9} {
		got, ok := requestTime(RequestScope(at))
		if !ok || got != min(max(at, 0), maxRequestTime) {
			t.Fatalf("time %d came back as %d, %v", at, got, ok)
		}
	}
	for _, bad := range []string{"", "0000000000000", "00000000000g", "ABCDEF000000"} {
		if validScope(KindRequest, bad) == nil {
			t.Fatalf("order key %q accepted", bad)
		}
	}
}
