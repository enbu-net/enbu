package storage

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
)

// RequestRef names a join request: its order key and its revision.
type RequestRef struct {
	Scope string
	Rev   digest.Digest
}

// RequestScope is the order key of a join request filed at unix time
// createdAt: the time subtracted from the latest one the key holds, in fixed
// width hex, so names sort newest first, as OCI tag lists and S3 listings
// return them. The time is the requester's own claim; the protocol checks
// that the key matches the signed request, not that the time is true.
func RequestScope(createdAt int64) string {
	createdAt = min(max(createdAt, 0), maxRequestTime)
	return fmt.Sprintf("%0*x", requestScopeLen, maxRequestTime-createdAt)
}

// RequestTime is the unix time the order key of a listed join request holds.
func RequestTime(scope string) int64 {
	t, _ := requestTime(scope)
	return t
}

// requestTime is the unix time an order key holds, or false for a malformed
// key.
func requestTime(scope string) (int64, bool) {
	if len(scope) != requestScopeLen || strings.Trim(scope, "0123456789abcdef") != "" {
		return 0, false
	}
	v, err := strconv.ParseInt(scope, 16, 64)
	if err != nil {
		return 0, false
	}
	return maxRequestTime - v, true
}

// RequestFromName parses a listed name r-<order>-<rev>.
func RequestFromName(name string) (RequestRef, bool) {
	l, _ := KindRequest.Letter()
	rest, ok := strings.CutPrefix(name, l+"-")
	if !ok || len(rest) <= requestScopeLen || rest[requestScopeLen] != '-' {
		return RequestRef{}, false
	}
	scope := rest[:requestScopeLen]
	if _, ok := requestTime(scope); !ok {
		return RequestRef{}, false
	}
	rev, ok := RevFromName(l+"-"+scope+"-", name)
	if !ok {
		return RequestRef{}, false
	}
	return RequestRef{Scope: scope, Rev: rev}, true
}

// RequestsPrefix is the part of a name every join request shares.
func RequestsPrefix() string {
	l, _ := KindRequest.Letter()
	return l + "-"
}

// NewestRequests keeps the newest MaxRequestRefs of refs, newest first, as
// DiscoverRequests returns them.
func NewestRequests(refs []RequestRef) []RequestRef {
	slices.SortFunc(refs, compareRequests)
	return refs[:min(len(refs), MaxRequestRefs)]
}

func compareRequests(a, b RequestRef) int {
	if c := strings.Compare(a.Scope, b.Scope); c != 0 {
		return c
	}
	return strings.Compare(string(a.Rev), string(b.Rev))
}
