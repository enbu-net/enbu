package oci

import (
	"context"
	"errors"
	"fmt"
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
// deleted. When the tag has moved since the listing, the package is listed
// once more.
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
	for relisted := false; ; relisted = true {
		if !index.listed || relisted {
			if err := g.list(ctx, index); err != nil {
				return err
			}
		}
		id, ok := index.byTag[tag]
		if !ok {
			return fmt.Errorf("%w: no package version carries %s", storage.ErrNotFound, tag)
		}
		tags, err := g.versionTags(ctx, index.pkg, id)
		if err != nil {
			return err
		}
		if !contains(tags, tag) {
			if relisted {
				return fmt.Errorf("%w: no package version carries %s", storage.ErrNotFound, tag)
			}
			continue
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
}

// list reads every page of the package's versions into index.
func (g *GHCRPackages) list(ctx context.Context, index *versionIndex) error {
	byTag := map[string]int64{}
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
