package nextrepo_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

const planLimit = 1 << 20

func newDevice(t *testing.T) (signing.Signer, *age.KeyPair) {
	t.Helper()
	seed := make([]byte, signing.SoftwareSeedSize)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	s, err := signing.NewSoftwareSigner(seed)
	clear(seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	pair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	return s, pair
}
func genesisBudget() nextrepo.CandidateGenesisBudget {
	return nextrepo.CandidateGenesisBudget{RecordBytes: planLimit, PackBytes: planLimit, TotalBytes: 8 << 20, Payload: nextwire.PayloadBudget{MaxBytes: planLimit, MaxItems: 128}}
}
func verifyBudget() nexttrust.CandidateFixtureBudget {
	return nexttrust.CandidateFixtureBudget{MaxRecordBytes: planLimit, MaxPackBytes: planLimit, MaxTreeDepth: 4, Payload: nextwire.PayloadBudget{MaxBytes: planLimit, MaxItems: 128}, Replay: nexttrust.ReplayBudget{MaxCommits: 16, MaxVersions: 128, MaxDependencies: 128}}
}
func inputFor(p *nextrepo.CandidateGenesisPlan, pair *age.KeyPair) *nexttrust.CandidateFixtureInput {
	return &nexttrust.CandidateFixtureInput{Genesis: p.Genesis, Root: p.Root, Grant: p.Grant, Anchor: p.Anchor, Snapshot: p.Snapshot, Device: p.Device, Identity: pair.Identity}
}
func checkPlan(t *testing.T, p *nextrepo.CandidateGenesisPlan, pair *age.KeyPair) {
	t.Helper()
	reader, locs, err := nexttrust.BuildCandidateFixtureReader(p.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for i, loc := range []nexttrust.CandidateFixtureLocator{p.Root, p.Grant, p.Anchor, p.Snapshot, p.Coverage} {
		if locs[i] != loc {
			t.Fatal("writer supplied different locator")
		}
	}
	got, err := nexttrust.CheckCandidateGenesis(t.Context(), reader, inputFor(p, pair), &p.Coverage, verifyBudget())
	if err != nil || got == nil || got.Workspace != p.Workspace || got.Scope != p.Scope || got.Device != p.Device || got.Genesis != p.Genesis || got.Anchor != p.Anchor.Owner || !got.EmptySnapshot || !got.EmptyHistory || !got.EmptyCoverage {
		t.Fatal(got, err)
	}
	result, err := nexttrust.RunCandidateFixtureReplay(t.Context(), reader, inputFor(p, pair), verifyBudget())
	if err != nil || result == nil || len(result.Live) != 0 || result.ReaderHPKEOpens != 1 || result.BootstrapRosterPages != 1 {
		t.Fatal(result, err)
	}
}
func TestCandidateGenesisFreshPlansNoPersistence(t *testing.T) {
	// Deliberately nonparallel because the cwd is a new empty directory.
	dir := t.TempDir()
	t.Chdir(dir)
	s, pair := newDevice(t)
	const name = "candidate privately encrypted owner label"
	first, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, name, genesisBudget())
	if err != nil || first == nil {
		t.Fatal(err)
	}
	checkPlan(t, first, pair)
	second, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, name, genesisBudget())
	if err != nil || second == nil {
		t.Fatal(err)
	}
	checkPlan(t, second, pair)
	if first.Scope == second.Scope || first.Workspace == second.Workspace || first.Genesis == second.Genesis || first.Anchor == second.Anchor || first.Device != second.Device {
		t.Fatal("fresh init uniqueness or stable caller identity failed")
	}
	for _, p := range []*nextrepo.CandidateGenesisPlan{first, second} {
		for i := range p.Bundles {
			for _, raw := range p.Bundles[i].Objects {
				if bytes.Contains(raw, []byte(name)) {
					t.Fatal("plaintext owner label leaked")
				}
			}
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatal("plan persisted local state", files, err)
	}
}
func TestCandidateGenesisRejectsInvalidAndIncompletePlan(t *testing.T) {
	t.Parallel()
	s, pair := newDevice(t)
	_, wrong := newDevice(t)
	p, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, "owner", genesisBudget())
	if err != nil {
		t.Fatal(err)
	}
	reader, _, err := nexttrust.BuildCandidateFixtureReader(p.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := nexttrust.CheckCandidateGenesis(t.Context(), reader, inputFor(p, wrong), &p.Coverage, verifyBudget()); got != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(got, err)
	}
	b := genesisBudget()
	b.TotalBytes = 1
	if got, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, "owner", b); !errors.Is(err, nextwire.ErrPayloadBudget) || got != nil {
		t.Fatal("budget accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := nextrepo.PrepareCandidateGenesis(ctx, s, pair.PublicKey, "owner", genesisBudget()); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
	if got, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, "not a recipient", "owner", genesisBudget()); err == nil || got != nil {
		t.Fatal("bad recipient accepted")
	}
	withoutCoverage := p.Bundles[:len(p.Bundles)-1]
	r, _, err := nexttrust.BuildCandidateFixtureReader(withoutCoverage, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := nexttrust.CheckCandidateGenesis(t.Context(), r, inputFor(p, pair), &p.Coverage, verifyBudget()); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(got, err)
	}
}

func TestCandidateGenesisMissingOwnHistoryRejects(t *testing.T) {
	t.Parallel()
	s, pair := newDevice(t)
	p, err := nextrepo.PrepareCandidateGenesis(t.Context(), s, pair.PublicKey, "owner", genesisBudget())
	if err != nil {
		t.Fatal(err)
	}
	p.Bundles[3].Objects = p.Bundles[3].Objects[:1]
	r, locs, err := nexttrust.BuildCandidateFixtureReader(p.Bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 5, MaxObjects: 32, MaxBytes: 8 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := inputFor(p, pair)
	in.Snapshot = locs[3]
	if got, err := nexttrust.CheckCandidateGenesis(t.Context(), r, in, &p.Coverage, verifyBudget()); got != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(got, err)
	}
}
