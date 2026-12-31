package store_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/next/store"
	"oras.land/oras-go/v2/registry/remote/auth"
)

type redirectTo struct{ base *url.URL }

func (r redirectTo) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = r.base.Scheme, r.base.Host
	return http.DefaultTransport.RoundTrip(req)
}

// A registry that ignores the lexical order, with foreign tags in between.
func TestOCIListReadsEveryUnorderedPage(t *testing.T) {
	t.Parallel()
	pages := map[string][]string{"": {"e-c", "z", "e-Bad_Tag"}, "2": {"a", "e-a"}, "3": {"e-b"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("last") != "" || q.Get("p") == "" && q.Get("n") != "1000" {
			http.Error(w, "unexpected cursor", http.StatusBadRequest)
			return
		}
		if next := map[string]string{"": "2", "2": "3"}[q.Get("p")]; next != "" {
			w.Header().Set("Link", "<"+r.URL.Path+"?p="+next+`>; rel="next"`)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": "x", "tags": pages[q.Get("p")]})
	}))
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	good(t, err)
	r, err := store.NewOCI("ghcr.io/owner/work", auth.StaticCredential("ghcr.io", auth.Credential{Username: "u", Password: "p"}), redirectTo{base}, nil)
	good(t, err)
	keys, err := r.List(t.Context(), "e-")
	good(t, err)
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"e-a", "e-b", "e-c"}) {
		t.Fatal(keys)
	}
}
