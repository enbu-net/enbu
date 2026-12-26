package nexttrust

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type positionalBatchStub struct {
	calls atomic.Int32
	fail  nextwire.ObjectID
}

func (s *positionalBatchStub) Get(_ context.Context, _ *CandidateFixtureLocator, id nextwire.ObjectID, _ int) ([]byte, error) {
	s.calls.Add(1)
	if id == s.fail {
		return nil, ErrReference
	}
	return []byte{id[0]}, nil
}
func TestPositionalBatchLocalLimitsAndNoPartial(t *testing.T) {
	t.Parallel()
	stub := &positionalBatchStub{fail: nextwire.ObjectID{99}}
	loc := &CandidateFixtureLocator{}
	ids := []nextwire.ObjectID{{1}, {2}}
	for _, c := range []struct {
		ids   []nextwire.ObjectID
		limit int
	}{{make([]nextwire.ObjectID, 32), 1}, {ids, 64 << 20}} {
		if v, err := candidateParallelObjects(t.Context(), stub, loc, c.ids, c.limit); v != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
			t.Fatal(v, err)
		}
	}
	if v, err := candidateParallelObjects(t.Context(), stub, loc, []nextwire.ObjectID{{1}, {1}}, 1); v != nil || !errors.Is(err, ErrReference) {
		t.Fatal(v, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if v, err := candidateParallelObjects(ctx, stub, loc, ids, 1); v != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(v, err)
	}
	if n := stub.calls.Load(); n != 0 {
		t.Fatal("invalid batch requested objects", n)
	}
	if v, err := candidateParallelObjects(t.Context(), stub, loc, ids, 1); err != nil || len(v) != 2 || v[0][0] != 1 || v[1][0] != 2 {
		t.Fatal(v, err)
	}
	if v, err := candidateParallelObjects(t.Context(), stub, loc, []nextwire.ObjectID{{1}, {99}}, 1); v != nil || !errors.Is(err, ErrReference) {
		t.Fatal("partial success", v, err)
	}
}

type positionalSerialTransport struct{ calls int }

func (s *positionalSerialTransport) ReadManifest(_ context.Context, _ CandidateFixturePlacement, _ CandidateOCIManifestID, _ int) (ocispec.Descriptor, []byte, error) {
	s.calls++
	return ocispec.Descriptor{}, nil, ErrReference
}
func (s *positionalSerialTransport) ReadBlob(_ context.Context, _ CandidateFixturePlacement, _ *ocispec.Descriptor, _ int) ([]byte, error) {
	s.calls++
	return nil, ErrReference
}
func TestPositionalExplicitTransportCapabilityWithoutFallback(t *testing.T) {
	t.Parallel()
	transport := &positionalSerialTransport{}
	session := &candidateOCIReadSession{source: &CandidateFixtureOCIReader{transport: transport}}
	loc := &CandidateFixtureLocator{}
	if session.candidateCanBatch() {
		t.Fatal("undeclared transport capability")
	}
	ids := []nextwire.ObjectID{{1}, {2}}
	if raw, err := session.candidateBatch(t.Context(), loc, ids, 1024); raw != nil || !errors.Is(err, ErrHandoverUnsupported) {
		t.Fatal(raw, err)
	}
	delta := &candidateDeltaSession{reader: session}
	if raw, err := delta.candidateBatch(t.Context(), loc, ids, 1024); raw != nil || !errors.Is(err, ErrHandoverUnsupported) {
		t.Fatal(raw, err)
	}
	counter := &candidateCountingReader{reader: delta}
	if raw, err := counter.candidateBatch(t.Context(), loc, ids, 1024); raw != nil || !errors.Is(err, ErrHandoverUnsupported) {
		t.Fatal(raw, err)
	}
	pending := &CandidateFixtureReader{roots: make(map[CandidateFixtureLocator]candidateFixtureRoot)}
	publishedAudit := &candidateScalePublishedAuditReader{base: delta}
	pendingAudit := &candidateScalePendingAuditReader{base: delta, pending: pending}
	for _, audit := range []candidateBatchObjectReader{publishedAudit, pendingAudit} {
		if audit.candidateCanBatch() {
			t.Fatal("audit accepted undeclared transport")
		}
		if raw, err := audit.candidateBatch(t.Context(), loc, ids, 1024); raw != nil || !errors.Is(err, ErrHandoverUnsupported) {
			t.Fatal(raw, err)
		}
	}
	if transport.calls != 0 || counter.reads != 0 {
		t.Fatal("unsupported transport read", transport.calls, counter.reads)
	}
}
