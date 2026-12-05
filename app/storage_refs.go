package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

type migrationRef struct {
	kind  storage.Kind
	scope string
	rev   digest.Digest
}

// sortedRefs are the refs of set in a fixed order, so every device asks
// storage the same questions in the same order.
func sortedRefs(set map[migrationRef]bool) []migrationRef {
	return slices.SortedFunc(maps.Keys(set), func(a, b migrationRef) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.scope, b.scope), cmp.Compare(a.rev, b.rev))
	})
}

func migrationRefs(ctx context.Context, s *session) ([]migrationRef, error) {
	return collectRefs(ctx, s, true)
}

// collectRefs lists every object of the workspace this device can verify.
// A strict listing refuses to leave scopes unexamined, as a migration must;
// following a migration copies what it can find.
func collectRefs(ctx context.Context, s *session, strict bool) ([]migrationRef, error) {
	refs := []migrationRef{}
	for _, rev := range s.view.Digests() {
		refs = append(refs, migrationRef{storage.KindControl, "", rev})
	}
	resources, unexamined, err := s.environmentResources(ctx)
	if err != nil {
		return nil, err
	}
	if strict && unexamined != 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "too many storage scopes to migrate safely", nil)
	}
	for _, resource := range resources {
		if refs, err = s.appendResourceRefs(ctx, refs, resource.resource); err != nil {
			return nil, err
		}
	}
	requests, err := wsp.ListJoinRequestsWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace)
	if err != nil {
		return nil, wspError(err)
	}
	for i := range requests {
		refs = append(refs, migrationRef{storage.KindRequest, requests[i].Scope, requests[i].Rev})
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].kind != refs[j].kind {
			return refs[i].kind < refs[j].kind
		}
		if refs[i].scope != refs[j].scope {
			return refs[i].scope < refs[j].scope
		}
		return refs[i].rev < refs[j].rev
	})
	return refs, nil
}

// appendResourceRefs adds the revisions, compaction records and key bundles
// of resource to refs. A resource without revisions adds nothing.
func (s *session) appendResourceRefs(ctx context.Context, refs []migrationRef, resource string) ([]migrationRef, error) {
	scope := storage.StateScope(s.workspace, resource)
	sv, err := s.loadResource(ctx, resource)
	if apperr.Is(err, apperr.CodeArtifactNotFound) {
		return refs, nil
	}
	if err != nil {
		return nil, err
	}
	if len(sv.MissingParents()) != 0 {
		return nil, wspError(wsp.ErrRollback)
	}
	for rev := range sv.States {
		refs = append(refs, migrationRef{storage.KindState, scope, rev})
	}
	records, err := wsp.LoadCompactions(ctx, s.store, s.head, s.workspace, resource)
	if err != nil {
		return nil, wspError(err)
	}
	for _, record := range records {
		refs = append(refs, migrationRef{storage.KindCompaction, scope, record.Digest})
	}
	bundles, err := s.keyBundleClosure(ctx, sv, resource)
	if err != nil {
		return nil, err
	}
	for rev := range bundles {
		refs = append(refs, migrationRef{storage.KindKeys, scope, rev})
	}
	return refs, nil
}

// wantedBundle is a key bundle keyBundleClosure looks for; a required one
// is named by a revision and must exist.
type wantedBundle struct {
	rev      digest.Digest
	required bool
}

// keyBundleClosure returns the key bundles of resource that storage lists,
// plus any it does not: a listing may be stale, so the bundle every revision
// names is fetched too, or the copy could not be opened, and so is every
// parent bundle storage still holds.
func (s *session) keyBundleClosure(ctx context.Context, sv *wsp.StateView, resource string) (map[digest.Digest]*wsp.VerifiedKeys, error) {
	bundles, err := wsp.LoadKeys(ctx, s.store, s.view, s.workspace, resource)
	if err != nil {
		return nil, wspError(err)
	}
	var wanted []wantedBundle
	for _, st := range sv.States {
		wanted = append(wanted, wantedBundle{st.Keys, true})
	}
	for _, k := range bundles {
		for _, p := range k.Parents {
			wanted = append(wanted, wantedBundle{p, false})
		}
	}
	for len(wanted) > 0 {
		w := wanted[len(wanted)-1]
		wanted = wanted[:len(wanted)-1]
		if _, ok := bundles[w.rev]; ok {
			continue
		}
		k, ok, err := s.fetchWantedBundle(ctx, resource, w)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		bundles[w.rev] = k
		for _, p := range k.Parents {
			wanted = append(wanted, wantedBundle{p, false})
		}
	}
	return bundles, nil
}

// fetchWantedBundle fetches w. An ancestor nobody can use closes only its own
// route, as a listing leaves it out: it reports false and no error.
func (s *session) fetchWantedBundle(ctx context.Context, resource string, w wantedBundle) (*wsp.VerifiedKeys, bool, error) {
	k, err := wsp.FetchKeys(ctx, s.store, s.view, s.workspace, resource, w.rev)
	if !w.required && (errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrCorrupt) ||
		errors.Is(err, wsp.ErrInvalid) || errors.Is(err, wsp.ErrUnknownStateControl)) {
		return nil, false, nil
	}
	if errors.Is(err, storage.ErrNotFound) {
		return nil, false, wspError(fmt.Errorf("%w: key bundle %s is missing: %w", wsp.ErrRollback, w.rev, err))
	}
	if err != nil {
		return nil, false, wspError(err)
	}
	return k, true, nil
}
