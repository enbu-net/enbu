package simulation

import (
	"context"
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

var Scenarios = []string{"disaster-witness-warm", "disaster-witness-cold", "disaster-all-stale-warm", "disaster-all-stale-cold", "disaster-compacted-warm", "disaster-compacted-cold", "disaster-compacted-no-record-warm", "disaster-compacted-no-record-cold", "disaster-compacted-old-data-warm", "disaster-compacted-old-data-cold", "portable-config", "output-boundary-public", "output-boundary-hardlink", "output-boundary-canceled-hardlink", "output-boundary-removed-hardlink", "wire-format-warm", "wire-format-cold", "contention-add-exhausted", "contention-add-yield", "contention-edit-exhausted", "contention-edit-yield", "contention-delete-exhausted", "contention-delete-yield", "contention-import-exhausted", "contention-import-yield", "contention-sync-exhausted", "contention-sync-yield", "environments", "history", "membership", "concurrent-keys", "conflicting-edits", "control-fork", "trust-root", "write-faults", "read-faults", "file-output", "public-surface", "local-corruption", "adversarial-storage", "delete-faults", "partition-recovery", "stale-writer", "concurrent-environments", "concurrent-faults", "forged-state-signature", "team-incident", "team-migration", "locked-device", "rejected-edits", "request-signature-attack", "refounding", "first-member", "secret-formats", "same-user-processes", "lost-device-replacement", "multiple-workspaces", "shared-storage-workspaces", "metadata-control-count", "metadata-state-count", "metadata-compaction-count", "metadata-control-duplicate", "metadata-state-duplicate", "request-flood", "hidden-request-conflict", "partial-key-lost", "access-policy"}

func requireCode(e error, c apperr.Code) error {
	if ErrorCode(e) != string(c) {
		return fmt.Errorf("got %s want %s: %v", ErrorCode(e), c, e)
	}
	return nil
}
func (w *World) Scenario(ctx context.Context, name string) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	a, b := w.Devices[0].App, w.Devices[1].App
	// Every scenario starts with a real acknowledged revision.
	if e := a.AddSecret(ctx, "default", "BASE", "original"); e != nil {
		return e
	}
	w.Model["default"]["BASE"] = "original"
	if name == "access-policy" {
		return w.AccessPolicy(ctx)
	}
	if after, ok0 := strings.CutPrefix(name, "retained-observer-"); ok0 {
		parts := strings.Split(after, "-")
		if len(parts) != 2 || parts[0] != "value" && parts[0] != "delete" || parts[1] != "warm" && parts[1] != "cold" {
			return fmt.Errorf("invalid retained observer scenario %q", name)
		}
		return w.RetainedObserver(ctx, parts[1] == "cold", parts[0] == "delete")
	}
	if name == "observer-control-cold" || name == "observer-control-warm" {
		return w.ObserverControlEquivocation(ctx, name == "observer-control-cold")
	}
	if after, ok0 := strings.CutPrefix(name, "observer-state-"); ok0 {
		parts := strings.Split(after, "-")
		if len(parts) != 2 || parts[0] != "conflict" && parts[0] != "disjoint" || parts[1] != "warm" && parts[1] != "cold" {
			return fmt.Errorf("invalid observer state scenario %q", name)
		}
		return w.ObserverStateEquivocation(ctx, parts[0] == "conflict", parts[1] == "cold")
	}
	if after, ok0 := strings.CutPrefix(name, "history-snapshot-"); ok0 {
		parts := strings.Split(after, "-")
		if len(parts) != 3 || parts[2] != "warm" && parts[2] != "cold" {
			return fmt.Errorf("invalid history snapshot scenario %q", name)
		}
		return w.HistorySnapshot(ctx, parts[0], parts[1], parts[2] == "cold")
	}
	if after, ok0 := strings.CutPrefix(name, "disaster-"); ok0 {
		mode := after
		cold := strings.HasSuffix(mode, "-cold")
		mode = strings.TrimSuffix(strings.TrimSuffix(mode, "-cold"), "-warm")
		return w.DisasterRecovery(ctx, mode, cold)
	}
	if after, ok0 := strings.CutPrefix(name, "metadata-"); ok0 {
		return w.MetadataFlood(ctx, after)
	}
	if after, ok0 := strings.CutPrefix(name, "contention-"); ok0 {
		return w.Contention(ctx, after)
	}
	if after, ok0 := strings.CutPrefix(name, "output-boundary-"); ok0 {
		return w.OutputBoundary(ctx, after)
	}
	if strings.HasPrefix(name, "wire-format-") {
		return w.WireAttacks(ctx, name == "wire-format-cold")
	}
	if after, ok0 := strings.CutPrefix(name, "partial-key-"); ok0 {
		return w.PartialKeys(ctx, after)
	}
	switch name {
	case "portable-config":
		return w.PortableConfig(ctx)
	case "hidden-request-conflict":
		return w.HiddenRequestConflict(ctx)
	case "request-flood":
		return w.RequestFlood(ctx)
	case "multiple-workspaces":
		return w.MultipleWorkspaces(ctx, false)
	case "shared-storage-workspaces":
		return w.MultipleWorkspaces(ctx, true)
	case "lost-device-replacement":
		return w.DeviceReplacement(ctx)
	case "same-user-processes":
		return w.LocalProcesses(ctx)
	case "secret-formats":
		return w.SecretFormats(ctx)
	case "refounding":
		return w.Refounding(ctx)
	case "request-signature-attack":
		return w.RequestSignatureAttack(ctx)
	case "rejected-edits":
		return w.RejectedEdits(ctx)
	case "locked-device":
		return w.LockedDevice(ctx)
	case "team-migration":
		return w.TeamMigration(ctx)
	case "team-incident":
		return w.TeamIncident(ctx)
	case "forged-state-signature":
		return w.StateSignatureAttack(ctx)
	case "environments":
		return w.scenarioEnvironments(ctx, a, b)
	case "history":
		return w.scenarioHistory(ctx, a, b)
	case "membership":
		return w.scenarioMembership(ctx, a, b)
	case "concurrent-keys":
		return w.scenarioConcurrentKeys(ctx, a, b)
	case "conflicting-edits":
		return w.scenarioConflictingEdits(ctx, a, b)
	case "control-fork":
		return w.scenarioControlFork(ctx, a, b)
	case "trust-root":
		return w.scenarioTrustRoot(ctx, a, b)
	case "write-faults":
		return w.scenarioWriteFaults(ctx, a, b)
	case "read-faults":
		return w.scenarioReadFaults(ctx, a, b)
	case "file-output":
		return w.scenarioFileOutput(ctx, a, b)
	case "public-surface":
		return w.scenarioPublicSurface(ctx, a, b)
	case "local-corruption":
		return w.scenarioLocalCorruption(ctx, a, b)
	case "adversarial-storage":
		return w.scenarioAdversarialStorage(ctx, a, b)
	case "delete-faults":
		return w.scenarioDeleteFaults(ctx, a, b)
	case "partition-recovery":
		return w.scenarioPartitionRecovery(ctx, a, b)
	case "stale-writer":
		return w.scenarioStaleWriter(ctx, a, b)
	case "concurrent-environments":
		return w.scenarioConcurrentEnvironments(ctx, a, b)
	case "concurrent-faults":
		return w.scenarioConcurrentFaults(ctx, a, b)
	default:
		return fmt.Errorf("unknown scenario %q", name)
	}
}

func allowFork(e error) error {
	if ErrorCode(e) == string(apperr.CodeControlForked) {
		return nil
	}
	return e
}
