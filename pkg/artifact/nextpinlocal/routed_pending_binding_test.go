package nextpinlocal

import (
	"bytes"
	"crypto/sha512"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/fxamacker/cbor/v2"
)

func TestRoutedAuthorityPendingExactSignedWrapperBinding(t *testing.T) {
	t.Parallel()
	r := actualRoutedStoreReceipts(t)
	ctx := t.Context()
	dir := t.TempDir()
	s := openRoutedTestStore(t, dir)
	mustRoutedCommit(t, s, r.genesis, r.before, r.card, 0)
	pending := mustRoutedStage(t, s, &r)
	path, pinPath := filepath.Join(dir, issuanceName), filepath.Join(dir, pinName)
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := s.ReadRecovery(ctx, r.card)
	if err != nil {
		t.Fatal(err)
	}
	if recovery.Digest != nexttrust.CandidateLocalDigest(sha512.Sum384(original)) || !bytes.Equal(recovery.Pending.Wire(), pending) || !bytes.Equal(routedWire(t, recovery.Prior), routedWire(t, r.before)) {
		t.Fatal("exact pending/prior bytes/digest not preserved")
	}
	bound, err := r.bindAfter(recovery.Digest)
	if err != nil {
		t.Fatal(err)
	}
	wrongDigest := recovery.Digest
	wrongDigest[0] ^= 1
	wrong, err := r.bindAfter(wrongDigest)
	if err != nil {
		t.Fatal(err)
	}
	// A valid v2 next checkpoint and another valid v3 signature with
	// the wrong digest cannot replace the original prior.
	for _, prepared := range []*nexttrust.CandidateRoutedAuthorityCheckpoint{r.after, wrong} {
		if got, e := s.CompleteIssuance(ctx, r.next, prepared, r.card, 1); got != nil || !errors.Is(e, nexttrust.ErrCandidateIssuanceConflict) {
			t.Fatal(got, e)
		}
		checkRoutedStore(t, s, r.card, r.before)
		checkFileUnchanged(t, path, original)
	}
	if got, e := s.ReadRecovery(ctx, r.wrongCard); got != nil || e == nil {
		t.Fatal("wrong local card", got, e)
	}
	priorState, err := r.before.State()
	if err != nil {
		t.Fatal(err)
	}
	alternativePrior, err := r.reissuePrior()
	if err != nil {
		t.Fatal(err)
	}
	altPriorWire := routedWire(t, alternativePrior)
	if bytes.Equal(altPriorWire, routedWire(t, r.before)) {
		t.Fatal("expected distinct valid prior ciphertext")
	}
	altWrapper, err := encodeRoutedPending(pending, altPriorWire, &priorState)
	if err != nil {
		t.Fatal(err)
	}
	alternate, err := r.alternate.Wire()
	if err != nil {
		t.Fatal(err)
	}
	altPlanWrapper, err := encodeRoutedPending(alternate, routedWire(t, r.before), &priorState)
	if err != nil {
		t.Fatal(err)
	}
	// Both are well-formed wrappers with valid prior signature and
	// recomputed checksums, not merely corrupted bytes.
	for _, raw := range [][]byte{altWrapper, altPlanWrapper} {
		if p, e := decodeRoutedPending(raw, r.card); p == nil || e != nil {
			t.Fatal(p, e)
		}
	}
	// Before replacement even another valid same-position prior cannot
	// be substituted for the exact stored current encrypted bytes.
	writeRoutedTestFile(t, path, altWrapper)
	assertRoutedWrapperRefusal(t, s, &r, path, pinPath, altWrapper, routedWire(t, r.before), 1)
	writeRoutedTestFile(t, path, original)
	stop := errors.New("actual atomic next state, interrupted before cleanup")
	if got, e := s.completeIssuance(ctx, r.next, bound, r.card, 1, &signedCheckpointHooks{afterReplace: func() error { return stop }}); got != nil || !errors.Is(e, stop) {
		t.Fatal(got, e)
	}
	boundWire := routedWire(t, bound)
	checkFileUnchanged(t, pinPath, boundWire)
	checkFileUnchanged(t, path, original)
	// Once next is signed, the exact staged wrapper itself is bound.
	bad := slices.Clone(original)
	bad[len(bad)-1] ^= 1
	for _, raw := range [][]byte{altWrapper, altPlanWrapper, bad, original[:len(original)-1], pending} {
		writeRoutedTestFile(t, path, raw)
		assertRoutedWrapperRefusal(t, s, &r, path, pinPath, raw, boundWire, 2)
	}
	writeRoutedTestFile(t, path, original)
	// Actual valid old v2 (no digest) or different valid v3 digest
	// cannot retrospectively authorize original wrapper cleanup.
	for _, raw := range [][]byte{routedWire(t, r.after), routedWire(t, wrong), tamperRoutedV3SignatureDigest(t, boundWire)} {
		writeRoutedTestFile(t, pinPath, raw)
		assertRoutedWrapperRefusal(t, s, &r, path, pinPath, original, raw, 2)
	}
	writeRoutedTestFile(t, pinPath, boundWire)
	if _, err = s.ReadRecovery(ctx, r.card); err != nil {
		t.Fatal(err)
	}
	got, err := s.CompleteIssuance(ctx, r.next, nil, r.card, 2)
	if err != nil || !bytes.Equal(routedWire(t, got), boundWire) {
		t.Fatal(err)
	}
	if got, e := s.ReadIssuance(ctx, r.card); got != nil || !errors.Is(e, ErrNoCandidateIssuance) {
		t.Fatal(got, e)
	}
}
func writeRoutedTestFile(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
func assertRoutedWrapperRefusal(t *testing.T, s *EncryptedAuthorityCheckpointStore, r *routedStoreTestReceipts, pendingPath, pinPath string, pending, pin []byte, expected uint64) {
	t.Helper()
	if got, e := s.ReadRecovery(t.Context(), r.card); got != nil || e == nil {
		t.Fatal("invalid wrapper/state accepted", got, e)
	}
	if got, e := s.CompleteIssuance(t.Context(), r.next, nil, r.card, expected); got != nil || e == nil {
		t.Fatal("invalid wrapper/state completed", got, e)
	}
	checkFileUnchanged(t, pendingPath, pending)
	checkFileUnchanged(t, pinPath, pin)
}
func tamperRoutedV3SignatureDigest(t *testing.T, wire []byte) []byte {
	t.Helper()
	var frame [][]byte
	if err := artifact.DecodeBounded(wire, &frame, nexttrust.CandidateLocalAuthorityMaxBytes); err != nil || len(frame) != 2 {
		t.Fatal(err, len(frame))
	}
	var body []cbor.RawMessage
	if err := artifact.DecodeBounded(frame[0], &body, nexttrust.CandidateLocalAuthorityMaxBytes); err != nil || len(body) != 3 {
		t.Fatal(err, len(body))
	}
	var digest nexttrust.CandidateLocalDigest
	if err := artifact.DecodeBounded(body[2], &digest, nexttrust.CandidateLocalAuthorityMaxBytes); err != nil {
		t.Fatal(err)
	}
	digest[0] ^= 1
	var err error
	body[2], err = artifact.EncodeBounded(digest, nexttrust.CandidateLocalAuthorityMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	frame[0], err = artifact.EncodeBounded(body, nexttrust.CandidateLocalAuthorityMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := artifact.EncodeBounded(frame, nexttrust.CandidateLocalAuthorityMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	return changed
}
