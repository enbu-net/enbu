// Package storage publishes immutable, content-named objects. Storage is
// untrusted: a name is a locator and every fetched object is checked against
// the digest embedded in its name. There is no compare-and-swap; concurrent
// writers publish different names and readers merge the resulting heads.
package storage

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/opencontainers/go-digest"
)

const (
	// MaxPayloadBytes bounds the payload of an object, such as a revision's ciphertext.
	MaxPayloadBytes = 10 * 1024 * 1024
	// MaxHeadBytes bounds the head of an object, which is read for every revision.
	MaxHeadBytes = 1024 * 1024
	// scopeHexLen keeps the longest name, s-<scope>-<rev>, within the 128
	// characters an OCI tag may have: 2 + 28 + 1 + 96.
	scopeHexLen = 28
	// MaxRequestRefs bounds request discovery: it reads the newest join
	// requests up to this many and leaves the rest unread. Duplicate refs
	// consume the budget too: a hostile listing may repeat them.
	MaxRequestRefs = 10000
	// requestScopeLen is the width of a join request's order key.
	requestScopeLen = 12
	// maxRequestTime is the latest time an order key holds.
	maxRequestTime = 1<<(4*requestScopeLen) - 1
)

var (
	ErrDiscoveryLimit = errors.New("storage metadata listing exceeds the safety budget")
	ErrNotFound       = errors.New("storage object not found")
	ErrCorrupt        = errors.New("storage object does not match its name")
	ErrTooLarge       = fmt.Errorf("payload exceeds %d bytes", MaxPayloadBytes)
	ErrUnsupported    = errors.New("storage cannot delete objects")
)

// Kind separates the object namespaces of one storage location.
type Kind string

const (
	KindState   Kind = "state"
	KindControl Kind = "control"
	KindRequest Kind = "request"
	// KindCompaction holds an admin's record of the revisions of one resource
	// that were removed. It is scoped like the resource's states.
	KindCompaction Kind = "compaction"
	// KindKeys holds a signed key bundle of one resource: the resource key
	// wrapped for the devices that read it, and the keys it replaced. It is
	// scoped like the resource's states.
	KindKeys Kind = "keys"
	// KindPack holds copies of the heads of many objects of one scope, or of
	// the Controls when it has none (pack.go). It carries no
	// authority.
	KindPack Kind = "pack"
)

// scoped reports whether objects of the kind belong to a state scope.
func (k Kind) scoped() bool { return k == KindState || k == KindCompaction || k == KindKeys }

func (k Kind) Letter() (string, bool) {
	switch k {
	case KindState:
		return "s", true
	case KindControl:
		return "c", true
	case KindRequest:
		return "r", true
	case KindCompaction:
		return "k", true
	case KindKeys:
		return "e", true
	case KindPack:
		return "p", true
	}
	return "", false
}

// Object is one published revision: a head that names it, and an optional
// payload the head refers to. Rev is the digest of Head. Storage gives the
// parts no meaning; the protocol on top decides what they say.
//
// They are separate because they are read separately: finding a resource's
// heads and merge base needs only the small heads of every revision, and a
// payload is fetched only for a revision whose content is actually needed.
type Object struct {
	Kind    Kind
	Scope   string // StateScope for State, Compaction and Keys, RequestScope for a join request, empty otherwise
	Rev     digest.Digest
	Head    []byte
	Payload []byte // empty for none
}

// Store is the whole contract a backend implements.
type Store interface {
	// Publish stores the object under its content-derived name. It is create-only
	// and idempotent, and returns only after reading the object back by name, so
	// a head is never visible without its payload.
	Publish(ctx context.Context, o Object) error
	// FetchHead returns the head, verified against its name. A missing object is
	// ErrNotFound. It never transfers the payload.
	FetchHead(ctx context.Context, kind Kind, scope string, rev digest.Digest) ([]byte, error)
	// OpenPayload streams the payload of an object. A missing object or payload
	// is ErrNotFound. The caller checks the content against the digest its head
	// names, because only the protocol on top knows it.
	OpenPayload(ctx context.Context, kind Kind, scope string, rev digest.Digest) (io.ReadCloser, error)
	// Discover lists the revisions it can currently see. The list may be stale
	// but never names an object that does not exist. Join requests are listed
	// by DiscoverRequests instead.
	Discover(ctx context.Context, kind Kind, scope string) ([]digest.Digest, error)
	// DiscoverRequests lists the join requests newest first, by the order key
	// in their names, and stops at MaxRequestRefs: anyone who can write to
	// storage can file requests, so the oldest are left unread rather than
	// failing. Like Discover it may be stale.
	DiscoverRequests(ctx context.Context) ([]RequestRef, error)
	// Scopes lists the state scopes that hold at least one revision it can
	// currently see, sorted. Like Discover it may be stale.
	Scopes(ctx context.Context) ([]string, error)
	// Delete removes an object. A backend that cannot delete returns ErrUnsupported.
	Delete(ctx context.Context, kind Kind, scope string, rev digest.Digest) error
}

// CanDelete reports, without calling the backend, whether s can delete
// objects. A backend that may not delete says so through a CanDelete method,
// and a wrapper passes its inner store's answer on; every other backend can.
func CanDelete(s Store) bool {
	if d, ok := s.(interface{ CanDelete() bool }); ok {
		return d.CanDelete()
	}
	return true
}

// ReadPayload reads a whole payload of at most limit bytes.
func ReadPayload(ctx context.Context, s Store, kind Kind, scope string, rev digest.Digest, limit int64) ([]byte, error) {
	rc, err := s.OpenPayload(ctx, kind, scope, rev)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	data, err := ReadAll(rc, limit+1)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}

// ReadAll reads r to its end, at most limit bytes. A reader that knows how
// much is left (Len, as bytes.Reader and BytesPayload have) is read into one
// buffer of that size instead of one that grows.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	l, ok := r.(interface{ Len() int })
	if !ok {
		return io.ReadAll(io.LimitReader(r, limit))
	}
	size := min(int64(l.Len()), limit)
	// One byte more, so the read that finds the end does not grow it.
	b := make([]byte, 0, size+1)
	r = io.LimitReader(r, limit)
	for {
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err == io.EOF {
			return b, nil
		}
		if err != nil {
			return b, err
		}
		if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
	}
}

// BytesPayload is an OpenPayload answer holding data, which ReadAll reads
// into one buffer of its size.
func BytesPayload(data []byte) io.ReadCloser {
	return bytesPayload{bytes.NewReader(data)}
}

type bytesPayload struct{ *bytes.Reader }

func (bytesPayload) Close() error { return nil }

// StateScope names the listing bucket of one resource of a workspace. A scope
// collision only mixes two resources in one listing: fetchers re-derive the
// scope from the signed workspace and resource.
func StateScope(workspace, resource string) string {
	// Length-prefixed fields keep (workspace, resource) pairs unambiguous.
	sum := sha512.Sum384([]byte(fmt.Sprintf("enbu.state-scope.v2\x00%d:%s%d:%s", len(workspace), workspace, len(resource), resource)))
	return hex.EncodeToString(sum[:])[:scopeHexLen]
}

func validScope(kind Kind, scope string) error {
	if kind == KindPack && scope == "" {
		return nil // a pack of the workspace-wide objects
	}
	if kind == KindRequest {
		if _, ok := requestTime(scope); !ok {
			return fmt.Errorf("invalid join request order %q", scope)
		}
		return nil
	}
	if !kind.scoped() && kind != KindPack {
		if scope != "" {
			return fmt.Errorf("%s objects have no scope", kind)
		}
		return nil
	}
	if len(scope) != scopeHexLen {
		return fmt.Errorf("invalid state scope %q", scope)
	}
	for _, r := range scope {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'f' {
			continue
		}
		return fmt.Errorf("invalid state scope %q", scope)
	}
	return nil
}

func ValidateRef(kind Kind, scope string, rev digest.Digest) error {
	if _, ok := kind.Letter(); !ok {
		return fmt.Errorf("unknown storage kind %q", kind)
	}
	if err := validScope(kind, scope); err != nil {
		return err
	}
	return ValidateDigest(rev)
}

// ValidateObject checks everything about an object that does not need the backend.
func ValidateObject(o Object) error {
	if err := ValidateRef(o.Kind, o.Scope, o.Rev); err != nil {
		return err
	}
	if len(o.Head) == 0 || len(o.Head) > MaxHeadBytes {
		return fmt.Errorf("head must be 1..%d bytes", MaxHeadBytes)
	}
	if Sum(o.Head) != o.Rev {
		return fmt.Errorf("%w: revision is not the digest of the head", ErrCorrupt)
	}
	if len(o.Payload) > MaxPayloadBytes {
		return ErrTooLarge
	}
	return nil
}

// Name is the flat tag or file name of a revision: s-<scope>-<rev>,
// k-<scope>-<rev>, e-<scope>-<rev>, p-<scope>-<rev>, c-<rev>, r-<rev>, p-<rev>.
func Name(kind Kind, scope string, rev digest.Digest) (string, error) {
	if err := ValidateRef(kind, scope, rev); err != nil {
		return "", err
	}
	l, _ := kind.Letter()
	if scope != "" {
		return l + "-" + scope + "-" + rev.Encoded(), nil
	}
	return l + "-" + rev.Encoded(), nil
}

// NamePrefix is the part of a name shared by every revision of a scope.
func NamePrefix(kind Kind, scope string) (string, error) {
	if _, ok := kind.Letter(); !ok {
		return "", fmt.Errorf("unknown storage kind %q", kind)
	}
	if err := validScope(kind, scope); err != nil {
		return "", err
	}
	l, _ := kind.Letter()
	if scope != "" {
		return l + "-" + scope + "-", nil
	}
	return l + "-", nil
}

// RevFromName extracts the revision from a listed name, or reports that the
// name does not belong to the scope or is malformed.
func RevFromName(prefix, name string) (digest.Digest, bool) {
	if !strings.HasPrefix(name, prefix) {
		return "", false
	}
	h := strings.TrimPrefix(name, prefix)
	if len(h) != sha512.Size384*2 {
		return "", false
	}
	d := digest.NewDigestFromEncoded(Algorithm, h)
	if d.Validate() != nil {
		return "", false
	}
	return d, true
}

// scopeFromName extracts the state scope from a listed name, or reports that
// the name is not a well-formed state revision.
func scopeFromName(name string) (string, bool) {
	l, _ := KindState.Letter()
	if strings.HasPrefix(name, "k-") {
		l, _ = KindCompaction.Letter()
	}
	rest, ok := strings.CutPrefix(name, l+"-")
	if !ok || len(rest) <= scopeHexLen || rest[scopeHexLen] != '-' {
		return "", false
	}
	scope := rest[:scopeHexLen]
	if validScope(KindState, scope) != nil {
		return "", false
	}
	if _, ok := RevFromName(l+"-"+scope+"-", name); !ok {
		return "", false
	}
	return scope, true
}

// SortedScopes returns the distinct state or compaction scopes among names, sorted.
func SortedScopes(names []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if scope, ok := scopeFromName(n); ok && !seen[scope] {
			seen[scope] = true
			out = append(out, scope)
		}
	}
	sort.Strings(out)
	return out
}

// Algorithm is the digest every object name, signed link and checked
// content uses: SHA-384, as CNSA 2.0 asks. OCI descriptors stay SHA-256,
// which registries require; they only locate blobs this side checks again.
const Algorithm = digest.SHA384

// Sum is the digest of b that names an object or links to content.
func Sum(b []byte) digest.Digest { return Algorithm.FromBytes(b) }

// SumString is Sum of s.
func SumString(s string) digest.Digest { return Algorithm.FromString(s) }

func ValidateDigest(d digest.Digest) error {
	if IsDigest(d) {
		return nil
	}
	// Validate first: Algorithm panics on a digest without a separator.
	if err := d.Validate(); err != nil {
		return err
	}
	if d.Algorithm() != Algorithm {
		return fmt.Errorf("unsupported digest %q", d)
	}
	return nil
}

// IsDigest reports whether d is a well-formed digest of Algorithm: "sha384:"
// and 96 lowercase hex digits, exactly what digest.Validate accepts for it.
// Every reference is checked on every read, and Validate runs a regexp.
func IsDigest(d digest.Digest) bool {
	const prefix = string(Algorithm) + ":"
	s := string(d)
	if len(s) != len(prefix)+sha512.Size384*2 || s[:len(prefix)] != prefix {
		return false
	}
	for i := len(prefix); i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// A single-file backend (S3, local) stores an object as
//
//	uvarint(len(head)) head payload
//
// so a reader reaches the head, or the payload after it, with a ranged read.

// MaxFrameBytes bounds a stored object so a hostile backend cannot exhaust memory.
const MaxFrameBytes = binary.MaxVarintLen64 + MaxHeadBytes + MaxPayloadBytes

func Frame(o Object) []byte {
	var n [binary.MaxVarintLen64]byte
	out := append([]byte(nil), n[:binary.PutUvarint(n[:], uint64(len(o.Head)))]...)
	out = append(out, o.Head...)
	return append(out, o.Payload...)
}

// ReadHead reads and verifies the head of a stored object of the given size,
// and returns where the payload starts.
func ReadHead(r io.ReaderAt, size int64, rev digest.Digest) ([]byte, int64, error) {
	buf := make([]byte, min(size, binary.MaxVarintLen64))
	if _, err := r.ReadAt(buf, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	length, n := binary.Uvarint(buf)
	// The head has its own bound, checked before anything is added, so a length
	// a hostile backend made huge cannot place the head outside the object.
	if n <= 0 || length == 0 || length > MaxHeadBytes || int64(n)+int64(length) > size || size-int64(n)-int64(length) > MaxPayloadBytes {
		return nil, 0, fmt.Errorf("%w: malformed object", ErrCorrupt)
	}
	head := make([]byte, length)
	if _, err := r.ReadAt(head, int64(n)); err != nil && !errors.Is(err, io.EOF) {
		return nil, 0, err
	}
	if Sum(head) != rev {
		return nil, 0, fmt.Errorf("%w: head does not match its revision", ErrCorrupt)
	}
	return head, int64(n) + int64(length), nil
}

// PayloadSection is a reader over the payload of a stored object.
func PayloadSection(r io.ReaderAt, size, offset int64) (*io.SectionReader, error) {
	if offset == size {
		return nil, fmt.Errorf("%w: the object has no payload", ErrNotFound)
	}
	return io.NewSectionReader(r, offset, size-offset), nil
}
