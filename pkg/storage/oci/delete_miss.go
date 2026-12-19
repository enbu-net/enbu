package oci

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"oras.land/oras-go/v2/errdef"
)

var errReadOneTagPage = errors.New("verified first tag page")

// A Packages API miss may also mean a shifted listing or an obscured
// permission failure. Only an independently observed OCI tag absence backed
// by a currently readable repository may count as already absent.
func (s ociStore) confirmMissingDeleteTag(ctx context.Context, name string, missing error) error {
	_, err := s.repo.Resolve(ctx, name)
	switch {
	case err == nil:
		return fmt.Errorf("could not confirm deletion of %s: tag still exists", name)
	case !errors.Is(err, errdef.ErrNotFound):
		return fmt.Errorf("could not confirm deletion of %s: tag lookup: %w", name, err)
	}

	err = s.repo.Tags(ctx, "", func(tags []string) error {
		if slices.Contains(tags, name) {
			return fmt.Errorf("could not confirm deletion of %s: tag still listed", name)
		}
		// The callback runs only after a successful, decoded repository
		// response. Do not follow the link: this reading proves access,
		// not absence by pagination.
		return errReadOneTagPage
	})
	if errors.Is(err, errReadOneTagPage) {
		s.listing.Deleted(name)
		return missing
	}
	if err == nil {
		return fmt.Errorf("could not confirm deletion of %s: no readable tag page", name)
	}
	return fmt.Errorf("could not confirm deletion of %s: repository listing: %w", name, err)
}
