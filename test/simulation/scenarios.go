package simulation

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// scenario plays one story against a World whose devices already share an
// acknowledged revision.
type scenario func(w *World, ctx context.Context) error

type namedScenario struct {
	name string
	run  scenario // nil for a scenario run.go plays before the shared revision exists
}

// scenarioTable is every scenario a seed may pick. A seed names its scenario
// by index, so a new one goes at the end, and an old seed keeps its story.
func scenarioTable() []namedScenario {
	var table []namedScenario
	add := func(name string, run scenario) { table = append(table, namedScenario{name, run}) }
	cache := map[bool]string{false: "warm", true: "cold"}
	for _, mode := range []string{"witness", "all-stale", "compacted", "compacted-no-record", "compacted-old-data"} {
		for _, cold := range []bool{false, true} {
			add("disaster-"+mode+"-"+cache[cold], func(w *World, ctx context.Context) error { return w.DisasterRecovery(ctx, mode, cold) })
		}
	}
	add("portable-config", (*World).PortableConfig)
	for _, kind := range []string{"public", "hardlink", "canceled-hardlink", "removed-hardlink"} {
		add("output-boundary-"+kind, func(w *World, ctx context.Context) error { return w.OutputBoundary(ctx, kind) })
	}
	for _, cold := range []bool{false, true} {
		add("wire-format-"+cache[cold], func(w *World, ctx context.Context) error { return w.WireAttacks(ctx, cold) })
	}
	for _, op := range []string{"add", "edit", "delete", "import", "sync"} {
		for _, outcome := range []string{"exhausted", "yield"} {
			mode := op + "-" + outcome
			add("contention-"+mode, func(w *World, ctx context.Context) error { return w.Contention(ctx, mode) })
		}
	}
	for _, s := range []struct {
		name string
		run  func(*World, context.Context, *app.App, *app.App) error
	}{
		{"environments", (*World).scenarioEnvironments},
		{"history", (*World).scenarioHistory},
		{"membership", (*World).scenarioMembership},
		{"concurrent-keys", (*World).scenarioConcurrentKeys},
		{"conflicting-edits", (*World).scenarioConflictingEdits},
		{"control-fork", (*World).scenarioControlFork},
		{"trust-root", (*World).scenarioTrustRoot},
		{"write-faults", (*World).scenarioWriteFaults},
		{"read-faults", (*World).scenarioReadFaults},
		{"file-output", (*World).scenarioFileOutput},
		{"public-surface", (*World).scenarioPublicSurface},
		{"local-corruption", (*World).scenarioLocalCorruption},
		{"adversarial-storage", (*World).scenarioAdversarialStorage},
		{"delete-faults", (*World).scenarioDeleteFaults},
		{"partition-recovery", (*World).scenarioPartitionRecovery},
		{"stale-writer", (*World).scenarioStaleWriter},
		{"concurrent-environments", (*World).scenarioConcurrentEnvironments},
		{"concurrent-faults", (*World).scenarioConcurrentFaults},
	} {
		add(s.name, func(w *World, ctx context.Context) error {
			return s.run(w, ctx, w.Devices[0].App, w.Devices[1].App)
		})
	}
	add("forged-state-signature", (*World).StateSignatureAttack)
	add("team-incident", (*World).TeamIncident)
	add("team-migration", (*World).TeamMigration)
	add("locked-device", (*World).LockedDevice)
	add("rejected-edits", (*World).RejectedEdits)
	add("request-signature-attack", (*World).RequestSignatureAttack)
	add("refounding", (*World).Refounding)
	add("first-member", nil)
	add("secret-formats", (*World).SecretFormats)
	add("same-user-processes", (*World).LocalProcesses)
	add("lost-device-replacement", (*World).DeviceReplacement)
	for _, shared := range []bool{false, true} {
		name := map[bool]string{false: "multiple-workspaces", true: "shared-storage-workspaces"}[shared]
		add(name, func(w *World, ctx context.Context) error { return w.MultipleWorkspaces(ctx, shared) })
	}
	for _, mode := range []string{"control-count", "state-count", "compaction-count", "control-duplicate", "state-duplicate"} {
		add("metadata-"+mode, func(w *World, ctx context.Context) error { return w.MetadataFlood(ctx, mode) })
	}
	add("request-flood", (*World).RequestFlood)
	add("hidden-request-conflict", (*World).HiddenRequestConflict)
	add("partial-key-lost", func(w *World, ctx context.Context) error { return w.PartialKeys(ctx, "lost") })
	add("access-policy", (*World).AccessPolicy)
	return table
}

// Scenarios names the scenarios of scenarioTable, in its order.
var Scenarios = func() []string {
	var names []string
	for _, s := range scenarioTable() {
		names = append(names, s.name)
	}
	return names
}()

// parametricScenarios are the families the targeted tests name with their
// parameters in the name; no seed picks them.
var parametricScenarios = []struct {
	prefix string
	parse  func(rest []string) (scenario, bool)
}{
	{"retained-observer-", func(p []string) (scenario, bool) {
		if len(p) != 1 || !oneOf(p[0], "warm", "cold") {
			return nil, false
		}
		return func(w *World, ctx context.Context) error {
			return w.RetainedObserver(ctx, p[0] == "cold")
		}, true
	}},
	{"observer-control-", func(p []string) (scenario, bool) {
		if len(p) != 1 || !oneOf(p[0], "warm", "cold") {
			return nil, false
		}
		return func(w *World, ctx context.Context) error { return w.ObserverControlEquivocation(ctx, p[0] == "cold") }, true
	}},
	{"observer-state-", func(p []string) (scenario, bool) {
		if len(p) != 2 || !oneOf(p[0], "conflict", "disjoint") || !oneOf(p[1], "warm", "cold") {
			return nil, false
		}
		return func(w *World, ctx context.Context) error {
			return w.ObserverStateEquivocation(ctx, p[0] == "conflict", p[1] == "cold")
		}, true
	}},
	{"history-snapshot-", func(p []string) (scenario, bool) {
		if len(p) != 3 || !oneOf(p[2], "warm", "cold") {
			return nil, false
		}
		return func(w *World, ctx context.Context) error { return w.HistorySnapshot(ctx, p[0], p[1], p[2] == "cold") }, true
	}},
	{"storage-move-", func(p []string) (scenario, bool) {
		kind := strings.Join(p, "-")
		if !slices.Contains(StorageMoves, kind) {
			return nil, false
		}
		return func(w *World, ctx context.Context) error { return w.StorageMove(ctx, kind) }, true
	}},
}

func oneOf(s string, options ...string) bool {
	return slices.Contains(options, s)
}

// lookupScenario finds the scenario a name stands for.
func lookupScenario(name string) (scenario, error) {
	for _, s := range scenarioTable() {
		if s.name == name {
			if s.run == nil {
				return nil, fmt.Errorf("scenario %q is played during onboarding, not after it", name)
			}
			return s.run, nil
		}
	}
	for _, family := range parametricScenarios {
		if rest, ok := strings.CutPrefix(name, family.prefix); ok {
			if run, ok := family.parse(strings.Split(rest, "-")); ok {
				return run, nil
			}
			return nil, fmt.Errorf("invalid %sscenario %q", family.prefix, name)
		}
	}
	return nil, fmt.Errorf("unknown scenario %q", name)
}

func requireCode(e error, c apperr.Code) error {
	if ErrorCode(e) != string(c) {
		return fmt.Errorf("got %s want %s: %v", ErrorCode(e), c, e)
	}
	return nil
}

// Scenario plays the named scenario after the devices share a first
// acknowledged revision.
func (w *World) Scenario(ctx context.Context, name string) error {
	run, err := lookupScenario(name)
	if err != nil {
		return err
	}
	ctx = wsp.WithSerialHeadReads(ctx)
	if e := w.Devices[0].App.AddVariable(ctx, app.Env("default"), "", "BASE", "original"); e != nil {
		return e
	}
	w.Model["default"]["BASE"] = "original"
	return run(w, ctx)
}

func allowFork(e error) error {
	if ErrorCode(e) == string(apperr.CodeControlForked) {
		return nil
	}
	return e
}
