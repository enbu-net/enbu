package protocol

import "slices"

// Revisions is the part of a resource's revision graph that TrustedHeads
// walks: what storage lists as heads, the parents of each revision that
// storage still holds, and which revisions descend from which.
type Revisions struct {
	Heads []string
	// Parents lists the parents of a revision that storage still holds.
	Parents func(rev string) []string
	// Covers reports whether rev is a strict descendant of ancestor.
	Covers func(rev, ancestor string) bool
}

// TrustedHeads picks the revisions a device reads as current. A head it
// trusts is one; one it does not is set aside and its parents stand in for
// it, so a revision anyone with storage access published neither injects
// content nor blocks reading. A stand-in another picked revision descends
// from adds nothing and is left out. The result is sorted.
func TrustedHeads(g Revisions, trusted func(rev string) bool) []string {
	var picked []string
	seen := map[string]bool{}
	queue := slices.Clone(g.Heads)
	for len(queue) > 0 {
		rev := queue[0]
		queue = queue[1:]
		if seen[rev] {
			continue
		}
		seen[rev] = true
		if trusted(rev) {
			picked = append(picked, rev)
			continue
		}
		queue = append(queue, g.Parents(rev)...)
	}
	out := picked[:0:0]
	for _, rev := range picked {
		if !slices.ContainsFunc(picked, func(other string) bool { return other != rev && g.Covers(other, rev) }) {
			out = append(out, rev)
		}
	}
	slices.Sort(out)
	return out
}
