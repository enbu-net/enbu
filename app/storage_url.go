package app

import (
	"net/url"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage/oci"
)

// storageLocation is a parsed storage URL. The URL is the whole location:
// what a backend needs besides the place itself goes in its query, so
// The project descriptor carries one value.
//
//	s3://bucket/prefix?region=ap-northeast-1&endpoint=https://minio.example&path_style=true
//	oci://localhost:5000/team/secrets?plain_http=true
type storageLocation struct {
	Scheme    string
	Host      string
	Path      string
	Region    string
	Endpoint  string
	PathStyle bool
	PlainHTTP bool
}

// ref is the OCI repository reference, host and path without the query.
func (l storageLocation) ref() string { return l.Host + l.Path }

// isGHCR reports a location on ghcr.io, which enbu reaches with its GitHub login.
func (l storageLocation) isGHCR() bool { return l.Scheme == schemeOCI && l.Host == oci.GHCRHost }

func ghcrStorageURL(path string) string { return "oci://" + oci.GHCRHost + "/" + path }

// GHCRPackage reports the owner and package of a storage URL on ghcr.io.
func GHCRPackage(storageURL string) (owner, pkg string, ok bool) {
	loc, err := parseStorageURL(storageURL)
	if err != nil || !loc.isGHCR() {
		return "", "", false
	}
	return oci.GHCRPackage(loc.ref())
}

func invalidStorage(message string) error {
	return apperr.New(apperr.CodeInvalidArgument, message, nil)
}

// parseStorageURL accepts only the options each backend knows, each once.
// Credentials never go in the URL: it is shared in the project descriptor and invite
// codes, so the backend reads them from the GitHub login, Docker or AWS
// configuration instead.
func parseStorageURL(raw string) (storageLocation, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return storageLocation{}, apperr.Wrap(apperr.CodeInvalidArgument, "invalid storage URL", err, nil)
	}
	if u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return storageLocation{}, invalidStorage("storage URL cannot contain credentials or a fragment")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return storageLocation{}, apperr.Wrap(apperr.CodeInvalidArgument, "invalid storage URL query", err, nil)
	}
	// Host names are case-insensitive: compare ghcr.io in one spelling only.
	loc := storageLocation{Scheme: u.Scheme, Host: strings.ToLower(u.Host), Path: u.Path}
	allowed := map[string][]string{"s3": {"region", "endpoint", "path_style"}, schemeOCI: {"plain_http"}}[u.Scheme]
	for key, values := range query {
		if !slices.Contains(allowed, key) {
			return storageLocation{}, invalidStorage("storage URL has an option its backend does not know")
		}
		if len(values) != 1 || values[0] == "" {
			return storageLocation{}, invalidStorage("storage URL option needs exactly one value: " + key)
		}
	}
	loc.Region = query.Get("region")
	if loc.Endpoint = query.Get("endpoint"); loc.Endpoint != "" {
		endpoint, err := url.Parse(loc.Endpoint)
		if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" ||
			endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
			return storageLocation{}, invalidStorage("S3 endpoint must be an http(s) URL without credentials or query")
		}
	}
	if loc.PathStyle, err = flagOption(query, "path_style"); err != nil {
		return storageLocation{}, err
	}
	if loc.PlainHTTP, err = flagOption(query, "plain_http"); err != nil {
		return storageLocation{}, err
	}
	if loc.PlainHTTP && loc.Host == oci.GHCRHost {
		return storageLocation{}, invalidStorage("ghcr.io cannot be reached over plain HTTP")
	}
	// Checked last, so that a bad option is still reported as one.
	if u.Scheme == schemeOCI && (loc.Host == "" || strings.Trim(loc.Path, "/") == "") {
		return storageLocation{}, apperr.New(apperr.CodeStorageURLInvalid, "oci:// storage needs a registry host and a repository path", nil)
	}
	return loc, nil
}

func flagOption(query url.Values, key string) (bool, error) {
	switch query.Get(key) {
	case "":
		return false, nil
	case "true":
		return true, nil
	}
	return false, invalidStorage("storage URL option " + key + " can only be true")
}

// UsesGitHubLogin reports whether the storage URL is on ghcr.io, which enbu
// reaches with its GitHub login. A URL that does not parse reports false; the
// operation that opens the storage reports why.
func UsesGitHubLogin(storageURL string) bool {
	loc, err := parseStorageURL(storageURL)
	return err == nil && loc.isGHCR()
}

const schemeOCI = "oci"
