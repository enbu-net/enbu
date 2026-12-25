package nexttrust_test

import (
	"crypto/sha256"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type deltaFixturePlan struct {
	bundles  []nexttrust.CandidateFixtureBundle
	locs     []nexttrust.CandidateFixtureLocator
	routes   []nexttrust.CandidateDeltaControlBinding
	refCount int
}

func planDeltaFixture(t *testing.T, f *seriesAdmissionFixture) deltaFixturePlan {
	t.Helper()
	p := deltaFixturePlan{bundles: append([]nexttrust.CandidateFixtureBundle(nil), f.fixture.bundles...)}
	owners := make(map[nextwire.ObjectID]int)
	retained := make(map[int]map[nextwire.ObjectID]int)
	for i := range p.bundles {
		b := &p.bundles[i]
		if b.Role != nexttrust.CandidateFixtureAnchorControl {
			continue
		}
		objects := make([][]byte, 0, len(b.Objects))
		retained[i] = make(map[nextwire.ObjectID]int)
		for _, raw := range b.Objects {
			id := nextwire.ObjectID(sha256.Sum256(raw))
			if j, ok := owners[id]; ok {
				retained[i][id] = j
				p.refCount++
				continue
			}
			owners[id] = i
			objects = append(objects, raw)
		}
		b.Objects = objects
	}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(p.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(p.bundles), MaxObjects: 10000, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	p.locs = locs
	for i := range p.bundles {
		if p.bundles[i].Role != nexttrust.CandidateFixtureAnchorControl {
			if p.locs[i] != f.fixture.locators[i] {
				t.Fatal("non-permanent root changed")
			}
			continue
		}
		b := nexttrust.CandidateDeltaControlBinding{Full: f.fixture.locators[i], Owned: locs[i], Retained: make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator, len(retained[i]))}
		for id, j := range retained[i] {
			b.Retained[id] = locs[j]
		}
		p.routes = append(p.routes, b)
	}
	return p
}

func TestCandidateDeltaControlActualAdmissions(t *testing.T) {
	t.Parallel()
	for _, n := range []int{6, 60} {
		f := buildSeriesAdmission(t, n)
		p := planDeltaFixture(t, &f)
		checkDeltaFixture(t, &f, &p, n)
	}
}

func checkDeltaFixture(t *testing.T, f *seriesAdmissionFixture, p *deltaFixturePlan, n int) {
	t.Helper()
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	b := publicationBudget(len(p.bundles), nextfixtureoci.ReuseUploadedBlobInOperation)
	var bindings []nexttrust.CandidateOCIRootBinding
	var uploadBytes, manifestBytes uint64
	var first, last nextfixtureoci.LocalFixtureRootReceipt
	publish := func(start, end int) nextfixtureoci.LocalFixtureRootReceipt {
		v, err := pub.Publish(t.Context(), p.bundles[start:end], p.locs[start:end], b)
		if err != nil || v == nil {
			t.Fatal(err)
		}
		bindings = append(bindings, v.Bindings...)
		uploadBytes += v.UploadedBytes
		manifestBytes += v.ManifestBytes
		return sumPublicationRoots(v.PerRoot)
	}
	publish(0, 6)
	for i := range n {
		v := publish(6+3*i, 9+3*i)
		if i == 0 {
			first = v
		}
		last = v
	}
	c := r.publicationCounts()
	base, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, b.Roots)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := nexttrust.NewCandidateDeltaFixtureReader(base, p.routes, p.refCount)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: n})
	if err != nil || out == nil || out.AddedDevices != n || out.FinalGeneration != uint64(n+1) {
		t.Fatal(out, err)
	}
	m, bg, other := r.counts()
	sum := out.InitialManifestReads
	for _, v := range out.AdmissionManifestReads {
		sum += v
	}
	if sum != m || len(out.AdmissionManifestReads) != n {
		t.Fatal("manifest count mismatch", sum, m)
	}
	t.Logf("per admission manifest GET: min=%d max=%d first=%d last=%d initial=%d", slices.Min(out.AdmissionManifestReads), slices.Max(out.AdmissionManifestReads), out.AdmissionManifestReads[0], out.AdmissionManifestReads[n-1], out.InitialManifestReads)
	if other != 0 || m == 0 || bg == 0 {
		t.Fatal(m, bg, other)
	}
	t.Logf("admissions=%d explicit retained routes=%d HEAD=%d POST=%d blobPUT=%d manifestPUT=%d freshGET manifests=%d blobs=%d bytes upload=%d manifests=%d first=%+v last=%+v", n, p.refCount, c.heads, c.posts, c.blobPuts, c.manifestPuts, m, bg, uploadBytes, manifestBytes, first, last)
	if n == 6 {
		checkDeltaMissingHint(t, base, p, f, n)
	}
}

func checkDeltaMissingHint(t *testing.T, base *nexttrust.CandidateFixtureOCIReader, p *deltaFixturePlan, f *seriesAdmissionFixture, n int) {
	t.Helper()
	// Remove the prior-owner hints for all reused control objects.
	// They cannot be found under the new root or another root by
	// an implicit global search, even if storage still retains them.
	missing := append([]nexttrust.CandidateDeltaControlBinding(nil), p.routes...)
	for i := range missing {
		missing[i].Retained = nil
	}
	reader, err := nexttrust.NewCandidateDeltaFixtureReader(base, missing, p.refCount)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: n}); err == nil || out != nil {
		t.Fatal("missing explicit owner routing accepted")
	}
	// A genuine earlier verified Anchor is not sufficient: it must
	// actually own the exact selected bytes. Route all reused objects
	// to the first Anchor, even those actually introduced later.
	wrong := append([]nexttrust.CandidateDeltaControlBinding(nil), p.routes...)
	for i := range wrong {
		wrong[i].Retained = make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator, len(p.routes[i].Retained))
		for id := range p.routes[i].Retained {
			wrong[i].Retained[id] = wrong[0].Owned
		}
	}
	wrongReader, err := nexttrust.NewCandidateDeltaFixtureReader(base, wrong, p.refCount)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), wrongReader, &f.input, &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: n}); err == nil || out != nil {
		t.Fatal("incorrect earlier owner hint accepted")
	}
	// Future ownership is rejected before reads.
	for i := range missing {
		if i == 0 {
			missing[i].Retained = map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator{{1}: missing[len(missing)-1].Owned}
		}
	}
	if reader, err := nexttrust.NewCandidateDeltaFixtureReader(base, missing, p.refCount); err == nil || reader != nil {
		t.Fatal("future owner accepted")
	}
}
