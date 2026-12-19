package oci

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
)

type fakeAPI struct {
	mu       sync.Mutex
	owner    string
	ownerTyp string
	versions []fakeVersion
	deleted  []int64
	requests int
	// listed runs after each listing page is served, to change the package
	// between the listing and the deletion.
	listed func(f *fakeAPI)
}

type fakeVersion struct {
	id   int64
	tags []string
}

func (v fakeVersion) json() string {
	return fmt.Sprintf(`{"id":%d,"metadata":{"container":{"tags":[%s]}}}`, v.id, quoted(v.tags))
}

func (f *fakeAPI) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests++
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing token on %s %s", r.Method, r.URL.Path)
		}
		scope := "/users/" + f.owner + "/packages/container/repo-enbu"
		if f.ownerTyp == "Organization" {
			scope = "/orgs/" + f.owner + "/packages/container/repo-enbu"
		}
		var id int64
		_, single := strings.CutPrefix(r.URL.Path, scope+"/versions/")
		if single {
			_, _ = fmt.Sscanf(strings.TrimPrefix(r.URL.Path, scope+"/versions/"), "%d", &id)
		}
		at := slices.IndexFunc(f.versions, func(v fakeVersion) bool { return v.id == id })
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/users/"+f.owner:
			_, _ = fmt.Fprintf(w, `{"type":%q}`, f.ownerTyp)
		case r.Method == http.MethodGet && r.URL.Path == scope+"/versions":
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
			var parts []string
			for _, v := range f.versions[min((page-1)*size, len(f.versions)):min(page*size, len(f.versions))] {
				parts = append(parts, v.json())
			}
			_, _ = w.Write([]byte("[" + strings.Join(parts, ",") + "]"))
			if f.listed != nil {
				f.listed(f)
			}
		case single && at < 0:
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && single:
			_, _ = w.Write([]byte(f.versions[at].json()))
		case r.Method == http.MethodDelete && single:
			f.deleted = append(f.deleted, id)
			f.versions = slices.Delete(f.versions, at, at+1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func quoted(tags []string) string {
	var out []string
	for _, tag := range tags {
		out = append(out, fmt.Sprintf("%q", tag))
	}
	return strings.Join(out, ",")
}

func newGHCR(t *testing.T, f *fakeAPI) *GHCRPackages {
	t.Helper()
	server := httptest.NewServer(f.handler(t))
	t.Cleanup(server.Close)
	g, ok := GHCRPackagesFor("ghcr.io/"+f.owner+"/repo-enbu", func() (string, error) { return "tok", nil })
	if !ok {
		t.Fatal("not a ghcr reference")
	}
	g.BaseURL = server.URL
	return g
}

func TestGHCRPackagesDeletesTheVersionOfATag(t *testing.T) {
	t.Parallel()
	for _, owner := range []string{"User", "Organization"} {
		t.Run(owner, func(t *testing.T) {
			t.Parallel()

			f := &fakeAPI{owner: "acme", ownerTyp: owner, versions: []fakeVersion{{1, []string{"s-a"}}, {2, []string{"s-b"}}, {3, nil}}}
			if err := newGHCR(t, f).DeleteTag(context.Background(), "s-b"); err != nil {
				t.Fatal(err)
			}
			if len(f.deleted) != 1 || f.deleted[0] != 2 {
				t.Fatalf("deleted = %v", f.deleted)
			}
		})
	}
}

// Deleting a version deletes every tag on it, so a shared version is protected.
func TestGHCRPackagesRefusesAVersionWithAnotherTag(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User", versions: []fakeVersion{{7, []string{"s-a", "latest"}}}}
	err := newGHCR(t, f).DeleteTag(context.Background(), "s-a")
	if err == nil || !strings.Contains(err.Error(), "latest") {
		t.Fatalf("error = %v", err)
	}
	if len(f.deleted) != 0 {
		t.Fatalf("deleted = %v", f.deleted)
	}
}

func TestGHCRPackagesReportsAMissingTag(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User", versions: []fakeVersion{{1, []string{"s-a"}}}}
	if err := newGHCR(t, f).DeleteTag(context.Background(), "s-x"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("error = %v", err)
	}
}

func TestGHCRPackagesForOnlyAcceptsGHCR(t *testing.T) {
	t.Parallel()
	for _, ref := range []string{"docker.io/acme/repo", "ghcr.io/acme", "ghcr.io", "localhost:5000/acme/repo"} {
		if _, ok := GHCRPackagesFor(ref, nil); ok {
			t.Fatalf("accepted %q", ref)
		}
	}
	g, ok := GHCRPackagesFor("ghcr.io/acme/team/repo-enbu", nil)
	if !ok || g.Owner != "acme" || g.Package != "team/repo-enbu" {
		t.Fatalf("%+v %v", g, ok)
	}
}

// A prune deletes many tags of one package. The package is listed once per
// operation, not once per tag, and each deletion rereads its version.
func TestGHCRPackagesListsOncePerOperation(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User"}
	for i := range 250 {
		f.versions = append(f.versions, fakeVersion{int64(i + 1), []string{fmt.Sprintf("c-%d", i)}})
	}
	g := newGHCR(t, f).forOperation()
	for i := range 250 {
		if i%2 == 1 {
			continue
		}
		if err := g.DeleteTag(t.Context(), fmt.Sprintf("c-%d", i)); err != nil {
			t.Fatal(i, err)
		}
	}
	// One owner lookup, three listing pages, then a read and a delete per tag.
	if want := 1 + 3 + 2*125; f.requests != want || len(f.deleted) != 125 {
		t.Fatalf("requests = %d (want %d), deleted %d", f.requests, want, len(f.deleted))
	}
	// The first miss lists the 125 versions left once more (two pages);
	// later misses do not.
	for _, tag := range []string{"c-0", "c-2"} {
		if err := g.DeleteTag(t.Context(), tag); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("deleted %s again: %v", tag, err)
		}
	}
	if want := 1 + 3 + 2*125 + 2; f.requests != want {
		t.Fatalf("requests after misses = %d, want %d", f.requests, want)
	}
}

// A tag pushed after the operation's first listing is still found.
func TestGHCRPackagesFindsATagPushedAfterTheListing(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User", versions: []fakeVersion{{1, []string{"c-a"}}}}
	g := newGHCR(t, f).forOperation()
	if err := g.DeleteTag(t.Context(), "c-a"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.versions = append(f.versions, fakeVersion{2, []string{"c-b"}})
	f.mu.Unlock()
	if err := g.DeleteTag(t.Context(), "c-b"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.deleted, []int64{1, 2}) {
		t.Fatalf("deleted = %v", f.deleted)
	}
}

// The tag moved to another version after the listing: the version the index
// names is left alone, and the version that carries the tag now is deleted.
func TestGHCRPackagesFollowsAMovedTag(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User", versions: []fakeVersion{{1, []string{"c-a"}}, {2, []string{"c-b"}}}}
	f.listed = func(f *fakeAPI) {
		f.listed = nil
		f.versions[0].tags = nil
		f.versions = append(f.versions, fakeVersion{3, []string{"c-a"}})
	}
	if err := newGHCR(t, f).DeleteTag(t.Context(), "c-a"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.deleted, []int64{3}) {
		t.Fatalf("deleted = %v", f.deleted)
	}
}

// Another tag was added to the version after the listing: it is refused.
func TestGHCRPackagesRechecksTagsBeforeDeleting(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User", versions: []fakeVersion{{1, []string{"c-a"}}}}
	f.listed = func(f *fakeAPI) { f.versions[0].tags = []string{"c-a", "latest"} }
	if err := newGHCR(t, f).DeleteTag(t.Context(), "c-a"); err == nil || len(f.deleted) != 0 {
		t.Fatalf("deleted a version that gained a tag: %v, %v", err, f.deleted)
	}
}

// Another device deletes a version on a page the relisting already read, so
// a version on the next page moves up unseen. The tag that version carries
// keeps the ID the first listing gave it and is still deleted.
func TestGHCRPackagesKeepsVersionsAShiftedListingSkips(t *testing.T) {
	t.Parallel()
	f := &fakeAPI{owner: "acme", ownerTyp: "User"}
	for i := range versionsPerPage + 2 {
		f.versions = append(f.versions, fakeVersion{int64(i + 1), []string{fmt.Sprintf("c-%d", i)}})
	}
	last := fmt.Sprintf("c-%d", versionsPerPage+1)
	g := newGHCR(t, f).forOperation()
	// A missing tag spends the operation's relisting on a miss.
	if err := g.DeleteTag(t.Context(), "c-none"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.versions = f.versions[1:] // c-0 deleted elsewhere
	f.listed = func(f *fakeAPI) {
		f.listed = nil
		f.versions = slices.Delete(f.versions, 0, 1) // c-1 deleted mid-listing
	}
	f.mu.Unlock()
	if err := g.DeleteTag(t.Context(), "c-0"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	if err := g.DeleteTag(t.Context(), last); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.deleted, []int64{versionsPerPage + 2}) {
		t.Fatalf("deleted = %v", f.deleted)
	}
}
