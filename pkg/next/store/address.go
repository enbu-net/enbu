package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/minio/minio-go/v7"
	"oras.land/oras-go/v2/registry/remote"
)

const genesisSlot = "r-00000000000000000000"

type visitObject func(name, version string) error
type inventory interface {
	next.Remote
	walk(ctx context.Context, visit visitObject) error
}

// VerifyCopy reads every live object once from each storage address.
// Dedicated namespaces and a write freeze on both sides are required.
// ETags are change detectors, never a substitute for comparing the bytes.
func VerifyCopy(ctx context.Context, from, to next.Remote) error {
	src, ok := from.(inventory)
	if !ok {
		return next.ErrInvalid
	}
	dst, ok := to.(inventory)
	if !ok {
		return next.ErrInvalid
	}
	a, err := scan(ctx, src, true)
	if err != nil {
		return err
	}
	b, err := scan(ctx, dst, true)
	if err != nil {
		return err
	}
	if a.body != b.body {
		return next.ErrConflict
	}
	if err := a.recheck(ctx, src); err != nil {
		return err
	}
	return b.recheck(ctx, dst)
}

type inventoryHash struct {
	body, versions string
}

func (h inventoryHash) recheck(ctx context.Context, r inventory) error {
	again, err := scan(ctx, r, false)
	if err != nil {
		return err
	}
	if again.versions != h.versions {
		return next.ErrConflict
	}
	return ctx.Err()
}

func scan(ctx context.Context, r inventory, compare bool) (inventoryHash, error) {
	bodies, versions := sha256.New(), sha256.New()
	genesis := false
	err := r.walk(ctx, func(name, version string) error {
		if !validKey(name) || version == "" {
			return next.ErrInvalid
		}
		if name == genesisSlot {
			genesis = true
		}
		_, _ = fmt.Fprintf(versions, "%s %q\n", name, version)
		if !compare {
			return nil
		}
		b, err := r.Get(ctx, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		_, _ = fmt.Fprintf(bodies, "%s %x\n", name, sum)
		return nil
	})
	if err != nil {
		return inventoryHash{}, err
	}
	if !genesis {
		return inventoryHash{}, next.ErrIncomplete
	}
	return inventoryHash{string(bodies.Sum(nil)), string(versions.Sum(nil))}, ctx.Err()
}

// Iterate pages without accumulating one key per file or chunk.
func (s *S3) walk(ctx context.Context, visit visitObject) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var prev string
	for obj := range s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Prefix: s.prefix, Recursive: true}) {
		if obj.Err != nil {
			return obj.Err
		}
		name, ok := strings.CutPrefix(obj.Key, s.prefix)
		if !ok || name <= prev {
			return next.ErrInvalid
		}
		if err := visit(name, obj.ETag); err != nil {
			return err
		}
		prev = name
	}
	return ctx.Err()
}

func (r *OCI) walk(ctx context.Context, visit visitObject) error {
	for _, repo := range []*remote.Repository{r.inbox, r.control} {
		// Compare in one order even if the registry does not sort its tags.
		var all []string
		err := repo.Tags(ctx, "", func(tags []string) error {
			all = append(all, tags...)
			return nil
		})
		if err != nil {
			return err
		}
		slices.Sort(all)
		for _, tag := range slices.Compact(all) {
			if !validKey(tag) || r.repo(tag) != repo {
				return next.ErrInvalid
			}
			d, err := repo.Resolve(ctx, tag)
			if err != nil {
				return err
			}
			if err = visit(tag, d.Digest.String()); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

func (m *Memory) walk(ctx context.Context, visit visitObject) error {
	names, err := m.List(ctx, "")
	if err != nil {
		return err
	}
	slices.Sort(names)
	for _, k := range names {
		b, err := m.Get(ctx, k)
		if err != nil {
			return err
		}
		if err = visit(k, fmt.Sprintf("%x", sha256.Sum256(b))); err != nil {
			return err
		}
	}
	return ctx.Err()
}
