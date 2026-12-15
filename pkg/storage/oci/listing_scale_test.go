package oci

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// Exercise ORAS pagination with pre-encoded responses, not a registry or a
// simulated delay. Only the listed names are measured, not their contents.
type inventoryPages struct {
	pages   [][]byte
	calls   int
	missing bool
}

func (p *inventoryPages) RoundTrip(r *http.Request) (*http.Response, error) {
	page := 0
	if last := r.URL.Query().Get("last"); last != "" {
		n, err := strconv.Atoi(last)
		if err != nil {
			return nil, err
		}
		page = n
	}
	p.calls++
	resp := &http.Response{Request: r, Header: make(http.Header), StatusCode: http.StatusOK}
	resp.Header.Set("Content-Type", "application/json")
	if p.missing && page == 1 {
		resp.StatusCode = http.StatusNotFound
		resp.Body = http.NoBody
		return resp, nil
	}
	if page+1 < len(p.pages) {
		resp.Header.Set("Link", fmt.Sprintf(`</v2/team/repo/tags/list?last=%d>; rel="next"`, page+1))
	}
	resp.Body = io.NopCloser(bytes.NewReader(p.pages[page]))
	return resp, nil
}

func pageFixture(tb testing.TB, names []string, size int) (*inventoryPages, *artifactGraph) {
	tb.Helper()
	p := new(inventoryPages)
	for chunk := range slices.Chunk(names, size) {
		raw, err := json.Marshal(map[string]any{"name": "team/repo", "tags": chunk})
		if err != nil {
			tb.Fatal(err)
		}
		p.pages = append(p.pages, raw)
	}
	s, err := newOCI("registry.example/team/repo", nil, true, p)
	if err != nil {
		tb.Fatal(err)
	}
	return p, s.graph()
}

func TestListingContinuationIsRequired(t *testing.T) {
	t.Parallel()
	rev := storage.SumString("first")
	name, err := storage.Name(storage.ArtifactControl, rev)
	if err != nil {
		t.Fatal(err)
	}
	// Overlapping pages count against the raw work budget but should not
	// result in duplicate controls.
	p, s := pageFixture(t, []string{name, name}, 1)
	discover := func() ([]digest.Digest, error) {
		return s.Discover(t.Context(), storage.ArtifactControl)
	}
	s.repo.TagListMaxPages = 1
	if refs, err := discover(); !errors.Is(err, storage.ErrDiscoveryLimit) || refs != nil || p.calls != 1 {
		t.Fatalf("incomplete listing: refs=%v err=%v calls=%d", refs, err, p.calls)
	}
	s.repo.TagListMaxPages = tagListMaxPages
	p.missing = true
	if refs, err := discover(); err == nil || refs != nil {
		t.Fatalf("missing continuation: refs=%v err=%v", refs, err)
	}
	p.missing = false
	if refs, err := discover(); err != nil || !slices.Equal(refs, []digest.Digest{rev}) {
		t.Fatalf("recovered listing: refs=%v err=%v", refs, err)
	}
}

func TestDiscoveryLimitCountsUniqueReferences(t *testing.T) {
	t.Parallel()
	const kind = storage.ArtifactControl
	limit := storage.MaxDiscoveryRefs(kind)
	tags := make([]string, 0, limit+1)
	want := make([]digest.Digest, 0, limit)
	for i := range limit {
		rev := storage.SumString(strconv.Itoa(i))
		name, err := storage.Name(kind, rev)
		if err != nil {
			t.Fatal(err)
		}
		tags = append(tags, name)
		want = append(want, rev)
	}
	slices.Sort(want)

	// An adjacent page can include a previously returned tag. Choose a page
	// size that puts the repeated last tag on the next page.
	const pageSize = 512
	slices.Sort(tags)
	tags = append(tags, tags[len(tags)-1])
	p, s := pageFixture(t, tags, pageSize)
	got, err := s.Discover(t.Context(), kind)
	if err != nil || !slices.Equal(got, want) || p.calls != len(p.pages) {
		t.Fatalf("overlap: got %d refs, %d pages, err %v", len(got), p.calls, err)
	}

	extra, err := storage.Name(kind, storage.SumString("one more"))
	if err != nil {
		t.Fatal(err)
	}
	tags[len(tags)-1] = extra
	slices.Sort(tags)
	_, s = pageFixture(t, tags, pageSize)
	if got, err := s.Discover(t.Context(), kind); !errors.Is(err, storage.ErrDiscoveryLimit) || got != nil {
		t.Fatalf("extra unique reference: got %d refs, err %v", len(got), err)
	}
}

// Size the inventory for two devices per person, 60 commits per device,
// and a Control for each admission. This does not measure 2,000 admissions.
func teamInventory(tb testing.TB) func() {
	tb.Helper()
	const devices = 1000 * 2
	want := map[storage.Kind][]digest.Digest{}
	var tags []string
	for kind, n := range map[storage.Kind]int{storage.ArtifactCommit: devices * 60, storage.ArtifactControl: devices} {
		for i := range n {
			rev := storage.SumString(strconv.Itoa(i))
			want[kind] = append(want[kind], rev)
			tag, err := storage.Name(kind, rev)
			if err != nil {
				tb.Fatal(err)
			}
			tags = append(tags, tag)
		}
		slices.Sort(want[kind])
	}
	slices.Sort(tags)
	p, s := pageFixture(tb, tags, 100)
	return func() {
		before := p.calls
		store := storage.Operation(s)
		for _, kind := range []storage.Kind{storage.ArtifactControl, storage.ArtifactCommit} {
			got, err := store.Discover(tb.Context(), kind)
			if err != nil || !slices.Equal(got, want[kind]) {
				tb.Fatalf("%s: got %d refs, want %d, error: %v", kind, len(got), len(want[kind]), err)
			}
		}
		if calls := p.calls - before; calls != len(p.pages) {
			tb.Fatalf("listed %d pages for two kinds, want %d", calls, len(p.pages))
		}
	}
}

func TestLargeTeamInventory(t *testing.T) {
	t.Parallel()
	teamInventory(t)()
}

func BenchmarkLargeTeamInventory(b *testing.B) {
	run := teamInventory(b)
	b.ReportAllocs()
	for b.Loop() {
		run()
	}
}
