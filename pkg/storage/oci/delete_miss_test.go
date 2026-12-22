package oci

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"oras.land/oras-go/v2/registry/remote"
)

func TestConfirmMissingDeleteTag(t *testing.T) {
	t.Parallel()
	const name = "cleanup-fixture"
	for _, tc := range []struct {
		title       string
		head, list  int
		tags        string
		wantList    bool
		wantMissing bool
	}{
		{title: "absent with repository readable", head: 404, list: 200, tags: "[]", wantList: true, wantMissing: true},
		{title: "still present", head: 200},
		{title: "tag lookup denied", head: 403},
		{title: "repository not readable", head: 404, list: 404, wantList: true},
		{title: "repository listing denied", head: 404, list: 403, wantList: true},
		{title: "contradictory list", head: 404, list: 200, tags: `["cleanup-fixture"]`, wantList: true},
		{title: "malformed list", head: 404, list: 200, tags: "1", wantList: true},
	} {
		t.Run(tc.title, func(t *testing.T) {
			t.Parallel()
			var headCalls, listCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodHead && r.URL.Path == "/v2/acme/package/manifests/"+name:
					headCalls.Add(1)
					w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
					w.Header().Set("Docker-Content-Digest", "sha256:"+strings.Repeat("1", 64))
					w.Header().Set("Content-Length", "42")
					w.WriteHeader(tc.head)
				case r.Method == http.MethodGet && r.URL.Path == "/v2/acme/package/tags/list":
					listCalls.Add(1)
					// Readability must not depend on following pagination.
					w.Header().Set("Link", "</v2/acme/package/do-not-fetch>; rel=next")
					w.WriteHeader(tc.list)
					if tc.list == http.StatusOK {
						_, _ = fmt.Fprintf(w, `{"name":"acme/package","tags":%s}`, tc.tags)
					}
				default:
					t.Errorf("unexpected registry request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			t.Cleanup(srv.Close)
			repo, err := remote.NewRepository(strings.TrimPrefix(srv.URL, "http://") + "/acme/package")
			if err != nil {
				t.Fatal(err)
			}
			repo.PlainHTTP = true
			repo.Client = srv.Client()
			s := ociStore{repo: repo, listing: &storage.Listing{}}
			err = s.confirmMissingDeleteTag(t.Context(), name, storage.ErrNotFound)
			if err == nil || errors.Is(err, storage.ErrNotFound) != tc.wantMissing {
				t.Fatalf("confirmation result = %v", err)
			}
			if headCalls.Load() != 1 || (listCalls.Load() == 1) != tc.wantList || listCalls.Load() > 1 {
				t.Fatalf("unexpected requests: HEAD %d, listing %d", headCalls.Load(), listCalls.Load())
			}
		})
	}
}

func TestDeleteKeepsExplicitPackageOutcomes(t *testing.T) {
	t.Parallel()
	rev := storage.SumString("delete fixture")
	tag, err := storage.Name(storage.ArtifactCommit, rev)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name       string
		status     int
		lookupMiss bool
	}{
		{name: "acknowledged", status: http.StatusNoContent},
		{name: "explicit delete not found", status: http.StatusNotFound},
		{name: "lookup misses a visible tag", lookupMiss: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := &fakeAPI{owner: "acme", ownerTyp: "User", versions: []fakeVersion{{1, []string{tag}}}}
			if tc.lookupMiss {
				f.versions = nil
			}
			var fallbackCalls atomic.Int32
			apiHandler := f.handler(t)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/v2/") {
					if tc.lookupMiss && r.Method == http.MethodHead && r.URL.Path == "/v2/acme/repo-enbu/manifests/"+tag {
						fallbackCalls.Add(1)
						w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
						w.Header().Set("Docker-Content-Digest", "sha256:"+strings.Repeat("1", 64))
						w.Header().Set("Content-Length", "42")
						w.WriteHeader(http.StatusOK)
						return
					}
					t.Errorf("explicit package outcome used an OCI fallback: %s", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if tc.status == http.StatusNotFound && r.Method == http.MethodDelete {
					w.WriteHeader(tc.status)
					return
				}
				apiHandler.ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			g, ok := GHCRPackagesFor("ghcr.io/acme/repo-enbu", func() (string, error) { return "tok", nil })
			if !ok {
				t.Fatal("could not set up package fixture")
			}
			g.BaseURL, g.Client = srv.URL, srv.Client()
			repo, err := remote.NewRepository(strings.TrimPrefix(srv.URL, "http://") + "/acme/repo-enbu")
			if err != nil {
				t.Fatal(err)
			}
			repo.PlainHTTP, repo.Client = true, srv.Client()
			s := ociStore{packages: g, repo: repo, listing: &storage.Listing{}}
			err = s.Delete(t.Context(), storage.ArtifactCommit, rev)
			if tc.lookupMiss && (err == nil || errors.Is(err, storage.ErrNotFound) || fallbackCalls.Load() != 1 || len(f.deleted) != 0) {
				t.Fatalf("visible tag was not left explicitly incomplete: %v, fallback calls %d, removals %v", err, fallbackCalls.Load(), f.deleted)
			}
			if tc.status == http.StatusNoContent && (err != nil || len(f.deleted) != 1) {
				t.Fatalf("acknowledged delete: %v, removals %v", err, f.deleted)
			}
			if tc.status == http.StatusNotFound && (!errors.Is(err, errAPINotFound) || errors.Is(err, storage.ErrNotFound)) {
				t.Fatalf("explicit delete error lost: %v", err)
			}
		})
	}
}
