//go:build fixture

package nexttrust_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const streamedStoreCrashMode = "ENBU_NEXT_STREAM_STORE_TEST_CRASH"
const streamedStoreCrashDir = "ENBU_NEXT_STREAM_STORE_TEST_DIR"
const streamedStoreCrashInput = "ENBU_NEXT_STREAM_STORE_TEST_INPUT"
const streamedStoreCrashBytes = 8 << 20

type streamedStoreCrashArgs struct {
	_          struct{} `cbor:",toarray"`
	Wire, Pack []byte
	Object     nextwire.ObjectID
	Descs      []nexttrust.CandidateStreamedMaterialDescriptor
}

func streamedStoreBudget() nextmemberlocal.StreamBudget {
	return nextmemberlocal.StreamBudget{MaxPacks: 8, MaxPackBytes: int(nextwire.MaterialChunkBytes) + 512, MaxIntentBytes: 1 << 20, MaxStorageBytes: 64 << 20}
}

// Actual OS child death during rooted storage mechanics. Parent
// supplies genuine synthetic encrypted Pack and signed intent bytes;
// child does not claim independent role authorization. Parent reopens
// independently through the actual signerless verifier.
func TestCandidateStreamedStoreCrashHelper(t *testing.T) {
	t.Parallel()
	mode := os.Getenv(streamedStoreCrashMode)
	if mode == "" {
		return
	}
	raw, e := os.ReadFile(os.Getenv(streamedStoreCrashInput))
	if e != nil {
		t.Fatal(e)
	}
	var args streamedStoreCrashArgs
	if e = artifact.DecodeBounded(raw, &args, streamedStoreCrashBytes); e != nil {
		t.Fatal(e)
	}
	s, e := nextmemberlocal.OpenStreamStore(os.Getenv(streamedStoreCrashDir), streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	die := func() error { os.Exit(73); return nil }
	e = s.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		switch mode {
		case "pack-before":
			return session.PutMaterialCrashFixture(t.Context(), args.Object, args.Pack, die, nil)
		case "pack-after":
			return session.PutMaterialCrashFixture(t.Context(), args.Object, args.Pack, nil, die)
		case "intent-before":
			return session.StageStreamBytesCrashFixture(t.Context(), args.Wire, args.Descs, die, nil)
		case "intent-after":
			return session.StageStreamBytesCrashFixture(t.Context(), args.Wire, args.Descs, nil, die)
		default:
			t.Fatal("unknown crash mode")
			return nil
		}
	})
	t.Fatal("expected actual child exit", e)
}
func runStreamedStoreCrash(t *testing.T, mode, dir, input string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCandidateStreamedStoreCrashHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), streamedStoreCrashMode+"="+mode, streamedStoreCrashDir+"="+dir, streamedStoreCrashInput+"="+input)
	out, e := cmd.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(e, &exited) || exited.ExitCode() != 73 {
		t.Fatal(mode, e, string(out))
	}
}

func streamedStageSeed(t *testing.T, dir string, descs []nexttrust.CandidateStreamedMaterialDescriptor, packs [][]byte) {
	t.Helper()
	s, e := nextmemberlocal.OpenStreamStore(dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = s.Close() }()
	if e = s.Run(t.Context(), func(session *nextmemberlocal.StreamSession) error {
		for i, d := range descs {
			if e := session.PutMaterial(t.Context(), d.Object, packs[i]); e != nil {
				return e
			}
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestCandidateStreamedMemberRootedStageActualRestart(t *testing.T) {
	t.Parallel()
	st := newPublicPositionalSeriesMode(t, true)
	x := st.x
	ctx := t.Context()
	initial := &x.f.input.Initial
	writer, pair := scaleWriterAdmitOwnIdentity(t, st, 1, 203)
	x.f.budget.MaxChunks = 8
	x.f.budget.MaxMaterialBytes = 16 << 20
	x.f.budget.MaxPlanBytes = 20 << 20
	x.f.budget.Fixture.Material.MaxRequests = 4
	x.f.budget.Fixture.Material.MaxChunks = 8
	x.f.budget.Fixture.Material.MaxFetchedBytes = 16 << 20
	b := nexttrust.CandidateCreationBudget(x.f.budget)
	oci := nexttrust.CandidateOCIBudget{MaxRoots: 1, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 128}
	selected, e := nexttrust.SelectCandidateExistingDevice(ctx, st.delta(t, x.host), initial, st.prior, writer.id, b.Fixture)
	if e != nil || selected == nil {
		t.Fatal(e)
	}
	pos, e := st.prior.Value()
	if e != nil {
		t.Fatal(e)
	}
	promote := &nexttrust.CandidateScaleWriterPromotionInput{Expected: pos, Target: *selected}
	promotion, e := nextrepo.PrepareCandidateScaleWriterPromotion(ctx, st.delta(t, x.host), initial, st.prior, promote, x.f.device.signer, x.f.budget)
	if e != nil || promotion == nil {
		t.Fatal(e)
	}
	delta, retained := ordinaryPlanReader(t, st, promotion, len(promotion.Bundles))
	auth, e := nexttrust.VerifyCandidatePublishedScaleWriterPromotion(ctx, delta, initial, st.prior, promote, &promotion.Cut, b.Fixture)
	if e != nil || auth == nil {
		t.Fatal(e)
	}
	st.prior = auth
	st.appendCut(t, promotion, retained)
	ws := &memberWriterCountingSigner{Signer: writer.signer}
	access := scaleMemberWriterAccess(t, st, writer, pair)
	dir := t.TempDir()
	store, e := nextmemberlocal.OpenStreamStore(dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	beforeWrites := x.r.publicationCounts()
	pinBefore, e := st.store.Read(ctx)
	if e != nil || pinBefore == nil {
		t.Fatal(e)
	}
	var signed *nexttrust.VerifiedCandidateStreamedIntent
	var stagedWire []byte
	var descs []nexttrust.CandidateStreamedMaterialDescriptor
	var packs [][]byte
	var versions []nextwire.VersionID
	e = store.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
		p, e := nexttrust.PrepareCandidateScaleMemberStreamedCreates(ctx, st.delta(t, x.host), access, streamedMemberCreates(), session, ws, b, oci)
		if e != nil || p == nil {
			t.Fatal("actual prepare in rooted session", e)
		}
		versions, e = p.Versions()
		if e != nil {
			t.Fatal(e)
		}
		signed, e = nexttrust.SignCandidateStreamedIntent(ctx, st.delta(t, x.host), access, p, session, ws, b, oci, 1<<20)
		if e != nil || signed == nil {
			t.Fatal("actual signed intent in same session", e)
		}
		stagedWire, e = signed.Wire()
		if e != nil {
			t.Fatal(e)
		}
		descs, e = signed.MaterialDescriptors()
		if e != nil || len(descs) != 3 {
			t.Fatal("exact descriptors", e)
		}
		// Stage authenticates physical files against opaque verified proof.
		if e = session.StageIntent(ctx, signed); e != nil {
			t.Fatal(e)
		}
		if e = session.StageIntent(ctx, signed); e != nil {
			t.Fatal("idempotent", e)
		}
		got, e := session.ReadIntent(ctx)
		if e != nil || !bytes.Equal(got, stagedWire) {
			t.Fatal("exact staged raw", e)
		}
		packs = make([][]byte, len(descs))
		for i, d := range descs {
			raw, e := session.ReadMaterial(ctx, d.Object, int(d.WireBytes))
			if e != nil || uint64(len(raw)) != d.WireBytes {
				t.Fatal("actual stage Pack", e)
			}
			packs[i] = raw
		}
		if e = session.PutMaterial(ctx, descs[0].Object, packs[0]); !errors.Is(e, nextmemberlocal.ErrStreamStageConflict) {
			t.Fatal("write while signed intent pending", e)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	if ws.calls != 2 || x.r.publicationCounts() != beforeWrites {
		t.Fatal("actual signer/publication boundary")
	}
	fresh := scaleMemberWriterAccess(t, st, writer, pair)
	verify := func(stageDir string, expect bool) {
		t.Helper()
		s, e := nextmemberlocal.OpenStreamStore(stageDir, streamedStoreBudget())
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = s.Close() }()
		signs, writes := ws.calls, x.r.publicationCounts()
		if e = s.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
			raw, e := session.ReadIntent(ctx)
			if !expect {
				if !errors.Is(e, nextmemberlocal.ErrNoStreamIntent) {
					t.Fatal("partial intent", e)
				}
				return nil
			}
			if e != nil || !bytes.Equal(raw, stagedWire) {
				t.Fatal("exact persisted intent", e)
			}
			restored, e := nexttrust.RecoverCandidateStreamedIntent(ctx, st.delta(t, x.host), fresh, raw, session, b, oci, 1<<20)
			if e != nil || restored == nil {
				t.Fatal("actual fresh signed recovery", e)
			}
			observed, e := restored.Reopened()
			if e != nil {
				t.Fatal(e)
			}
			got, e := observed.Versions()
			if e != nil || !slices.Equal(got, versions) {
				t.Fatal("exact recovered versions", e)
			}
			if e = session.StageIntent(ctx, restored); e != nil {
				t.Fatal("actual exact persisted retry", e)
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
		if signs != ws.calls || writes != x.r.publicationCounts() {
			t.Fatal("fresh recovery signed or published")
		}
	}
	verify(dir, true)
	// All fixtures are genuine ciphertext/signed compact bytes copied
	// into a solely synthetic child-process fixture; no plaintext stored.
	args := streamedStoreCrashArgs{Wire: stagedWire, Pack: packs[0], Object: descs[0].Object, Descs: descs}
	fixtureBytes, e := artifact.EncodeBounded(&args, streamedStoreCrashBytes)
	if e != nil {
		t.Fatal(e)
	}
	inputFile := filepath.Join(t.TempDir(), "synthetic-crash.cbor")
	if e = os.WriteFile(inputFile, fixtureBytes, 0o600); e != nil {
		t.Fatal(e)
	}
	for _, mode := range []string{"pack-before", "pack-after", "intent-before", "intent-after"} {
		crashDir := t.TempDir()
		if mode == "intent-before" || mode == "intent-after" {
			streamedStageSeed(t, crashDir, descs, packs)
		}
		runStreamedStoreCrash(t, mode, crashDir, inputFile)
		verify(crashDir, mode == "intent-after")
		if mode == "pack-before" || mode == "pack-after" {
			s, e := nextmemberlocal.OpenStreamStore(crashDir, streamedStoreBudget())
			if e != nil {
				t.Fatal(e)
			}
			e = s.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
				raw, e := session.ReadMaterial(ctx, descs[0].Object, int(descs[0].WireBytes))
				if mode == "pack-before" {
					if !errors.Is(e, os.ErrNotExist) {
						t.Fatal("partial Pack visible", e)
					}
				} else if e != nil || !bytes.Equal(raw, packs[0]) {
					t.Fatal("exact Pack after death", e)
				}
				return nil
			})
			_ = s.Close()
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	// Actual pending stays intact when a required persisted Pack is
	// missing; no automated deletion or success from mere intent bytes.
	// Canonical fixed-byte digest basename, not caller path.
	file := filepath.Join(dir, "next-candidate-stream-pack-"+hex.EncodeToString(descs[0].Object[:]))

	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	s, e := nextmemberlocal.OpenStreamStore(dir, streamedStoreBudget())
	if e != nil {
		t.Fatal(e)
	}
	e = s.Run(ctx, func(session *nextmemberlocal.StreamSession) error {
		raw, e := session.ReadIntent(ctx)
		if e != nil || !bytes.Equal(raw, stagedWire) {
			t.Fatal("pending missing", e)
		}
		got, e := nexttrust.RecoverCandidateStreamedIntent(ctx, st.delta(t, x.host), fresh, raw, session, b, oci, 1<<20)
		if got != nil || e == nil {
			t.Fatal("missing actual Pack accepted")
		}
		if e = session.StageIntent(ctx, signed); e == nil {
			t.Fatal("exact pending retry without Pack")
		}
		raw, e = session.ReadIntent(ctx)
		if e != nil || !bytes.Equal(raw, stagedWire) {
			t.Fatal("pending removed", e)
		}
		return nil
	})
	_ = s.Close()
	if e != nil {
		t.Fatal(e)
	}
	pinAfter, e := st.store.Read(ctx)
	if e != nil || pinAfter == nil || *pinAfter != *pinBefore || ws.calls != 2 || x.r.publicationCounts() != beforeWrites {
		t.Fatal("pin/sign/publication changed")
	}
	t.Logf("actual rooted stage signed intent %dB, %d exact ciphertext Packs, four actual OS child deaths around Pack/intent rename, fresh signerless recovery and missing-Pack pending retention", len(stagedWire), len(descs))
}
