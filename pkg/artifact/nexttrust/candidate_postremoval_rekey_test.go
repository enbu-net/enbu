package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateActualAuthoredPostRemovalRekeyLocalOCI(t *testing.T) {
	t.Parallel()
	f := buildActualRemovalAuthor(t)
	a := f.promotion.admission
	ctx := t.Context()
	owner := a.first.device.signer
	cut, err := nextrepo.PrepareCandidateReaderRemoval(ctx, f.source, &f.request, owner, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	all := append(append([]nexttrust.CandidateFixtureBundle{}, f.bundles...), cut.Bundles...)
	budget := nexttrust.CandidateFixtureReaderBudget{MaxRoots: 20, MaxObjects: 200, MaxBytes: 64 << 20}
	source, _, err := nexttrust.BuildCandidateFixtureReader(all, budget)
	if err != nil {
		t.Fatal(err)
	}
	post := nexttrust.CandidateAfterRemovalInput{Request: f.request, Removal: cut.Cut}
	data := []byte("post-removal synthetic edit")
	req := &nexttrust.CandidateCreationInput{Metadata: nextwire.Metadata{Name: "new synthetic value", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: data}
	cb := nexttrust.CandidateCreationBudget(a.first.budget)
	if got, err := nextrepo.PrepareCandidatePostRemovalCreation(ctx, source, &post, a.participant.signer, req, cb); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	creation, err := nextrepo.PrepareCandidatePostRemovalCreation(ctx, source, &post, owner, req, cb)
	if err != nil {
		t.Fatal(err)
	}
	all = append(all, creation.Bundle)
	source, _, err = nexttrust.BuildCandidateFixtureReader(all, budget)
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateRemovalRekeyInput{Context: post, NewCommit: creation.Locator}
	badBudget := a.first.budget
	badBudget.MaxChunks = 1
	if got, err := nextrepo.PrepareCandidateRemovalRekey(ctx, source, &in, owner, badBudget); got != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(got, err)
	}
	bad := in
	bad.NewCommit = a.first.creation.Locator
	if got, err := nextrepo.PrepareCandidateRemovalRekey(ctx, source, &bad, owner, a.first.budget); got != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(got, err)
	}
	rekey, err := nextrepo.PrepareCandidateRemovalRekey(ctx, source, &in, owner, a.first.budget)
	if err != nil {
		t.Fatal(err)
	}
	oldObjects, newObjects := cut.Bundles[1].Objects, rekey.Bundles[1].Objects
	if len(oldObjects) != 5 || len(newObjects) != 6 || !bytes.Equal(oldObjects[2], newObjects[2]) {
		t.Fatal("history/chunk count")
	}
	for _, x := range oldObjects[3:] {
		for _, y := range newObjects[4:] {
			if bytes.Equal(x, y) {
				t.Fatal("old ciphertext reused")
			}
		}
	}
	all = append(all, rekey.Bundles...)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(all, budget)
	if err != nil {
		t.Fatal(err)
	}
	check := &nexttrust.CandidateAuthoredRekeyInput{Request: in, Cut: rekey.Cut, RemovedIdentity: a.input.ParticipantIdentity}
	got, err := nexttrust.CheckCandidateAuthoredRekey(ctx, source, check, a.first.budget.Fixture)
	checkActualPostRemovalRekey(t, a, creation, data, got, err)
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(20, nextfixtureoci.ReuseUploadedBlobInOperation)
	bind := make([]nexttrust.CandidateOCIRootBinding, 0, 20)
	for i, order := range [][]int{{0, 1, 2, 3, 4, 5, 6}, {8, 9, 7}, {11, 12, 10}, {14, 15, 13}, {16}, {18, 19, 17}} {
		bs := make([]nexttrust.CandidateFixtureBundle, 0, len(order))
		ll := make([]nexttrust.CandidateFixtureLocator, 0, len(order))
		for _, j := range order {
			bs = append(bs, all[j])
			ll = append(ll, locs[j])
		}
		v, err := pub.Publish(ctx, bs, ll, pb)
		if err != nil {
			t.Fatal(i, err)
		}
		bind = append(bind, v.Bindings...)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bind, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	got, err = nexttrust.CheckCandidateAuthoredRekey(ctx, reader, check, a.first.budget.Fixture)
	checkActualPostRemovalRekey(t, a, creation, data, got, err)
	c := r.publicationCounts()
	m, n, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	t.Logf("actual post-removal input + rekey of %d bytes over %d chunks: HEAD=%d POST=%d blobPUT=%d manifestPUT=%d GET manifest=%d blob=%d", len(a.first.data), got.Reencrypted.FetchedChunks, c.heads, c.posts, c.blobPuts, c.manifestPuts, m, n)
}
func checkActualPostRemovalRekey(t *testing.T, a *authoredAdmissionFixture, creation *nexttrust.CandidateCreationPlan, data []byte, got *nexttrust.CandidateAuthoredRekeyObservation, err error) {
	t.Helper()
	if err != nil || got == nil || !got.NewChangesDenied || !got.OldDEKDenied || got.NewVersion != creation.Version || got.NewDigest != nextwire.Digest(sha256.Sum256(data)) || got.History.Sequence != 4 || got.History.Commit != creation.Commit.Statement || got.Reencrypted.Version != a.first.creation.Version || got.Reencrypted.FetchedChunks != 2 || got.Reencrypted.Digest != nextwire.Digest(sha256.Sum256(a.first.data)) {
		t.Fatal(got, err)
	}
	checkActualImmediateRemoval(t, a, &got.Removal, nil)
}
