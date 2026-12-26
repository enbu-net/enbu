package nexttrust

import (
	"context"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type historicalControlOwnerForTest struct {
	first, last uint64
	size        int64
}

// HistoricalControlWitnessForTest holds only the actual previously
// verified same-term owner chain and an index of exact manifest
// descriptors. It cannot be decoded, persisted or used as authority
// for importing, approving, deleting or changing a pin.
type HistoricalControlWitnessForTest struct {
	source              *CandidateDeltaFixtureReader
	proof               *candidateScaleAuthorityReceipt
	owners              []CandidateFixtureLocator
	index               map[nextwire.ObjectID]historicalControlOwnerForTest
	entries, maxEntries int
}

func (w *HistoricalControlWitnessForTest) observe(id nextwire.ObjectID, size int64, ordinal uint64) error {
	if id == (nextwire.ObjectID{}) || size <= 0 || ordinal >= uint64(len(w.owners)) {
		return ErrReference
	}
	if w.entries >= w.maxEntries {
		return nextwire.ErrPayloadBudget
	}
	if old, ok := w.index[id]; ok {
		// Identical content may occur in distinct exact immutable roots.
		// Same digest must have one size; record ordered occurrences,
		// deterministically select the first owner, never fall back.
		if old.size != size || old.last >= ordinal {
			return ErrReference
		}
		old.last = ordinal
		w.index[id] = old
	} else {
		w.index[id] = historicalControlOwnerForTest{first: ordinal, last: ordinal, size: size}
	}
	w.entries++
	return nil
}

func (w *HistoricalControlWitnessForTest) ownerAt(id nextwire.ObjectID, target uint64) (CandidateFixtureLocator, error) {
	if w == nil || target >= uint64(len(w.owners)) {
		return CandidateFixtureLocator{}, ErrReference
	}
	x, ok := w.index[id]
	if !ok || x.first > target {
		return CandidateFixtureLocator{}, ErrReference
	}
	return w.owners[x.first], nil
}

// BuildHistoricalControlWitnessForTest is an explicit one-time audit
// of already-known permanent owners, not normal reader discovery. Every
// Anchor record is fetched and checked, every manifest is independently
// hash/descriptor checked. Other objects are not fetched here, so their
// current liveness is not claimed; a selected lookup must fetch them.
func BuildHistoricalControlWitnessForTest(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, b CandidateFixtureBudget, maxEntries int) (*HistoricalControlWitnessForTest, error) {
	if source == nil || initial == nil || !current.valid() || maxEntries <= 0 || maxEntries > 1<<20 {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*HistoricalControlWitnessForTest, error) {
		p := current.proof
		base, err := source.openScaleOperation(p, nil)
		if err != nil {
			return nil, err
		}
		t, err := checkHistoricalInitialForTest(ctx, base, initial, p, b)
		if err != nil {
			return nil, err
		}
		session := candidateExactOCISession(base)
		if session == nil {
			return nil, artifact.ErrInvalid
		}
		w := &HistoricalControlWitnessForTest{source: source, proof: p, owners: slices.Clone(p.owners), index: make(map[nextwire.ObjectID]historicalControlOwnerForTest), maxEntries: maxEntries}
		for i := range w.owners {
			owner := &w.owners[i]
			if _, err = readHistoricalAnchorForTest(ctx, session, t, p, uint64(i), b); err != nil {
				return nil, err
			}
			descriptors, err := session.candidateManifestDescriptors(ctx, owner)
			if err != nil {
				return nil, err
			}
			for id, d := range descriptors {
				if err = w.observe(id, d.Size, uint64(i)); err != nil {
					return nil, err
				}
			}
		}
		return w, nil
	})
}

func checkHistoricalInitialForTest(ctx context.Context, reader candidateObjectReader, initial *CandidateFixtureInput, p *candidateScaleAuthorityReceipt, b CandidateFixtureBudget) (*candidateInitialTrust, error) {
	if !p.valid() || initial.PathMode != p.pathMode || initial.Device != p.value.Device {
		return nil, ErrCandidatePinIdentity
	}
	t, err := checkCandidateInitialTrust(ctx, reader, initial, b)
	if err != nil {
		return nil, err
	}
	if t.anchor.ref != p.anchors[0] || t.grant.ref != p.value.Grant || t.grant.root.ref != p.value.Root || t.device != p.value.Device || t.grant.body.Authority != t.device {
		return nil, ErrCandidatePinIdentity
	}
	return t, nil
}

func readHistoricalAnchorForTest(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, p *candidateScaleAuthorityReceipt, ordinal uint64, b CandidateFixtureBudget) (*AnchorProof, error) {
	if ordinal >= uint64(len(p.anchors)) {
		return nil, ErrReference
	}
	loc := &p.owners[ordinal]
	raw, err := candidateRecord(ctx, reader, loc, CandidateFixtureAnchorControl, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	a, err := CheckAnchor(t.grant, p.anchors[ordinal], raw, t.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if a.ref != loc.Owner || a.body.Seq != ordinal || !sameTerm(a, p.verified[p.anchors[ordinal]]) {
		return nil, ErrCandidatePinIdentity
	}
	if ordinal == 0 {
		if a.body.Previous != nil {
			return nil, ErrLink
		}
	} else if a.body.Previous == nil || *a.body.Previous != p.anchors[ordinal-1] {
		return nil, ErrLink
	}
	return a, nil
}

// Only the one exact selected historical Anchor's control reads can use
// this witness. Direct current/new roots, data/coverage/Snapshot lookup,
// and ambient repository search have no route in this reader.
type historicalControlReaderForTest struct {
	witness *HistoricalControlWitnessForTest
	reader  candidateObjectReader
	target  uint64
}

func (r *historicalControlReaderForTest) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, maxBytes int) ([]byte, error) {
	selected := r.witness.owners[r.target]
	if loc == nil || *loc != selected {
		return nil, ErrReference
	}
	owner := selected
	if id != selected.Owner.Object {
		var err error
		owner, err = r.witness.ownerAt(id, r.target)
		if err != nil {
			return nil, err
		}
	}
	return r.reader.Get(ctx, &owner, id, maxBytes)
}
func (r *historicalControlReaderForTest) candidateCanBatch() bool {
	b, ok := r.reader.(candidateBatchObjectReader)
	return ok && b.candidateCanBatch()
}
func (r *historicalControlReaderForTest) candidateBatch(ctx context.Context, loc *CandidateFixtureLocator, ids []nextwire.ObjectID, maxBytes int) ([][]byte, error) {
	if !r.candidateCanBatch() {
		return nil, ErrHandoverUnsupported
	}
	return candidateParallelObjects(ctx, r, loc, ids, maxBytes)
}

type HistoricalControlRoleForTest struct {
	Sequence uint64
	Writer   bool
}

// ObserveHistoricalControlRoleForTest verifies one known historical
// active device/role from actual retained control bytes, with no old
// Snapshot/Coverage dependency and no claims about present membership
// or uninterrupted writer rights. A failed lookup is unresolved.
func ObserveHistoricalControlRoleForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, anchor nextwire.RecordRef, device nextwire.DeviceID, b CandidateFixtureBudget) (*HistoricalControlRoleForTest, error) {
	evidence, err := readHistoricalRoleEvidenceForTest(ctx, source, w, initial, current, anchor, device, b)
	if err != nil {
		return nil, err
	}
	return &evidence.role, nil
}

type historicalRoleEvidenceForTest struct {
	role     HistoricalControlRoleForTest
	person   nextwire.PersonID
	approval nextwire.ApprovalID
}

func readHistoricalRoleEvidenceForTest(ctx context.Context, source *CandidateDeltaFixtureReader, w *HistoricalControlWitnessForTest, initial *CandidateFixtureInput, current *CandidateScaleAuthorityReceipt, anchor nextwire.RecordRef, device nextwire.DeviceID, b CandidateFixtureBudget) (*historicalRoleEvidenceForTest, error) {
	if w == nil || source == nil || initial == nil || !current.valid() || w.source != source || w.proof != current.proof || device == (nextwire.DeviceID{}) {
		return nil, ErrCandidatePinIdentity
	}
	p := current.proof
	i := slices.Index(p.anchors, anchor)
	if i < 0 || !slices.Equal(w.owners, p.owners) {
		return nil, ErrCandidatePinLink
	}
	return secretmem.Run(func() (*historicalRoleEvidenceForTest, error) {
		base, err := source.openScaleOperation(p, nil)
		if err != nil {
			return nil, err
		}
		t, err := checkHistoricalInitialForTest(ctx, base, initial, p, b)
		if err != nil {
			return nil, err
		}
		session := candidateExactOCISession(base)
		if session == nil {
			return nil, artifact.ErrInvalid
		}
		// Revalidate actual current pin record and historical target in
		// this fresh operation; the directory grants no freshness.
		if _, err = readHistoricalAnchorForTest(ctx, session, t, p, p.value.Sequence, b); err != nil {
			return nil, err
		}
		a, err := readHistoricalAnchorForTest(ctx, session, t, p, uint64(i), b)
		if err != nil {
			return nil, err
		}
		historical := &historicalControlReaderForTest{witness: w, reader: session, target: uint64(i)}
		trust := candidateTransitionTrust(t, a, &w.owners[i], t.device)
		var scope *candidateAuthenticatedScope
		if i == 0 {
			scope, err = candidateOpenScope(ctx, historical, trust, initial.Identity, b)
		} else {
			scope, err = candidateOpenTransitionScope(ctx, historical, trust, initial.Identity, b)
		}
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role, err := scope.roleFor(ctx, historical, device, nil, b)
		if err != nil {
			return nil, err
		}
		for _, member := range role.person.Devices {
			if member.Device == device && member.State == nextwire.ActiveDevice {
				return &historicalRoleEvidenceForTest{role: HistoricalControlRoleForTest{Sequence: uint64(i), Writer: slices.Contains(role.person.Rights, nextwire.WriteRight)}, person: role.person.ID, approval: member.Approval}, nil
			}
		}
		return nil, artifact.ErrAuthority
	})
}
func TestHistoricalControlOwnerWitnessRules(t *testing.T) {
	t.Parallel()
	a, b := nextwire.ObjectID{1}, nextwire.ObjectID{2}
	w := &HistoricalControlWitnessForTest{owners: []CandidateFixtureLocator{{Root: CandidateFixtureRootID{1}}, {Root: CandidateFixtureRootID{2}}, {Root: CandidateFixtureRootID{3}}}, index: make(map[nextwire.ObjectID]historicalControlOwnerForTest), maxEntries: 3}
	if e := w.observe(a, 5, 0); e != nil {
		t.Fatal(e)
	}
	if e := w.observe(a, 5, 2); e != nil {
		t.Fatal(e)
	}
	if e := w.observe(a, 6, 2); e == nil {
		t.Fatal("conflicting duplicate accepted")
	}
	if e := w.observe(a, 5, 2); e == nil {
		t.Fatal("same owner duplicate accepted")
	}
	if e := w.observe(b, 9, 2); e != nil {
		t.Fatal(e)
	}
	if owner, e := w.ownerAt(a, 2); e != nil || owner != w.owners[0] {
		t.Fatal("not first owner", e)
	}
	if _, e := w.ownerAt(b, 1); e == nil {
		t.Fatal("future owner accepted")
	}
	if _, e := w.ownerAt(a, 3); e == nil {
		t.Fatal("unknown target accepted")
	}
	if e := w.observe(nextwire.ObjectID{3}, 7, 2); e == nil {
		t.Fatal("over budget accepted")
	}
}
