package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

type memberWriterCountingSigner struct {
	signing.Signer
	calls int
}

func (s *memberWriterCountingSigner) Sign(domain string, body []byte) ([]byte, error) {
	s.calls++
	return s.Signer.Sign(domain, body)
}
func memberWriterAccess(t *testing.T, x *genericMembershipFixture, m *genericMember) nexttrust.CandidateMemberWriterInput {
	t.Helper()
	public := x.f.input.Initial
	public.Identity = nil
	pin, e := x.prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	return nexttrust.CandidateMemberWriterInput{Initial: public, Receipt: x.prior, Expected: pin, Device: m.device.id, Identity: m.identity}
}
func memberWriterReq(name string, data []byte, blob bool) *nexttrust.CandidateCreationInput {
	return &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: name, MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data, Blob: blob}
}
func memberWriterCreate(name string, data []byte, blob bool) nexttrust.CandidateMemberEdit {
	return nexttrust.CandidateMemberEdit{Kind: nexttrust.CandidateMemberCreate, Value: memberWriterReq(name, data, blob)}
}
func memberWriterReplace(v nextwire.VersionID, name string, data []byte, blob bool) nexttrust.CandidateMemberEdit {
	return nexttrust.CandidateMemberEdit{Kind: nexttrust.CandidateMemberReplace, Artifact: v.Artifact, Observed: []nextwire.VersionID{v}, Value: memberWriterReq(name, data, blob)}
}
func memberWriterDelete(v nextwire.VersionID) nexttrust.CandidateMemberEdit {
	return nexttrust.CandidateMemberEdit{Kind: nexttrust.CandidateMemberDelete, Artifact: v.Artifact, Observed: []nextwire.VersionID{v}}
}

func memberWriterPrepare(t *testing.T, x *genericMembershipFixture, in *nexttrust.CandidateMemberWriterInput, s *memberWriterCountingSigner, b nexttrust.CandidateCreationBudget) *nexttrust.CandidateMemberCommitPlan {
	t.Helper()
	roots := append(x.currentLocs(), in.Selected...)
	reader := x.localReader(t, roots)
	writes := x.registry.publicationCounts()
	before := s.calls
	plan, e := nextrepo.PrepareCandidateMemberCommit(t.Context(), reader, in, s, b)
	if e != nil || plan == nil || s.calls != before+1 || x.registry.publicationCounts() != writes {
		t.Fatal("writer plan", e)
	}
	return plan
}
func memberWriterReject(t *testing.T, x *genericMembershipFixture, in *nexttrust.CandidateMemberWriterInput, s *memberWriterCountingSigner, b nexttrust.CandidateCreationBudget, want error) {
	t.Helper()
	reader := x.localReader(t, append(x.currentLocs(), in.Selected...))
	writes := x.registry.publicationCounts()
	before := s.calls
	plan, e := nextrepo.PrepareCandidateMemberCommit(t.Context(), reader, in, s, b)
	if plan != nil || e == nil || want != nil && !errors.Is(e, want) || s.calls != before || x.registry.publicationCounts() != writes {
		t.Fatal("wrong member request accepted/signed/wrote", e)
	}
}

func TestCandidatePromotedMemberActualDirectWriter(t *testing.T) {
	t.Parallel()
	x := newGenericMembershipFixture(t)
	ctx := t.Context()
	reader := x.newMember(t, 41)
	writer := x.newMember(t, 42)
	admit := func(m *genericMember, commits []nexttrust.CandidateFixtureLocator, generation uint64) {
		plan := x.apply(t, &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipReaderAdmission, Participant: m.join.Device, Join: &nexttrust.CandidateReaderApproval{Join: m.join.Locator, ExpectedDevice: m.join.Device, ExpectedNonce: m.join.Nonce, Name: "synthetic member"}, Commits: commits}, generation)
		m.approval = plan.NewApproval
	}
	admit(reader, []nexttrust.CandidateFixtureLocator{x.f.creation.Locator}, 2)
	admit(writer, nil, 3)
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	b.MaxChunks = 4
	b.Fixture.Material.MaxRequests = 4
	b.Fixture.Material.MaxChunks = 8
	ws := &memberWriterCountingSigner{Signer: writer.device.signer}
	rs := &memberWriterCountingSigner{Signer: reader.device.signer}
	denied := memberWriterAccess(t, x, writer)
	denied.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("reader denied", []byte("x"), false)}
	memberWriterReject(t, x, &denied, ws, b, artifact.ErrAuthority)
	x.apply(t, &nexttrust.CandidateMembershipChange{Mode: nexttrust.CandidateMembershipWriterPromotion, Participant: writer.join.Device, ExpectedApproval: writer.approval}, 3)
	current := memberWriterAccess(t, x, writer)
	current.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("ordinary direct B", bytes.Repeat([]byte{0x53}, 8193), true), memberWriterCreate("ordinary direct C", []byte("C"), false)}
	stale := denied
	stale.Expected = current.Expected
	memberWriterReject(t, x, &stale, ws, b, nexttrust.ErrCandidatePinIdentity)
	foreign := current
	foreign.Expected.Workspace[0] ^= 1
	memberWriterReject(t, x, &foreign, ws, b, nexttrust.ErrCandidatePinIdentity)
	foreign = current
	foreign.Initial.Genesis.Statement[0] ^= 1
	memberWriterReject(t, x, &foreign, ws, b, artifact.ErrInvalid)
	wrongRecipient := current
	wrongRecipient.Identity = reader.identity
	memberWriterReject(t, x, &wrongRecipient, ws, b, nil)
	memberWriterReject(t, x, &current, rs, b, artifact.ErrAuthority)
	readOnly := memberWriterAccess(t, x, reader)
	readOnly.Edits = current.Edits
	memberWriterReject(t, x, &readOnly, rs, b, artifact.ErrAuthority)
	badFormat := current
	badFormat.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("unsupported merge", []byte("x"), false)}
	badFormat.Edits[0].Value.Metadata.Merge = nextwire.MergeText
	memberWriterReject(t, x, &badFormat, ws, b, nexttrust.ErrHandoverUnsupported)
	tiny := b
	tiny.MaxPlanBytes = 128
	memberWriterReject(t, x, &current, ws, tiny, nextwire.ErrPayloadBudget)
	tiny = b
	tiny.MaxPlanBytes = 1024
	brief := current
	brief.Edits = []nexttrust.CandidateMemberEdit{memberWriterCreate("reserved record budget", []byte("x"), false)}
	memberWriterReject(t, x, &brief, ws, tiny, nextwire.ErrPayloadBudget)

	priorState, e := x.pin.Read(ctx)
	if e != nil {
		t.Fatal(e)
	}
	first := memberWriterPrepare(t, x, &current, ws, b)
	if len(first.Versions) != 2 || first.Versions[0].Artifact == first.Versions[1].Artifact || len(first.Bundle.Objects) != 3 {
		t.Fatal("source plan shape")
	}
	for _, raw := range first.Bundle.Objects {
		if bytes.Contains(raw, []byte("ordinary direct B")) {
			t.Fatal("metadata plaintext")
		}
	}
	x.publish(t, []nexttrust.CandidateFixtureBundle{first.Bundle}, []nexttrust.CandidateFixtureLocator{first.Locator})
	second := current
	second.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	second.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(x.f.creation.Version, "updated old A", []byte("new A"), false), memberWriterDelete(first.Versions[0]), memberWriterCreate("ordinary direct D", []byte{0x00, 0xff, 0x14}, false)}
	unknown := second
	unknown.Selected = nil
	memberWriterReject(t, x, &unknown, ws, b, nexttrust.ErrCandidateMemberWriterBase)
	oldSource := second
	oldSource.Selected = append(slices.Clone(second.Selected), x.f.creation.Locator)
	memberWriterReject(t, x, &oldSource, ws, b, nexttrust.ErrReference)
	duplicate := second
	duplicate.Edits = append(slices.Clone(second.Edits), second.Edits[0])
	memberWriterReject(t, x, &duplicate, ws, b, artifact.ErrInvalid)
	small := b
	small.Fixture.Material.MaxRequests = 1
	memberWriterReject(t, x, &second, ws, small, nextwire.ErrPayloadBudget)
	small = b
	small.Fixture.Replay.MaxCommits = 1
	memberWriterReject(t, x, &second, ws, small, nextwire.ErrPayloadBudget)
	small = b
	small.Fixture.Replay.MaxVersions = 5 // initial1 + selected2 + new3 won't fit
	memberWriterReject(t, x, &second, ws, small, nextwire.ErrPayloadBudget)
	small = b
	small.Fixture.Replay.MaxDependencies = 1 // new replace+delete require two
	memberWriterReject(t, x, &second, ws, small, nextwire.ErrPayloadBudget)

	// Alternate exact OCI root with actual signed Commit and Changes but
	// its B chunk absent despite the blob being available globally.
	badBundle := first.Bundle
	badBundle.Objects = slices.Clone(badBundle.Objects[:2])
	_, badLocs, e := nexttrust.BuildCandidateFixtureReader([]nexttrust.CandidateFixtureBundle{badBundle}, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 3, MaxBytes: 16 << 20})
	if e != nil {
		t.Fatal(e)
	}
	x.publish(t, []nexttrust.CandidateFixtureBundle{badBundle}, badLocs)
	missing := second
	missing.Selected = badLocs
	memberWriterReject(t, x, &missing, ws, b, nil)
	// Descriptor-selected actual blob body corrupt; no partial plan/sign.
	path := fmt.Sprintf("/v2/%s/blobs/sha256:%x", testDataRepo, sha256.Sum256(first.Bundle.Objects[2]))
	r := x.registry
	r.mu.Lock()
	saved, ok := r.responses[path]
	if ok {
		bad := saved
		bad.body = bytes.Clone(saved.body)
		bad.body[0] ^= 1
		r.responses[path] = bad
	}
	r.mu.Unlock()
	if !ok {
		t.Fatal("synthetic chunk path missing")
	}
	func() {
		defer func() { r.mu.Lock(); r.responses[path] = saved; r.mu.Unlock() }()
		memberWriterReject(t, x, &second, ws, b, nil)
	}()
	badSigned, e := nexttrust.PrepareBadMemberMaterialForTest(ctx, x.localReader(t, x.currentLocs()), &current, writer.device.signer, memberWriterReq("synthetic signed bad DEK or digest", []byte("synthetic binary"), true), b)
	if e != nil || len(badSigned) != 2 {
		t.Fatal("actual signed bad material fixtures", e)
	}
	for _, bad := range badSigned {
		x.publish(t, []nexttrust.CandidateFixtureBundle{bad.Bundle}, []nexttrust.CandidateFixtureLocator{bad.Locator})
		invalid := current
		invalid.Selected = []nexttrust.CandidateFixtureLocator{bad.Locator}
		invalid.Edits = []nexttrust.CandidateMemberEdit{memberWriterDelete(bad.Versions[0])}
		var want error
		if bad.Kind == nexttrust.HistoricalMaterialWrongDigestForTest {
			want = nexttrust.ErrCandidateMaterialDigest
		}
		memberWriterReject(t, x, &invalid, ws, b, want)
	}
	m0, b0, _ := r.counts()
	next := memberWriterPrepare(t, x, &second, ws, b)
	m1, b1, _ := r.counts()
	t.Logf("actual promoted member whole three-edit author GET%d/%d; one signer call, no publication", m1-m0, b1-b0)
	x.publish(t, []nexttrust.CandidateFixtureBundle{next.Bundle}, []nexttrust.CandidateFixtureLocator{next.Locator})
	other := memberWriterAccess(t, x, reader)
	other.Selected = []nexttrust.CandidateFixtureLocator{next.Locator, first.Locator}
	want := []nextwire.VersionID{next.Versions[0], first.Versions[1], next.Versions[2]}
	values := [][]byte{[]byte("new A"), []byte("C"), {0x00, 0xff, 0x14}}
	out, e := nexttrust.InspectMemberDirectReplayForTest(ctx, x.localReader(t, append(x.currentLocs(), other.Selected...)), &other, want, b.Fixture)
	if e != nil || out == nil || len(out.Applied) != 2 || len(out.Records) != 2 || len(out.Live) != 3 || len(out.Tombstones) != 1 || out.Tombstones[0] != next.Versions[1] || len(out.Material) != 3 {
		t.Fatal("independent reader whole replay", e)
	}
	for i, m := range out.Material {
		if m.Version != want[i] || m.Digest != nextwire.Digest(sha256.Sum256(values[i])) || m.VerifiedBytes != uint64(len(values[i])) {
			t.Fatal("independent exact material", i)
		}
	}
	rec := out.Records[0]
	if rec.Statement != next.Commit.Statement || rec.Author != writer.device.id || len(rec.Edits) != 3 || !slices.Equal(rec.Edits[0].Observed, []nextwire.VersionID{x.f.creation.Version}) || rec.Edits[0].Created || rec.Edits[0].Deleted || !rec.Edits[1].Deleted || !slices.Equal(rec.Edits[1].Observed, []nextwire.VersionID{first.Versions[0]}) || !rec.Edits[2].Created || len(rec.Edits[2].Observed) != 0 {
		t.Fatal("independent signed author/edit order", rec)
	}
	// Two genuine concurrent replacements of C from the same exact
	// selected base. Neither is silently inferred to be the winner.
	branch := current
	branch.Selected = []nexttrust.CandidateFixtureLocator{first.Locator}
	branch.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(first.Versions[1], "C1", []byte("C1"), false)}
	c1 := memberWriterPrepare(t, x, &branch, ws, b)
	branch.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(first.Versions[1], "C2", []byte("C2"), false)}
	c2 := memberWriterPrepare(t, x, &branch, ws, b)
	x.publish(t, []nexttrust.CandidateFixtureBundle{c1.Bundle, c2.Bundle}, []nexttrust.CandidateFixtureLocator{c1.Locator, c2.Locator})
	branch.Selected = []nexttrust.CandidateFixtureLocator{first.Locator, c1.Locator}
	memberWriterReject(t, x, &branch, ws, b, nexttrust.ErrCandidateMemberWriterBase)
	branch.Selected = append(branch.Selected, c2.Locator)
	branch.Edits = []nexttrust.CandidateMemberEdit{memberWriterReplace(c1.Versions[0], "ambiguous C", []byte("x"), false)}
	memberWriterReject(t, x, &branch, ws, b, nexttrust.ErrCandidateMemberWriterBase)
	after, e := x.pin.Read(ctx)
	if e != nil || after == nil || *after != *priorState {
		t.Fatal("writer author/replay mutated pin", e)
	}
	if _, e = x.pin.ReadIssuance(ctx); !errors.Is(e, nextpinlocal.ErrNoCandidateIssuance) {
		t.Fatal("writer created outbox", e)
	}
}
