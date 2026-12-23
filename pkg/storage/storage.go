// Package storage publishes immutable, content-named objects. Storage is
// untrusted: a name is a locator and every fetched object is checked against
// the digest embedded in its name. There is no compare-and-swap; concurrent
// writers publish different names and readers merge the resulting heads.
package storage

import (
	"context"
	"crypto/sha512"
	"errors"
	"fmt"
	"strings"

	"github.com/opencontainers/go-digest"
)

const (
	MaxHeadBytes  = 1 << 20
	MaxFrameBytes = (4 << 20) + (64 << 10)
)

var (
	ErrNotFound    = errors.New("storage object not found")
	ErrCorrupt     = errors.New("storage object does not match its name")
	ErrTooLarge    = errors.New("object exceeds size limit")
	ErrUnsupported = errors.New("storage cannot delete objects")
)

// Kind separates the object namespaces of one storage location.
type Kind string

func (k Kind) ArtifactObject() bool {
	switch k {
	case ArtifactCommit, ArtifactControl, ArtifactKeys, ArtifactGrant, ArtifactCheckpoint,
		ArtifactChanges, ArtifactManifest, ArtifactChunk, ArtifactBaseline, ArtifactInventory, ArtifactPage, ArtifactRetirement:
		return true
	}
	return false
}

// Every object is a single immutable CBOR frame. Its digest binds all bytes.
type Object struct {
	Kind Kind
	Rev  digest.Digest
	Head []byte
}

type Store interface {
	Publish(ctx context.Context, o Object) error
	FetchHead(ctx context.Context, kind Kind, rev digest.Digest) ([]byte, error)
	Discover(ctx context.Context, kind Kind) ([]digest.Digest, error)
	Delete(ctx context.Context, kind Kind, rev digest.Digest) error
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

// PrefersParallelReads reports whether a backend opts into bounded concurrent
// reads of independently addressed objects. Local and unknown stores keep
// their sequential path; an opted-in backend must support concurrent FetchHead.
func PrefersParallelReads(s Store) bool {
	p, ok := s.(interface{ PrefersParallelReads() bool })
	return ok && p.PrefersParallelReads()
}

func ValidateRef(kind Kind, rev digest.Digest) error {
	if _, err := NamePrefix(kind); err != nil {
		return err
	}
	return ValidateDigest(rev)
}

// ValidateObject checks everything about an object that does not need the backend.
func ValidateObject(o Object) error {
	if err := ValidateRef(o.Kind, o.Rev); err != nil {
		return err
	}
	if len(o.Head) == 0 || int64(len(o.Head)) > o.Kind.HeadLimit() {
		return fmt.Errorf("head must be 1..%d bytes", o.Kind.HeadLimit())
	}
	if Sum(o.Head) != o.Rev {
		return fmt.Errorf("%w: revision is not the digest of the head", ErrCorrupt)
	}
	return nil
}

func Name(kind Kind, rev digest.Digest) (string, error) {
	if err := ValidateRef(kind, rev); err != nil {
		return "", err
	}
	return string(kind) + "-" + rev.Encoded(), nil
}

func NamePrefix(kind Kind) (string, error) {
	if !kind.ArtifactObject() {
		return "", fmt.Errorf("invalid object namespace %q", kind)
	}
	return string(kind) + "-", nil
}

func RevFromName(prefix, name string) (digest.Digest, bool) {
	if !strings.HasPrefix(name, prefix) {
		return "", false
	}
	h := strings.TrimPrefix(name, prefix)
	if len(h) != sha512.Size384*2 {
		return "", false
	}
	d := digest.NewDigestFromEncoded(Algorithm, h)
	if !IsDigest(d) {
		return "", false
	}
	return d, true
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

// Present reports whether s still holds the object kind and rev name, asking
// the backend directly rather than a listing. A store that finds objects
// through a name of their own (an OCI tag) answers from that name alone, so a
// missing dependency of a remaining root never reads as the root being gone.
// Any other store reads the object's head; only ErrNotFound means absent.
func Present(ctx context.Context, s Store, kind Kind, rev digest.Digest) (bool, error) {
	if p, ok := s.(interface {
		Present(ctx context.Context, kind Kind, rev digest.Digest) (bool, error)
	}); ok {
		return p.Present(ctx, kind, rev)
	}
	_, err := s.FetchHead(ctx, kind, rev)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}
