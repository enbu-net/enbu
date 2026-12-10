package oci

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/s3"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/opencontainers/go-digest"
	"oras.land/oras-go/v2/registry/remote/auth"
)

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
				names, want := storagetest.RequestNames(t, storage.MaxRequestRefs+1)
				var states []digest.Digest
				if mode == "state" {
					names = nil
					scope := storage.StateScope("budget-workspace", "resource")
					for i := range storage.MaxRequestRefs + 1 {
						rev := storage.SumString(fmt.Sprintf("state-%d", i))
						name, err := storage.Name(storage.KindState, scope, rev)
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
					selected, next := names[:storage.MaxRequestRefs], "second"
					if mode == "past-requests" {
						selected = append(slices.Clone(names[:5]), "s-"+strings.Repeat("0", 28)+"-"+strings.Repeat("0", 96))
						next = "unexpected"
					}
					if page == "second" {
						selected, next = names[storage.MaxRequestRefs:], ""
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
					_, _ = fmt.Fprintf(w, `<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><storage.Name>team</storage.Name><IsTruncated>%t</IsTruncated><NextContinuationToken>%s</NextContinuationToken>`, next != "", next)
					for _, name := range selected {
						_, _ = fmt.Fprintf(w, `<Contents><Key>secrets/revisions/%s</Key><LastModified>2026-01-01T00:00:00Z</LastModified><ETag>"fixture"</ETag><Size>1</Size></Contents>`, name)
					}
					_, _ = io.WriteString(w, `</ListBucketResult>`)
				}))
				defer server.Close()
				var store storage.Store
				var err error
				if backend == "oci" {
					store, err = New(strings.TrimPrefix(server.URL, "http://")+"/team/secrets", func(context.Context, string) (auth.Credential, error) { return auth.EmptyCredential, nil }, true)
				} else {
					var client *minio.Client
					client, err = minio.New(strings.TrimPrefix(server.URL, "http://"), &minio.Options{Region: "us-east-1", BucketLookup: minio.BucketLookupPath, Creds: credentials.NewStaticV4("fixture-access", "fixture-secret", "")})
					if err == nil {
						store = s3.New(client, "team", "secrets")
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				if mode == "state" {
					revs, err := store.Discover(ctx, storage.KindState, storage.StateScope("budget-workspace", "resource"))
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
					want = want[:storage.MaxRequestRefs]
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
