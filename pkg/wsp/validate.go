package wsp

import "cmp"

// validSorted checks each item and that items are sorted and unique, as
// every list of a signed object is, so one encoding stands for one value.
// what names the items in the error.
func validSorted[T cmp.Ordered](items []T, check func(T) error, what string) error {
	for i, item := range items {
		if check != nil {
			if err := check(item); err != nil {
				return invalid("%s: %v", what, err)
			}
		}
		if i > 0 && items[i-1] >= item {
			return invalid("%s must be sorted and unique", what)
		}
	}
	return nil
}
