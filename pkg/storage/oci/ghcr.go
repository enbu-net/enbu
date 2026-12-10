package oci

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/storage"
)

// GHCRHost is GitHub's container registry, which enbu reaches with the
// GitHub login and deletes from through the GitHub Packages API.
const GHCRHost = "ghcr.io"

// GHCRPackage splits a repository reference such as ghcr.io/owner/repo-enbu
// into its owner and package. It reports false for other registries.
func GHCRPackage(ref string) (owner, pkg string, ok bool) {
	host, path, ok := strings.Cut(ref, "/")
	if !ok || host != GHCRHost {
		return "", "", false
	}
	owner, pkg, ok = strings.Cut(path, "/")
	if !ok || owner == "" || pkg == "" {
		return "", "", false
	}
	return owner, pkg, true
}

// GHCRPackages deletes package versions of ghcr.io through the GitHub Packages
// API. The token needs read:packages and delete:packages.
type GHCRPackages struct {
	// Token returns the credential for the API, so it is read when needed.
	Token func() (string, error)
	// Owner and Package come from ghcr.io/<owner>/<package>.
	Owner, Package string
	// BaseURL is the API root; empty means https://api.github.com.
	BaseURL string
	Client  *http.Client
}

// GHCRPackagesFor builds a deleter for a repository reference such as
// ghcr.io/owner/repo-enbu. It reports false for other registries.
func GHCRPackagesFor(ref string, token func() (string, error)) (*GHCRPackages, bool) {
	owner, pkg, ok := GHCRPackage(ref)
	if !ok {
		return nil, false
	}
	return &GHCRPackages{Token: token, Owner: owner, Package: pkg}, true
}

func (g *GHCRPackages) base() string {
	if g.BaseURL != "" {
		return strings.TrimRight(g.BaseURL, "/")
	}
	return "https://api.github.com"
}

// defaultAPIClient serves a GHCRPackages without a Client: one call of the
// Packages API is small, so a stuck server fails it instead of hanging.
var defaultAPIClient = &http.Client{Timeout: 2 * time.Minute}

func (g *GHCRPackages) do(ctx context.Context, method, path string, out any) error {
	token, err := g.Token()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, g.base()+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	client := g.Client
	if client == nil {
		client = defaultAPIClient
	}
	// The Packages API is the authority for both the target version and its
	// deletion. Redirects can forward its token to another port or plaintext
	// endpoint, or acknowledge deletion at a different destination. Preserve
	// the caller's transport without changing its shared redirect policy.
	apiClient := *client
	apiClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := apiClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		return fmt.Errorf("GitHub Packages API %s %s: %s", method, path, resp.Status)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return err
		}
	}
	return nil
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
func (g *GHCRPackages) DeleteTag(ctx context.Context, tag string) error {
	pkg, err := g.packagePath(ctx)
	if err != nil {
		return err
	}
	for page := 1; ; page++ {
		var versions []struct {
			ID       int64 `json:"id"`
			Metadata struct {
				Container struct {
					Tags []string `json:"tags"`
				} `json:"container"`
			} `json:"metadata"`
		}
		if err := g.do(ctx, http.MethodGet, fmt.Sprintf("%s/versions?per_page=100&page=%d", pkg, page), &versions); err != nil {
			return err
		}
		for _, v := range versions {
			tags := v.Metadata.Container.Tags
			if len(tags) == 0 || !contains(tags, tag) {
				continue
			}
			if len(tags) > 1 {
				return fmt.Errorf("refusing to delete %s: its package version also carries %s", tag, strings.Join(without(tags, tag), ", "))
			}
			err := g.do(ctx, http.MethodDelete, fmt.Sprintf("%s/versions/%d", pkg, v.ID), nil)
			return err
		}
		if len(versions) < 100 {
			return fmt.Errorf("%w: no package version carries %s", storage.ErrNotFound, tag)
		}
	}
}

func contains(ss []string, s string) bool {
	return slices.Contains(ss, s)
}

func without(ss []string, s string) []string {
	var out []string
	for _, x := range ss {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}
