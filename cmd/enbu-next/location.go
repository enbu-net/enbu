package main

import (
	"net/url"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

const (
	amazonHost     = "s3.amazonaws.com"
	schemeS3       = "s3"
	schemeHTTPS    = "https"
	optionEndpoint = "endpoint"
)

// place is a parsed storage address. The options after "?" are spelled as
// in the current client:
//
//	s3://bucket/team?endpoint=https://minio.example&path_style=true&region=auto
type place struct {
	*url.URL
	Endpoint  string
	Region    string
	PathStyle bool
}

// location accepts only the canonical spelling, so an address in an invite
// or a journal always names one place in one way.
func location(raw string) (*place, error) {
	p, err := parsePlace(raw)
	if err != nil || p.String() != raw {
		return nil, next.ErrInvalid
	}
	return p, nil
}

// canonicalStore rewrites typed options (their order, escaping, a default
// port, Amazon's own endpoint) to the canonical address. An invalid address
// is returned unchanged for location to refuse.
func canonicalStore(raw string) string {
	p, err := parsePlace(raw)
	if err != nil {
		return raw
	}
	return p.String()
}

func parsePlace(raw string) (*place, error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.User != nil || u.Fragment != "" || u.ForceQuery || strings.HasSuffix(raw, "#") || !validBase(u) {
		return nil, next.ErrInvalid
	}
	p := &place{URL: u}
	if u.RawQuery == "" {
		return p, nil
	}
	if u.Scheme != schemeS3 || p.options() != nil {
		return nil, next.ErrInvalid
	}
	return p, nil
}

func validBase(u *url.URL) bool {
	if u.Host == "" || u.Host != u.Hostname() || strings.ToLower(u.Host) != u.Host {
		return false
	}
	if strings.HasSuffix(u.Path, "/") || strings.Contains(u.Path, "//") || strings.Contains(u.Path, "..") || strings.Contains(u.Path+"/", "/./") ||
		strings.Trim(u.Path, "/") == "" || u.EscapedPath() != u.Path || u.RawPath != "" {
		return false
	}
	return u.Scheme == schemeS3 || u.Scheme == "oci" && u.Host == "ghcr.io"
}

func (p *place) options() error {
	query, err := url.ParseQuery(p.RawQuery)
	if err != nil {
		return next.ErrInvalid
	}
	for key, values := range query {
		if !slices.Contains([]string{optionEndpoint, "path_style", "region"}, key) || len(values) != 1 || values[0] == "" {
			return next.ErrInvalid
		}
	}
	p.Region = query.Get("region")
	if strings.ContainsFunc(p.Region, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' }) {
		return next.ErrInvalid
	}
	switch query.Get("path_style") {
	case "":
	case "true":
		p.PathStyle = true
	default:
		return next.ErrInvalid
	}
	if raw := query.Get(optionEndpoint); raw != "" {
		if p.Endpoint, err = endpointOrigin(raw); err != nil {
			return err
		}
	}
	query.Del(optionEndpoint)
	if p.Endpoint != "" {
		query.Set(optionEndpoint, p.Endpoint)
	}
	p.RawQuery = query.Encode()
	return nil
}

// endpointOrigin returns a lowercase origin. Plain HTTP is only for a server
// on this computer. Amazon's global endpoint is the default and has no
// second spelling.
func endpointOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Host == "" || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.HasSuffix(raw, "#") {
		return "", next.ErrInvalid
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != schemeHTTPS && (u.Scheme != "http" || !local) || strings.HasSuffix(u.Host, ":") || strings.HasSuffix(host, ".") || strings.ContainsFunc(host, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && !strings.ContainsRune("-.:", r)
	}) {
		return "", next.ErrInvalid
	}
	if u.Scheme == schemeHTTPS && port == "443" || u.Scheme == "http" && port == "80" {
		port = ""
	}
	if host == amazonHost && port == "" {
		return "", nil
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return u.Scheme + "://" + host, nil
}

// identity excludes how to reach a place (region, addressing style): the
// same bucket and prefix at one endpoint is one workspace journal.
func (p *place) identity() string {
	base := p.Scheme + "://" + p.Host + p.Path
	if p.Endpoint != "" {
		base += "?endpoint=" + p.Endpoint
	}
	return base
}

func samePlace(a, b string) bool { return storeID(a) == storeID(b) }
