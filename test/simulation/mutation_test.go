package simulation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func mutationSource(data []byte, old, replacement string) ([]byte, error) {
	// Windows checkouts can use CRLF; edit the disposable source with LF so
	// multi-line mutation anchors describe the same Go code on every platform.
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if !bytes.Contains(data, []byte(old)) {
		return nil, fmt.Errorf("mutation target disappeared: %q", old)
	}
	return bytes.Replace(data, []byte(old), []byte(replacement), 1), nil
}

// Keep recordings outside the disposable source tree, including when a child
// fails before the experiment can score its behavioral assertion.
func mutationArtifacts(root, name, phase string) (string, error) {
	if root == "" {
		root = filepath.Join(os.TempDir(), "enbu-simulation-failures")
	}
	return filepath.Abs(filepath.Join(root, "mutations", name, phase))
}

func TestMutationArtifactsSurviveSourceCleanup(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_SIM_ARTIFACT_CHILD") == "1" {
		dir := os.Getenv("ENBU_SIM_ARTIFACTS")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "recording.json"), []byte("recorded"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, phase := range []string{"control", "mutant"} {
		t.Run(phase, func(t *testing.T) {
			t.Parallel()
			artifacts := t.TempDir()
			dir, err := mutationArtifacts(artifacts, "example", phase)
			if err != nil {
				t.Fatal(err)
			}
			source := t.TempDir()
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			child := exec.CommandContext(t.Context(), executable, "-test.run=^TestMutationArtifactsSurviveSourceCleanup$")
			child.Dir = source
			child.Env = append(os.Environ(), "ENBU_SIM_ARTIFACT_CHILD=1", "ENBU_SIM_ARTIFACTS="+dir)
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("child: %v\n%s", err, out)
			}
			if err := os.RemoveAll(source); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(artifacts, "mutations", "example", phase, "recording.json"))
			if err != nil || string(raw) != "recorded" {
				t.Fatalf("recording lost after source cleanup: %q, %v", raw, err)
			}
		})
	}
}

func TestMutationTargetsMatchLFAndCRLF(t *testing.T) {
	t.Parallel()
	for _, tc := range mutationCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			raw, err := os.ReadFile(filepath.Join("../..", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			lf := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
			crlf := bytes.ReplaceAll(lf, []byte("\n"), []byte("\r\n"))
			left, err := mutationSource(lf, tc.old, tc.new)
			if err != nil {
				t.Fatal(err)
			}
			right, err := mutationSource(crlf, tc.old, tc.new)
			if err != nil || !bytes.Equal(left, right) {
				t.Fatalf("mutation differs across checkout line endings: %v", err)
			}
			if bytes.Equal(left, lf) {
				t.Fatal("mutation left source unchanged")
			}
		})
	}
	if _, err := mutationSource([]byte("source"), "missing target", "replacement"); err == nil {
		t.Fatal("missing mutation target was silently accepted")
	}
}

var mutationCases = []struct{ name, file, old, new, scenario string }{
	{"reuse-key-after-removal", "pkg/protocol/keys.go", "return complete && in.Bundles[head].AuthorCurrent && slices.Equal(ids, in.Readers) && in.onlyReaders(head)", "return complete && in.Bundles[head].AuthorCurrent && len(ids) > 0", "TestKeyEpochSmoke/crash-after-rotation"},
	{"wrap-for-another-reader", "app/keys_write.go", "return strings.Compare(string(a.ID), string(b.ID))", "return strings.Compare(string(b.ID), string(a.ID))", "TestKeyEpochSmoke/remove-two"},
	{"rotation-drops-history", "app/keys_write.go", "		if key != nil {\n			open[d] = k\n", "		if key != nil && false {\n			open[d] = k\n", "TestKeyEpochSmoke/rejoin"},
	{"discard-vouched-head", "app/trusted_heads.go", "func() (bool, error) { return s.vouched(sv, h) },", "func() (bool, error) { return false, nil },", "TestEnvAccessSmoke"},
	{"contact-fetches-before-root-check", "pkg/wsp/trust.go", "pinned != (Root{}) && pinned != root {", "false && pinned != (Root{}) && pinned != root {", "TestFirstContactSmoke"},
	{"control-view-forgets-checkpoint-witness", "pkg/devicestate/checkpoints.go", "parsed.put(c.path, b, cp)\n\treturn cp, nil", "cp.Control = nil\n\treturn cp, nil", "TestObserverControlEquivocationSmoke"},
	{"decrypt-before-checkpoint-check", "app/resource.go", "err = s.cps.CheckStates(resource, sv.Graph, sv.Compacted.Excuses)", "err = nil", "TestObserverEquivocationSmoke/disjoint"},
	{"reader-view-excuses-missing-head", "pkg/wsp/checkpoint.go", "return func(d digest.Digest) bool { return g.Has(d) || excused != nil && excused(d) }", "return func(d digest.Digest) bool { return true }", "TestObserverEquivocationSmoke/disjoint"},
	{"lost-update", "app/variables_edit.go", "return doc.Set(key, value) // a new variable", "return nil", "TestScenarios/concurrent-keys"},
	{"accept-stranded-write", "app/publish.go", "if err == nil && !sv.Compacted.AboveFloors(sv.Graph, st.Digest) {", "if false && err == nil && !sv.Compacted.AboveFloors(sv.Graph, st.Digest) {", "TestLinearizableCompactionRace"},
	{"set-aside-escaped-write", "pkg/wsp/compaction.go", "func (c Compacted) Mergeable(d digest.Digest) bool { return !c.listed[d] }", "func (c Compacted) Mergeable(d digest.Digest) bool { return false }", "TestLinearizableCompactionRace"},
	{"delete-under-late-write", "app/compact_record.go", "if !deleting[st.Digest] && slices.ContainsFunc(st.Parents, func(p digest.Digest) bool { return below[p] }) {", "if false && slices.ContainsFunc(st.Parents, func(p digest.Digest) bool { return below[p] }) {", "TestLinearizableCompactionRace"},
	{"fold-every-order", "app/resource.go", "merge.MergeHeads(plains, bases, nearerHeads(sv.Graph, refs), environment.ExplodeChoices(choices, plains), environment.MergeFile)", "merge.MergeHeads(plains, bases, nil, environment.ExplodeChoices(choices, plains), environment.MergeFile)", "TestLinearizableManyDevices"},
	{"overwrite-seen-stranded", "app/trusted_heads.go", "if stranded[h.Digest] && !parentsPresent(sv, h) {", "if stranded[h.Digest] {", "TestLinearizableManyDevices"},
	{"delete-removed-at-once", "app/compact_record.go", "\tif !now {", "\tif false && !now {", "TestLinearizableManyDevices"},
	{"keep-taken-in-conflicts", "app/resource_subsume.go", "if len(winners) != 1 {", "if true || len(winners) != 1 {", "TestLinearizableManyDevices"},
	{"fail-committed-write", "pkg/protocol/write.go", "case in.Conflicted && in.Committed:", "case false && in.Conflicted && in.Committed:", "TestLinearizableManyDevices"},
	{"unmerged-criss-cross-bases", "app/resource_base.go", "if len(refs) > 1 {", "if false && len(refs) > 1 {", "TestLinearizableCrissCross"},
	{"missed-conflict", "app/conflicts.go", "func conflictError(cs []merge.Conflict) error {", "func conflictError(cs []merge.Conflict) error { return nil;", "TestScenarios/conflicting-edits"},
	{"privilege-escalation", "app/members.go", "if err := s.require(r.Action, r.Target, \"only a workspace admin can change members\"); err != nil {", "if err := s.require(r.Action, r.Target, \"only a workspace admin can change members\"); err != nil && false {", "TestScenarios/membership"},
	{"missed-rollback", "app/resource.go", "return nil, wspError(fmt.Errorf(\"%w: all previously accepted revisions are missing\", wsp.ErrRollback))", "return nil,storageError(storage.ErrNotFound)", "TestScenarios/adversarial-storage"},
	{"restored-store-misses-witness", "pkg/devicestate/checkpoints.go", "parsed.put(c.path, b, cp)\n\treturn cp, nil", "_ = cp\n\treturn wsp.Checkpoint{Version: wsp.CheckpointVersion}, nil", "TestDisasterRecoverySmoke/witness"},
	{"delete-late-valid-state", "app/compact.go", "return st, errors.Is(err, wsp.ErrInvalid), nil", "return st, true, nil", "TestCompactionLatePublicationAndCrashRecovery"},
	{"delete-state-with-unknown-control", "app/compact.go", "st, err = wsp.VerifyRevision(view, s.workspace, resource, rev, head)", "return nil, view != nil, nil", "TestCompactionKeepsStateUnderNewControl"},
	{"delete-temporarily-unreachable-state", "app/compact.go", "case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):\n\t\treturn nil, false, nil", "case errors.Is(err, storage.ErrNotFound), errors.Is(err, storage.ErrCorrupt):\n\t\treturn nil, true, nil", "TestCompactionLatePublicationAndCrashRecovery"},
	// No mutant drops MembershipUnbroken from wsp.AuthorIsCurrent: app's
	// authorMayWrite also requires the author to have written under every
	// Control since, which a removal breaks, so the two guard readmission
	// alike and dropping either alone is equivalent. pkg/wsp's
	// TestReadmittedMemberCannotReviveOldState covers AuthorIsCurrent itself.
	{"skip-state-signature-verification", "pkg/wsp/state.go", "if err := signing.Verify(author.Signing, signing.DomainState, signed.Body, signed.Signature); err != nil {", "if err := signing.Verify(author.Signing, signing.DomainState, signed.Body, signed.Signature); err != nil && false {", "TestScenarios/forged-state-signature"},
	{"merge-takes-a-disputed-policy", "pkg/wsp/control_merge_values.go", "if len(changed) == 1 {\n\t\treturn changed[0]", "if len(changed) >= 1 {\n\t\treturn changed[0]", "TestAccessRaceSmoke/policy-two-different"},
	{"control-parent-admin-check", "pkg/wsp/control_verify.go", "if err := authorizeChild(&parents[0].Control, c); err != nil {", "if err := authorizeChild(&parents[0].Control, c); err != nil && false {", "TestAuthorityAttackSmoke/member-promotes-self"},
	{"compaction-listed-only", "pkg/wsp/compaction.go", "for _, rev := range head.CompactionRecords(resource) {", "revs, _ := store.Discover(ctx, storage.KindCompaction, scope); for _, rev := range revs {", "TestAuthorityAttackSmoke/member-excuses-rollback"},
	{"compaction-merge-authority", "pkg/wsp/control_merge_branches.go", "stands[i] = branchStands(i, heads, ancestors[i], baseAncestors, base)", "stands[i] = true || branchStands(i, heads, ancestors[i], baseAncestors, base)", "TestAuthorityAttackSmoke/removed-admin-excuses-rollback"},
	// Only the end-of-run check of spec/control.qnt's properties catches this
	// one: a join counts the branch of a removed admin, which made someone an
	// admin through it (spec/revoked-changes-nothing).
	{"join-counts-discarded-branch", "pkg/wsp/control_merge_branches.go", "stands[i] = branchStands(i, heads, ancestors[i], baseAncestors, base)", "stands[i] = true || branchStands(i, heads, ancestors[i], baseAncestors, base)", "TestByzantineSpecWalk"},
	{"fork-resolution-authority", "pkg/wsp/control_verify.go", "if err := checkResolution(parents, c, get); err != nil {", "if err := checkResolution(parents, c, get); err != nil && false {", "TestAuthorityAttackSmoke/fork-promotes-member"},
	{"control-work-limit", "pkg/wsp/chain.go", "if len(revs) > l.controls() {", "if len(revs) > l.controls() && false {", "TestScenarios/metadata-control-count"},
	{"skip-head-recheck", "app/write_attempt.go", "return latest, !sameHeads(heads, cur.heads), nil", "return latest, false && !sameHeads(heads, cur.heads), nil", "TestScenarios/contention-edit-exhausted"},
	{"premature-retry-exhaustion", "app/write.go", "maxRetries      = 3", "maxRetries      = 1", "TestScenarios/contention-edit-yield"},
	{"unbounded-retries", "app/write.go", "for attempt := range attempts {", "for attempt := 0; ; attempt++ {", "TestScenarios/contention-edit-exhausted"},
	{"discard-pull-context", "app/pull.go", "func (a *App) PullToFolder(ctx context.Context, env string, opts PullOptions) (written *WrittenFile, err error) {", "func (a *App) PullToFolder(ctx context.Context, env string, opts PullOptions) (written *WrittenFile, err error) { ctx = context.Background();", "TestActualContextCancellationRecovery/pull-file/blob-context-before"},
	{"permissive-wire-decoder", "pkg/wsp/codec.go", "func decodeCanonical(data []byte, v any) error {", "func decodeCanonical(data []byte, v any) error { if err := cbor.Unmarshal(data, v); err != nil { return invalid(\"decode: %v\", err) }; return nil;", "TestScenarios/wire-format-warm"},
	{"unsafe-output-overwrite", "app/files_write.go", "f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)", "f, err := root.OpenFile(native, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)", "TestScenarios/output-boundary-hardlink"},
	{"case-sensitive-environment-collision", "pkg/config/environments.go", "existing != except && strings.EqualFold(existing, name)", "existing != except && strings.Compare(existing, name) == 0", "TestScenarios/portable-config"},
	{"trailing-dot-environment", "pkg/environment/names.go", " || strings.HasSuffix(name, \".\")", " || false && strings.HasSuffix(name, \".\")", "TestScenarios/portable-config"},
	{"control-rejected-ref-dedup", "pkg/wsp/chain.go", "if ld.tried[rev] {", "if ld.tried[rev] && false {", "TestScenarios/metadata-control-duplicate"},
	{"state-work-limit", "pkg/wsp/state.go", "if len(revs) > view.limits.revisions() {", "if len(revs) > view.limits.revisions() && false {", "TestScenarios/metadata-state-count"},
	{"join-request-work-limit", "pkg/wsp/join.go", "for _, ref := range refs[:min(len(refs), storage.MaxRequestRefs)] {", "for _, ref := range refs {", "TestScenarios/request-flood"},
	{"request-conflict-display-cap", "app/join_requests.go", "out = append(out, *p)", "out = append(out, *p); if len(out) >= s.app.Limits.joinRequests() { break }", "TestScenarios/hidden-request-conflict"},
	{"push-drops-others-change", "app/push_apply.go", "if merged, ok := environment.MergeFile(key, plan.base, local, current); ok {", "if merged, ok := environment.MergeFile(key, plan.base, local, current); ok { merged = local;", "TestFileSwarmMatrix"},
	{"pull-replaces-change-here", "app/files_write.go", "if sum != prev && !replace {", "if sum != prev && !replace && false {", "TestFileSwarmMatrix"},
	{"rm-keeps-written-record", "app/push.go", "\t\tdelete(record, p)", "\t\t_, _ = record, p", "TestFileSwarmMatrix"},
	{"widening-skips-unlisted", "pkg/policy/widening.go", "\tfor _, g := range d.unlisted {\n\t\tif g.Action != EnvRead {", "\tfor _, g := range d.unlisted {\n\t\tif true || g.Action != EnvRead {", "TestByzantineSmoke"},
	{"join-widens", "pkg/wsp/control_merge.go", "if device, env, ok := now.NewReader(decisions); ok {", "if device, env, ok := now.NewReader(decisions); ok && false {", "TestByzantineSmoke"},
	{"one-taker-vouches", "app/access.go", "return listed == h.Digest || sv.Graph.Ancestors(listed)[h.Digest]\n\t\t}) {\n\t\t\treturn false, nil", "return listed == h.Digest || sv.Graph.Ancestors(listed)[h.Digest]\n\t\t}) {\n\t\t\tcontinue", "TestByzantineSmoke"},
	{"discarded-branch-voids-writes", "pkg/wsp/chain_membership.go", "return ok && all[from]", "return ok && all[from] && false", "TestByzantineSmoke"},
	{"merge-forgets-rename", "pkg/wsp/control_merge_branches.go", "if inBase && p.Name == base {", "if inBase {", "TestByzantineSmoke"},
	{"reuse-key-with-extra-reader", "pkg/protocol/keys.go", "return complete && in.Bundles[head].AuthorCurrent && slices.Equal(ids, in.Readers) && in.onlyReaders(head)", "return complete && in.Bundles[head].AuthorCurrent && len(Missing(in.Readers, ids)) == 0", "TestByzantineSmoke"},
	{"readers-ignore-policy", "app/access.go", "if d.Allowed(string(p.ID), policy.EnvRead, policy.Target{Env: resource}) {", "if true || d.Allowed(string(p.ID), policy.EnvRead, policy.Target{Env: resource}) {", "TestEnvAccessSmoke"},
	{"accept-revision-from-viewer", "app/writers.go", "may := d.Allowed(string(device), policy.EnvWrite, policy.Target{Env: resource})", "may := d.Allowed(string(device), policy.EnvWrite, policy.Target{Env: resource}) || true", "TestEnvAccessSmoke"},
	{"write-without-env-write", "app/access.go", "return d.Allowed(string(s.self()), policy.EnvWrite, policy.Target{Env: resource}), nil", "return d.Allowed(string(s.self()), policy.EnvWrite, policy.Target{Env: resource}) || true, nil", "TestEnvAccessSmoke"},
	{"list-hidden-environment", "app/catalog.go", "\t} else if !ok {\n\t\te.hidden = true", "\t} else if false && !ok {\n\t\te.hidden = true", "TestEnvAccessSmoke"},
	{"exposed-forgets-values", "app/exposed.go", "exposedTo[at][id] = true", "_ = exposedTo[at]", "TestEnvAccessSmoke"},
	{"exposed-ignores-key-chain", "app/exposed.go", "queue = append(queue, parent.Parents...)", "_ = parent", "TestEnvAccessSmoke"},
	{"join-request-signature", "pkg/wsp/join.go", "if err := signing.Verify(r.Signing, signing.DomainJoin, s.Body, s.Signature); err != nil {", "if err := signing.Verify(r.Signing, signing.DomainJoin, s.Body, s.Signature); err != nil && false {", "TestScenarios/request-signature-attack"},
}

// Mutation experiments edit only disposable copies. A compile error is not a
// killed mutant: the intended behavioral test must report an actual failure.
// controls holds the result of each scenario's unmodified control run.
var controls sync.Map // scenario -> *controlResult

type controlResult struct {
	once   sync.Once
	output []byte
	err    error
}

// controlRun runs scenario unmodified in repo, once per process.
func controlRun(t *testing.T, scenario, repo string, env []string) ([]byte, error) {
	t.Helper()
	v, _ := controls.LoadOrStore(scenario, &controlResult{})
	r := v.(*controlResult)
	r.once.Do(func() {
		// Windows needs just over five minutes for the complete compaction
		// control matrix. Keep all control cases and leave
		// headroom; a timeout still cannot count as killing the mutant.
		cmd := exec.Command("go", "test", "-json", "-p=1", "-count=1", "-timeout=10m", "-tags=fixture", "./test/simulation", "-run", "^"+scenario+"$")
		cmd.Dir = repo
		cmd.Env = env
		r.output, r.err = cmd.CombinedOutput()
	})
	return r.output, r.err
}

func TestOracleMutationExperiments(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_SIM_MUTATION") != "1" {
		t.Skip("set ENBU_SIM_MUTATION=1 for isolated source mutation experiments")
	}

	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range mutationCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Partition experiments, but run each experiment's complete control
			// and mutant scenario without inherited exploration partitions.
			shardCase(t)
			controlArtifacts, err := mutationArtifacts(knobsOf(t).artifacts, tc.name, "control")
			if err != nil {
				t.Fatal(err)
			}
			mutantArtifacts, err := mutationArtifacts(knobsOf(t).artifacts, tc.name, "mutant")
			if err != nil {
				t.Fatal(err)
			}
			env := append(os.Environ(), "GITHUB_SHA="+revision(t), "ENBU_SIM_MUTATION=0", "ENBU_SIM_EXPLORE=1", "ENBU_SIM_CASE_STRIDE=1", "ENBU_SIM_SHARDS=1", "ENBU_SIM_SHARD=0")
			// The unmodified control runs in this checkout, once per scenario:
			// every experiment of a scenario shares its result, and the build
			// cache already holds its packages.
			if output, err := controlRun(t, tc.scenario, repo, append(env, "ENBU_SIM_ARTIFACTS="+controlArtifacts)); err != nil {
				t.Fatalf("unmodified control failed; mutant cannot be scored: %v\n%s", err, output)
			}
			// The mutant replaces one file through a build overlay instead of a
			// copy of the tree: same paths, so only the mutated package and
			// what imports it are compiled again.
			path := filepath.Join(repo, tc.file)
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			b, e = mutationSource(b, tc.old, tc.new)
			if e != nil {
				t.Fatalf("%s: %v", tc.file, e)
			}
			dir := t.TempDir()
			mutated := filepath.Join(dir, filepath.Base(tc.file))
			if e := os.WriteFile(mutated, b, 0600); e != nil {
				t.Fatal(e)
			}
			overlay, e := json.Marshal(map[string]map[string]string{"Replace": {path: mutated}})
			if e != nil {
				t.Fatal(e)
			}
			overlayPath := filepath.Join(dir, "overlay.json")
			if e := os.WriteFile(overlayPath, overlay, 0600); e != nil {
				t.Fatal(e)
			}
			cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-p=1", "-count=1", "-timeout=10m", "-tags=fixture", "-overlay="+overlayPath, "./test/simulation", "-run", "^"+tc.scenario+"$")
			cmd.Dir = repo
			cmd.Env = slices.Concat(env, []string{"ENBU_SIM_ARTIFACTS=" + mutantArtifacts})
			out, e := cmd.CombinedOutput()
			if e == nil {
				t.Fatalf("mutant survived:\n%s", out)
			}
			killed := false
			for line := range bytes.SplitSeq(out, []byte("\n")) {
				var event struct{ Action, Test string }
				if json.Unmarshal(line, &event) == nil && event.Action == "fail" && event.Test == tc.scenario {
					killed = true
				}
			}
			if !killed {
				t.Fatalf("mutant did not fail the intended behavioral assertion:\n%s", out)
			}
		})
	}
}
