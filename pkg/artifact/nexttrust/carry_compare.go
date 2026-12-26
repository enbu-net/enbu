package nexttrust

import (
	"crypto/sha256"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type CarryComparison uint8

const (
	CarryUnknown CarryComparison = iota
	CarryNoMatch
	CarryFaithfulSupplied
	CarryReviewedSupplied
	CarryIdenticalSupplied
	CarryUnresolved
)

type CarryBudget struct {
	MaxRecords, MaxComparisons, MaxItems, MaxBytes int
}
type carryWorkBudget struct{ comparisons, items, bytes int }

func newCarryBudget(b CarryBudget) *carryWorkBudget {
	return &carryWorkBudget{comparisons: b.MaxComparisons, items: b.MaxItems, bytes: b.MaxBytes}
}
func (b *carryWorkBudget) compare() bool {
	if b.comparisons <= 0 || b.items < 0 || b.bytes < 0 {
		return false
	}
	b.comparisons--
	return true
}
func (b *carryWorkBudget) takeItems(n int) bool {
	if n < 0 || n > b.items {
		return false
	}
	b.items -= n
	return true
}
func (b *carryWorkBudget) takeBytes(n int) bool {
	if n < 0 || n > b.bytes {
		return false
	}
	b.bytes -= n
	return true
}

func originalAuthor(c *SuppliedCommitEvidence) nextwire.DeviceID {
	if o := c.changes.Origin; o != nil {
		return o.Author
	}
	return c.author
}
func sameCommitScope(a, b *SuppliedCommitEvidence) bool {
	return a.anchor.body.Workspace == b.anchor.body.Workspace && a.anchor.body.Scope == b.anchor.body.Scope
}

// CompareSuppliedCarry checks an Authority-side comparison of the exact
// supplied origin source against the supplied Commit. The reader's
// ordinary replay never fetches or matches origin. Results classify
// supplied plaintext/identity, not verified writer continuity, actual
// decryption, approval or a certificate authorizing source removal.
func CompareSuppliedCarry(c, source *SuppliedCommitEvidence, budget CarryBudget) (CarryComparison, error) {
	return compareCarry(c, source, newCarryBudget(budget))
}

func compareCarry(c, source *SuppliedCommitEvidence, b *carryWorkBudget) (CarryComparison, error) {
	if !c.valid() || !source.valid() {
		return CarryUnknown, artifact.ErrInvalid
	}
	if !sameCommitScope(c, source) {
		return CarryUnknown, ErrLink
	}
	if !b.compare() {
		return CarryUnknown, nextwire.ErrPayloadBudget
	}
	o := c.changes.Origin
	if o == nil || o.Commit.Statement != source.ref.Statement {
		return CarryNoMatch, nil
	}
	if o.Commit != source.ref {
		return CarryUnresolved, nil
	}
	if o.Author != originalAuthor(source) {
		return CarryNoMatch, nil
	}
	if o.Reviewed {
		// Provisional conservative reconciliation: the prose says the
		// author reviews its own original signed edit. An import which the
		// source signer made for someone else does not establish this.
		// The model compares source signer; do not call ambiguous cases
		// universally invalid or silently certify them.
		if source.author != originalAuthor(source) || c.author != source.author {
			return CarryUnresolved, nil
		}
		return CarryReviewedSupplied, nil
	}
	ok, err := sameWholeChange(c.changes, source.changes, b, false)
	if err != nil {
		return CarryUnknown, err
	}
	if !ok {
		return CarryNoMatch, nil
	}
	return CarryFaithfulSupplied, nil
}

// CompareSuppliedIdenticalImports checks two ordinary imports of the
// same exact source ref and claimed original author, equal plaintext
// identities and exactly equal observed sets. Reviewed edits are never
// interchangeable. Missing actual source/authentication remains outside
// this relation; equality alone never certifies or deletes anything.
func CompareSuppliedIdenticalImports(a, c *SuppliedCommitEvidence, budget CarryBudget) (CarryComparison, error) {
	return compareIdentical(a, c, newCarryBudget(budget))
}
func compareIdentical(a, c *SuppliedCommitEvidence, b *carryWorkBudget) (CarryComparison, error) {
	if !a.valid() || !c.valid() {
		return CarryUnknown, artifact.ErrInvalid
	}
	if !sameCommitScope(a, c) {
		return CarryUnknown, ErrLink
	}
	if !b.compare() {
		return CarryUnknown, nextwire.ErrPayloadBudget
	}
	x, y := a.changes.Origin, c.changes.Origin
	if a.ref.Statement == c.ref.Statement || x == nil || y == nil || x.Reviewed || y.Reviewed || x.Commit != y.Commit || x.Author != y.Author {
		return CarryNoMatch, nil
	}
	ok, err := sameWholeChange(a.changes, c.changes, b, true)
	if err != nil {
		return CarryUnknown, err
	}
	if !ok {
		return CarryNoMatch, nil
	}
	return CarryIdenticalSupplied, nil
}

func sameWholeChange(a, c *nextwire.ChangesPayload, b *carryWorkBudget, equalObserved bool) (bool, error) {
	if len(a.Edits) != len(c.Edits) {
		return false, nil
	}
	if !b.takeItems(len(a.Edits)) || !b.takeItems(len(c.Edits)) {
		return false, nextwire.ErrPayloadBudget
	}
	byArtifact := make(map[nextwire.ArtifactID]*nextwire.Edit, len(c.Edits))
	for i := range c.Edits {
		e := &c.Edits[i]
		byArtifact[e.Artifact] = e
	}
	for i := range a.Edits {
		x := &a.Edits[i]
		y := byArtifact[x.Artifact]
		if y == nil {
			return false, nil
		}
		ok, err := sameEditIdentity(x, y, b, equalObserved)
		if err != nil || !ok {
			return ok, err
		}
	}
	return true, nil
}
func sameEditIdentity(a, c *nextwire.Edit, b *carryWorkBudget, equalObserved bool) (bool, error) {
	if equalObserved && len(a.Observed) != len(c.Observed) || len(a.Observed) > len(c.Observed) {
		return false, nil
	}
	if !b.takeItems(len(a.Observed)) || !b.takeItems(len(c.Observed)) {
		return false, nextwire.ErrPayloadBudget
	}
	known := make(map[nextwire.VersionID]bool, len(c.Observed))
	for _, v := range c.Observed {
		known[v] = true
	}
	for _, v := range a.Observed {
		if !known[v] {
			return false, nil
		}
	}
	if a.Value == nil || c.Value == nil {
		return a.Value == nil && c.Value == nil, nil
	}
	if !chargeIdentity(a.Value, b) || !chargeIdentity(c.Value, b) {
		return false, nextwire.ErrPayloadBudget
	}
	m, n := &a.Value.Metadata, &c.Value.Metadata
	if m.Name != n.Name || m.MediaType != n.MediaType || m.Merge != n.Merge || !slices.Equal(m.Tags, n.Tags) || !maps.Equal(m.Annotations, n.Annotations) {
		return false, nil
	}
	return materialIdentity(&a.Value.Material) == materialIdentity(&c.Value.Material), nil
}
func chargeIdentity(v *nextwire.ArtifactValue, b *carryWorkBudget) bool {
	m := &v.Metadata
	if !b.takeBytes(len(m.Name)) || !b.takeBytes(len(m.MediaType)) || !b.takeItems(len(m.Tags)) || !b.takeItems(len(m.Annotations)) {
		return false
	}
	for _, t := range m.Tags {
		if !b.takeBytes(len(t)) {
			return false
		}
	}
	for k, v := range m.Annotations {
		if !b.takeBytes(len(k)) || !b.takeBytes(len(v)) {
			return false
		}
	}
	// Blob identity reads only the already supplied size/digest, not the
	// DEK or chunks. Charge inline hashing input and fixed digest work.
	if v.Material.Blob != nil {
		return b.takeBytes(32)
	}
	return b.takeBytes(len(v.Material.Inline))
}

type plaintextIdentity struct {
	size   uint64
	digest nextwire.Digest
}

func materialIdentity(m *nextwire.ArtifactMaterial) plaintextIdentity {
	if m.Blob != nil {
		return plaintextIdentity{size: m.Blob.Size, digest: m.Blob.SHA256}
	}
	return plaintextIdentity{size: uint64(len(m.Inline)), digest: sha256.Sum256(m.Inline)}
}
