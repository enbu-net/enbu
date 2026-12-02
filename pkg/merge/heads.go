package merge

// AllHeads is the next index MergeHeads passes bases when it merges every head
// at once: bases(merged, AllHeads) returns the bases the heads in merged share.
const AllHeads = -1

// MergeHeads merges concurrent heads. Up to MaxFoldHeads, it merges them one
// at a time in every order that nearer allows (FoldWith), each step against
// bases(merged, next). With more heads every order is too many, so it merges
// them all at once against bases(every head, AllHeads) (MergeWith).
func MergeHeads(heads []map[string]string, bases func(merged []int, next int) ([]map[string]string, error), nearer Nearer, choices map[string]Choice, contents Contents) (map[string]string, []Conflict, error) {
	if len(heads) <= MaxFoldHeads {
		return FoldWith(heads, bases, nearer, choices, contents)
	}
	all := make([]int, len(heads))
	for i := range all {
		all[i] = i
	}
	b, err := bases(all, AllHeads)
	if err != nil {
		return nil, nil, err
	}
	merged, conflicts := MergeWith(b, heads, choices, contents)
	return merged, conflicts, nil
}
