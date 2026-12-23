package perf

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// A paged roster should travel once per device, but each phase must still
// rediscover Controls. Revoke the writer between staging and publication:
// only the new revocation's pages travel then.
func TestApplyWithPagedRoster(t *testing.T) {
	t.Parallel()
	m := &meter{Store: storagetest.NewMemory()}
	w := &world{t: t, ctx: t.Context(), members: 256, store: m, counter: m, budget: 2 * time.Minute}
	w.initialize(2)
	member := w.admit()
	writer := w.devices[1]
	var pages []int
	var pageMu sync.Mutex
	revoke := false
	writer.Storage = storagetest.Wrap(w.store, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind) ([]digest.Digest, error) {
			if kind == storage.ArtifactControl {
				pages = append(pages, 0)
				if revoke && len(pages) == 2 {
					_, err := w.devices[0].ArtifactRemoveMember(w.ctx, w.loc, member)
					requireOK(t, err)
				}
			}
			return next.Discover(ctx, kind)
		},
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactPage {
				pageMu.Lock()
				pages[len(pages)-1]++
				pageMu.Unlock()
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	apply := func() (app.ArtifactApplyResult, error) {
		meta := artifact.Metadata{Name: "settings", Mode: artifact.Opaque, MediaType: "text/plain", Tags: []string{}, Annotations: map[string]string{}}
		input := app.ArtifactInput{ID: artifact.ID{1}, Metadata: meta, Source: strings.NewReader("writer 1")}
		return writer.ArtifactApply(w.ctx, w.loc, []app.ArtifactInput{input})
	}
	_, err := apply()
	requireOK(t, err)
	if len(pages) != 3 || pages[0] == 0 || pages[1] != 0 || pages[2] != 0 {
		t.Fatalf("page reads over stage, retry and refresh: %v", pages)
	}
	pages, revoke = nil, true
	out, err := apply()
	if err == nil || out.Outbox == "" || len(pages) != 2 || pages[0] != 0 || pages[1] == 0 {
		t.Fatalf("expected a staged edit and a newly read revocation: pages %v, error %v", pages, err)
	}
	commits, err := w.store.Discover(w.ctx, storage.ArtifactCommit)
	requireOK(t, err)
	if len(commits) != 1 {
		t.Fatalf("expected only the first publication, got %d", len(commits))
	}
}
