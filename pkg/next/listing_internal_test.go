package next

import (
	"bytes"
	"errors"
	"testing"
)

func TestListingCacheLimit(t *testing.T) {
	t.Parallel()
	cache := listingCache{size: listingBytes - 1, pages: map[ID][]byte{}}
	p := []byte{2, 3}
	cache.keep(ID{1}, p)
	if len(cache.pages) != 0 {
		t.Fatal("exceeded byte budget")
	}
	cache.keep(ID{2}, p[:1])
	p[0] ^= 1
	if cache.size != listingBytes || cache.pages[ID{2}][0] != 2 {
		t.Fatal("retained a borrowed buffer")
	}
}

func TestListingChecksDigestAndAssociatedData(t *testing.T) {
	t.Parallel()
	r := &pageStore{pages: map[string][]byte{}}
	c := &Client{remote: r}
	v := seedIndex(t, 650)
	defer v.close()
	if err := c.writePages(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	c.prepareListing(v)
	r.reads = 0
	read := func(k string, id ID) error {
		t.Helper()
		u := emptyView(v.scope)
		defer u.close()
		u.key = bytes.Clone(v.key)
		return c.displayLeaf(t.Context(), u, k, id)
	}
	for k, refs := range v.snap.Pages {
		id := refs[0]
		if err := read(k, id); err != nil {
			t.Fatal(err)
		}
		// Broken local bytes must be discarded and fetched again.
		c.listed.pages[id][0] ^= 1
		if err := read(k, id); err != nil || r.reads != 2 {
			t.Fatal("digest not checked", err)
		}
		// A matching digest under the wrong associated data still fails.
		if err := read(k+"0", id); !errors.Is(err, ErrInvalid) || r.reads != 2 {
			t.Fatal("skipped authenticated decryption", err)
		}
		return
	}
	t.Fatal("index is not paged")
}
