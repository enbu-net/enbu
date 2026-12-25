package nexttrust_test

import (
	"bytes"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/opencontainers/go-digest"
)

func publicationBudget(n int, mode nextfixtureoci.LocalFixturePublicationMode) *nextfixtureoci.LocalFixturePublicationBudget {
	return &nextfixtureoci.LocalFixturePublicationBudget{Roots: nexttrust.CandidateOCIBudget{MaxRoots: n, MaxManifestBytes: 8 << 20, MaxObjectsPerRoot: 4096}, MaxBlobBytes: 8 << 20, MaxPublishedBytes: 64 << 20, Mode: mode}
}
func useFixturePublisher(t *testing.T, r *fixturePublishingRegistry) (*nextfixtureoci.LocalFixturePublisher, string) {
	t.Helper()
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	p, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	return p, host
}
func TestCandidateLocalPublicationSixAdmissionsAndFreshReadback(t *testing.T) {
	t.Parallel()
	f := buildSeriesAdmission(t, 6)
	modes := []nextfixtureoci.LocalFixturePublicationMode{nextfixtureoci.CheckEveryReferencedBlob, nextfixtureoci.ReuseUploadedBlobInOperation}
	counts := []fixturePublicationCounts{}
	for _, mode := range modes {
		r := newPublishingRegistry()
		p, host := useFixturePublisher(t, r)
		budget := publicationBudget(len(f.fixture.bundles), mode)
		receipt, err := p.Publish(t.Context(), f.fixture.bundles, f.fixture.locators, budget)
		if err != nil || receipt == nil {
			t.Fatal(receipt, err)
		}
		count := r.publicationCounts()
		if count.heads != receipt.ExistenceChecks || count.posts != receipt.UploadedBlobs || count.blobPuts != receipt.UploadedBlobs || count.manifestPuts != len(f.fixture.bundles) || count.accepted != count.manifestPuts || count.manifestPuts != receipt.ManifestPuts {
			t.Fatal(count, receipt)
		}
		// Fresh transport, fresh verified operation, no publisher cache reused.
		reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, receipt.Bindings, budget.Roots)
		if err != nil {
			t.Fatal(err)
		}
		out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: 6})
		if err != nil || out == nil || out.AddedDevices != 6 || out.FinalGeneration != 7 {
			t.Fatal(out, err)
		}
		m, b, other := r.counts()
		if other != 0 || m == 0 || b == 0 {
			t.Fatal(m, b, other)
		}
		t.Logf("mode=%v fresh local publication: HEAD %d POST %d blob PUT %d manifest PUT %d; fresh verified read GET manifest %d blob %d; uploaded %dB manifest %dB", mode, count.heads, count.posts, count.blobPuts, count.manifestPuts, m, b, receipt.UploadedBytes, receipt.ManifestBytes)
		counts = append(counts, count)
	}
	if counts[1].heads >= counts[0].heads || counts[1].posts != counts[0].posts || counts[1].manifestPuts != counts[0].manifestPuts {
		t.Fatal(counts)
	}
}
func TestCandidateLocalPublicationRejectsMissingBlobAndExternalHost(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{})
	r := newPublishingRegistry()
	r.dropNextBlob = true
	p, _ := useFixturePublisher(t, r)
	if receipt, err := p.Publish(t.Context(), f.bundles[:1], f.locators[:1], publicationBudget(1, nextfixtureoci.ReuseUploadedBlobInOperation)); receipt != nil || err == nil {
		t.Fatal(receipt, err)
	}
	c := r.publicationCounts()
	if c.manifestPuts != 1 || c.accepted != 0 {
		t.Fatal(c)
	}
	if _, err := nextfixtureoci.NewLocalFixturePublisher("ghcr.io:443", testControlRepo, testDataRepo); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
func TestCandidateLocalPublicationReadbackRejectsCorruptStoredBlob(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{})
	r := newPublishingRegistry()
	p, host := useFixturePublisher(t, r)
	budget := publicationBudget(len(f.bundles), nextfixtureoci.ReuseUploadedBlobInOperation)
	receipt, err := p.Publish(t.Context(), f.bundles, f.locators, budget)
	if err != nil {
		t.Fatal(err)
	}
	key := "/v2/" + testControlRepo + "/blobs/" + digest.FromBytes(f.bundles[0].Objects[0]).String()
	r.mu.Lock()
	response := r.responses[key]
	response.body = bytes.Clone(response.body)
	response.body[0] ^= 1
	r.responses[key] = response
	r.mu.Unlock()
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, receipt.Bindings, budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, &f.in, candidateBudget)
	if out != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(out, err)
	}
}

type admissionPublicationMeasurement struct {
	counts                                     fixturePublicationCounts
	readManifest, readBlob                     int
	uploadedBytes, manifestBytes               uint64
	first, last                                nextfixtureoci.LocalFixtureRootReceipt
	minHeads, maxHeads, minUploads, maxUploads int
}

func sumPublicationRoots(roots []nextfixtureoci.LocalFixtureRootReceipt) nextfixtureoci.LocalFixtureRootReceipt {
	var total nextfixtureoci.LocalFixtureRootReceipt
	for i := range roots {
		v := &roots[i]
		total.ExistenceChecks += v.ExistenceChecks
		total.UploadedBlobs += v.UploadedBlobs
		total.ManifestPuts += v.ManifestPuts
		total.ReusedUploadedBlobs += v.ReusedUploadedBlobs
		total.UploadedBytes += v.UploadedBytes
		total.ManifestBytes += v.ManifestBytes
	}
	return total
}
func publishFixtureGroups(t *testing.T, p *nextfixtureoci.LocalFixturePublisher, f *seriesAdmissionFixture, b *nextfixtureoci.LocalFixturePublicationBudget, grouped bool) ([]nexttrust.CandidateOCIRootBinding, []nextfixtureoci.LocalFixtureRootReceipt) {
	t.Helper()
	var bindings []nexttrust.CandidateOCIRootBinding
	var roots []nextfixtureoci.LocalFixtureRootReceipt
	publish := func(start, end int) {
		receipt, err := p.Publish(t.Context(), f.fixture.bundles[start:end], f.fixture.locators[start:end], b)
		if err != nil || receipt == nil {
			t.Fatal(receipt, err)
		}
		bindings = append(bindings, receipt.Bindings...)
		roots = append(roots, receipt.PerRoot...)
	}
	if !grouped {
		publish(0, len(f.fixture.bundles))
		return bindings, roots
	}
	// Independent publication operation per admission, never reuse an
	// in-memory uploaded-blob cache from another operation.
	publish(0, 6) // initial roots + one ordinary current Commit root
	for i := range f.input.Admissions {
		start := 6 + 3*i
		publish(start, start+3)
	}
	return bindings, roots
}
func measureAdmissionPublication(t *testing.T, f *seriesAdmissionFixture, grouped bool, mode nextfixtureoci.LocalFixturePublicationMode) admissionPublicationMeasurement {
	t.Helper()
	r := newPublishingRegistry()
	pub, host := useFixturePublisher(t, r)
	budget := publicationBudget(len(f.fixture.bundles), mode)
	bindings, roots := publishFixtureGroups(t, pub, f, budget, grouped)
	total := sumPublicationRoots(roots)
	counts := r.publicationCounts()
	if counts.heads != total.ExistenceChecks || counts.posts != total.UploadedBlobs || counts.blobPuts != total.UploadedBlobs || counts.manifestPuts != total.ManifestPuts || counts.manifestPuts != len(f.fixture.bundles) || counts.accepted != counts.manifestPuts {
		t.Fatal(counts, total)
	}
	reader, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: 60})
	if err != nil || out == nil || out.AddedDevices != len(f.input.Admissions) {
		t.Fatal(out, err)
	}
	m, b, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	result := admissionPublicationMeasurement{counts: counts, readManifest: m, readBlob: b, uploadedBytes: total.UploadedBytes, manifestBytes: total.ManifestBytes, minHeads: 1000000, minUploads: 1000000}
	for i := range f.input.Admissions {
		start := 6 + 3*i
		current := sumPublicationRoots(roots[start : start+3])
		if current.ManifestPuts != 3 {
			t.Fatal(current)
		}
		if i == 0 {
			result.first = current
		}
		result.last = current
		result.minHeads = min(result.minHeads, current.ExistenceChecks)
		result.maxHeads = max(result.maxHeads, current.ExistenceChecks)
		result.minUploads = min(result.minUploads, current.UploadedBlobs)
		result.maxUploads = max(result.maxUploads, current.UploadedBlobs)
	}
	t.Logf("grouped=%v mode=%v total HEAD=%d POST=%d blobPUT=%d manifestPUT=%d verified GETs=%d/%d bytes blob=%d manifest=%d; per-admission HEAD=%d..%d uploads=%d..%d; first=%+v last=%+v", grouped, mode, counts.heads, counts.posts, counts.blobPuts, counts.manifestPuts, m, b, total.UploadedBytes, total.ManifestBytes, result.minHeads, result.maxHeads, result.minUploads, result.maxUploads, result.first, result.last)
	return result
}
func TestCandidateLocalPublication60ActualAdmissions(t *testing.T) {
	t.Parallel()
	f := buildSeriesAdmission(t, 60)
	// A long synthetic publishing operation can reuse only its own
	// successfully uploaded blobs. A fresh-per-admission operation checks
	// unknown existing blobs again, even with the same cache mode.
	one := measureAdmissionPublication(t, &f, false, nextfixtureoci.ReuseUploadedBlobInOperation)
	fresh := measureAdmissionPublication(t, &f, true, nextfixtureoci.ReuseUploadedBlobInOperation)
	if one.counts.posts != fresh.counts.posts || one.counts.manifestPuts != fresh.counts.manifestPuts || one.uploadedBytes != fresh.uploadedBytes || one.manifestBytes != fresh.manifestBytes || one.readManifest != fresh.readManifest || one.readBlob != fresh.readBlob || one.maxHeads != 15 || one.minHeads != 15 || one.minUploads != 15 || one.maxUploads != 15 || fresh.counts.heads <= one.counts.heads || fresh.last.ExistenceChecks <= fresh.first.ExistenceChecks || one.last.ManifestBytes <= one.first.ManifestBytes {
		t.Fatal(one, fresh)
	}
}
