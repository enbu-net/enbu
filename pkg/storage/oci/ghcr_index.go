package oci

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
)

const versionsPerPage = 100

// versionIndex is the package's tag to version map as one listing showed
// it. A prune deletes many tags of one package; without the index each
// deletion listed the package from its first page, O(D·N/100) requests for
// D tags among N versions. With it the package is listed once per
// operation and each deletion first reads its one version again.
type versionIndex struct {
	mu     sync.Mutex
	pkg    string
	listed bool
	byTag  map[string]int64
	// missRelisted is set once a tag missing from the index made the
	// package be listed again; later misses in the operation trust that.
	missRelisted bool
}

type packageVersion struct {
	ID       int64 `json:"id"`
	Metadata struct {
		Container struct {
			Tags []string `json:"tags"`
		} `json:"container"`
	} `json:"metadata"`
}

// forOperation returns g with an index of its own, so a listing one
// operation made never answers another.
func (g *GHCRPackages) forOperation() *GHCRPackages {
	c := *g
	c.index = &versionIndex{}
	return &c
}

func (g *GHCRPackages) packagePath(ctx context.Context) (string, error) {
	var owner struct {
		Type string `json:"type"`
	}
	if err := g.do(ctx, http.MethodGet, "/users/"+url.PathEscape(g.Owner), &owner); err != nil {
		return "", err
	}
	scope := "users/"
	if owner.Type == "Organization" {
		scope = "orgs/"
	}
	return "/" + scope + url.PathEscape(g.Owner) + "/packages/container/" + url.PathEscape(g.Package), nil
}

// DeleteTag deletes the package version that carries tag. A version deletes
// every tag it carries, so a version with any other tag is left alone.
//
// The version comes from the operation's index, and is read again by ID
// right before the deletion: only a version that carries tag now is
// deleted (locate).
func (g *GHCRPackages) DeleteTag(ctx context.Context, tag string) error {
	index := g.index
	if index == nil {
		index = &versionIndex{}
	}
	index.mu.Lock()
	defer index.mu.Unlock()
	if index.pkg == "" {
		pkg, err := g.packagePath(ctx)
		if err != nil {
			return err
		}
		index.pkg = pkg
	}
	id, tags, err := g.locate(ctx, index, tag)
	if err != nil {
		return err
	}
	if len(tags) > 1 {
		return fmt.Errorf("refusing to delete %s: its package version also carries %s", tag, strings.Join(without(tags, tag), ", "))
	}
	if err := g.do(ctx, http.MethodDelete, fmt.Sprintf("%s/versions/%d", index.pkg, id), nil); err != nil {
		return err
	}
	delete(index.byTag, tag)
	return nil
}

// locate finds the version that carries tag now, and all its tags. It lists
// the package when there is no listing yet, again when the listed version no
// longer carries tag, and again the first time in the operation a tag is
// missing (it may have been pushed after the listing), so a prune of tags
// that are already gone costs one extra listing, not one per tag.
func (g *GHCRPackages) locate(ctx context.Context, index *versionIndex, tag string) (int64, []string, error) {
	for relisted := false; ; relisted = true {
		if !index.listed || relisted {
			if err := g.list(ctx, index); err != nil {
				return 0, nil, err
			}
		}
		id, ok := index.byTag[tag]
		if !ok && !relisted && !index.missRelisted {
			index.missRelisted = true
			continue
		}
		var tags []string
		if ok {
			var err error
			if tags, err = g.versionTags(ctx, index.pkg, id); err != nil {
				return 0, nil, err
			}
		}
		switch {
		case contains(tags, tag):
			return id, tags, nil
		case ok && !relisted:
			continue
		default:
			return 0, nil, fmt.Errorf("%w: no package version carries %s", storage.ErrNotFound, tag)
		}
	}
}

// list reads every page of the package's versions into index. A listing
// whose pages shift under it (another device deletes a version on a page
// already read) can skip a version, so tags it lacks keep the version an
// earlier listing gave them: DeleteTag reads that version by ID before it
// trusts it.
func (g *GHCRPackages) list(ctx context.Context, index *versionIndex) error {
	byTag := maps.Clone(index.byTag)
	if byTag == nil {
		byTag = map[string]int64{}
	}
	for page := 1; ; page++ {
		var versions []packageVersion
		if err := g.do(ctx, http.MethodGet, fmt.Sprintf("%s/versions?per_page=%d&page=%d", index.pkg, versionsPerPage, page), &versions); err != nil {
			return err
		}
		for _, v := range versions {
			for _, tag := range v.Metadata.Container.Tags {
				byTag[tag] = v.ID
			}
		}
		if len(versions) < versionsPerPage {
			index.byTag, index.listed = byTag, true
			return nil
		}
	}
}

// versionTags reads one version's tags now. A version that is gone has
// none.
func (g *GHCRPackages) versionTags(ctx context.Context, pkg string, id int64) ([]string, error) {
	var v packageVersion
	err := g.do(ctx, http.MethodGet, fmt.Sprintf("%s/versions/%d", pkg, id), &v)
	if errors.Is(err, errAPINotFound) {
		return nil, nil
	}
	return v.Metadata.Container.Tags, err
}
