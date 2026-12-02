package simulation

import (
	"context"
	"fmt"
	"reflect"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

type TeamCase struct{ Control, Write string }

var TeamWrites = []string{"add", "edit", "delete", "import", "sync", "restore"}

var TeamControls = []string{"approve-joiner", "remove-other", "remove-writer", "promote-other", "demote-writer"}

// TeamCase overlaps membership administration with a separate member's write.
// Revocation can discard an unaccepted old-control branch; it cannot discard
// unrelated accepted data or authorize any new write by the removed device.
func (w *World) TeamCase(ctx context.Context, c TeamCase) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	a, b := w.Devices[0].App, w.Devices[1].App
	before := map[string]string{"BASE": "original", "UNRELATED": "acknowledged"}
	if c.Write == "restore" {
		historical := clone(before)
		historical["BASE"] = "historical"
		if _, err := a.ImportVariables(ctx, app.Env("default"), historical, true); err != nil {
			return err
		}
	}
	if _, err := a.ImportVariables(ctx, app.Env("default"), before, true); err != nil {
		return err
	}
	w.Model["default"] = clone(before)
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	switch c.Control {
	case "approve-joiner":
		if err := a.RemoveMember(ctx, w.Devices[3].ID); err != nil {
			return err
		}
		if _, err := w.Devices[3].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
			return err
		}
	case "demote-writer":
		if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
			return err
		}
	}
	control := func(int) error {
		switch c.Control {
		case "approve-joiner":
			return a.ApproveMember(ctx, w.Devices[3].ID, "")
		case "remove-other":
			return a.RemoveMember(ctx, w.Devices[2].ID)
		case "remove-writer":
			return a.RemoveMember(ctx, w.Devices[1].ID)
		case "promote-other":
			return a.SetRole(ctx, w.Devices[2].ID, "admin", "", true)
		case "demote-writer":
			return a.SetRole(ctx, w.Devices[1].ID, "admin", "", false)
		default:
			return fmt.Errorf("unknown team control %s", c.Control)
		}
	}
	after := clone(before)
	write := func(int) error {
		switch c.Write {
		case "add":
			return b.AddVariable(ctx, app.Env("default"), "", "NEW", "changed")
		case "edit":
			return b.EditVariable(ctx, app.Env("default"), "", "BASE", "changed")
		case "delete":
			return b.DeleteVariable(ctx, app.Env("default"), "", "BASE")
		case "import":
			_, err := b.ImportVariables(ctx, app.Env("default"), map[string]string{"BASE": "changed"}, true)
			return err
		case "sync":
			return b.SyncEnvironment(ctx, "default")
		case "restore":
			return b.RestoreHistory(ctx, "default", 1)
		default:
			return fmt.Errorf("unknown team write %s", c.Write)
		}
	}
	switch c.Write {
	case "add":
		after["NEW"] = "changed"
	case "edit", "import":
		after["BASE"] = "changed"
	case "delete":
		delete(after, "BASE")
	case "restore":
		after["BASE"] = "historical"
	}
	results, err := w.runBatch(ctx, "publish", []func(int) error{control, write})
	if err != nil {
		return err
	}
	removalRace := c.Control == "remove-writer" && apperr.Is(results[0], apperr.CodeRemovalWriteRace)
	if results[0] != nil && !removalRace {
		return fmt.Errorf("team control %+v: %w", c, results[0])
	}
	if results[1] != nil && (c.Control != "remove-writer" || ErrorCode(results[1]) != string(apperr.CodeNotMember)) {
		return fmt.Errorf("team writer %+v: %w", c, results[1])
	}
	removed := -1
	switch c.Control {
	case "remove-writer":
		removed = 1
	case "remove-other":
		removed = 2
	}
	if removed >= 0 {
		if err := requireCode(w.Devices[removed].App.AddVariable(ctx, app.Env("default"), "", "UNAUTHORIZED", "x"), apperr.CodeNotMember); err != nil {
			return err
		}
		if _, err := w.Devices[removed].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
			return fmt.Errorf("removed device can still read: %v", err)
		}
	}
	got, err := a.ListVariables(ctx, "default", "")
	if err != nil {
		return err
	}
	want := after
	if c.Control == "remove-writer" {
		if !reflect.DeepEqual(got, before) && !reflect.DeepEqual(got, after) {
			return fmt.Errorf("revocation lost unrelated state: got %v", got)
		}
		if removalRace && results[1] == nil && !reflect.DeepEqual(got, after) {
			params := apperr.PayloadOf(results[0]).Params
			env, revision, _ := strings.Cut(params["targets"], " ")
			preview, err := a.ReviewRemovedRevision(ctx, env, revision, "")
			if err != nil {
				return fmt.Errorf("previewing acknowledged change: %w", err)
			}
			if _, err := a.ReviewRemovedRevision(ctx, env, revision, preview.Baseline); err != nil {
				return fmt.Errorf("acknowledged change could not be recovered: %w", err)
			}
			recovered, err := a.ListVariables(ctx, "default", "")
			if err != nil || !reflect.DeepEqual(recovered, after) {
				return fmt.Errorf("review failed to preserve acknowledged change: %v, %w", recovered, err)
			}
			got = recovered
		}
		want = clone(got)
	} else if !reflect.DeepEqual(got, after) {
		return fmt.Errorf("membership race lost acknowledged write: got %v want %v", got, after)
	}
	if err := w.Tape.Observe("team-result", []any{c, before, after}, []any{got, ErrorCode(results[1])}); err != nil {
		return err
	}
	w.Model["default"] = want
	if c.Control == "approve-joiner" {
		// Re-encryption and a concurrent write can leave sibling heads
		// whose common base predates the returning member's access. That
		// device must retain every differing value until an existing member
		// with the old key syncs the heads; it must never guess a base.
		joined, readErr := w.Devices[3].App.ListVariables(ctx, "default", "")
		if err := w.Tape.Observe("joiner-read", c, []any{joined, ErrorCode(readErr)}); err != nil {
			return err
		}
		if readErr == nil {
			if !reflect.DeepEqual(joined, after) {
				return fmt.Errorf("joined device lost committed change: got %v want %v", joined, after)
			}
		} else {
			if err := requireCode(readErr, apperr.CodeEditConflict); err != nil {
				return err
			}
			set, err := w.Devices[3].App.ListConflicts(ctx, "default")
			if err != nil {
				return err
			}
			expectedCandidates := map[string]map[app.ConflictCandidate]bool{}
			keys := map[string]bool{}
			for key := range before {
				keys[key] = true
			}
			for key := range after {
				keys[key] = true
			}
			for key := range keys {
				old, oldOK := before[key]
				next, nextOK := after[key]
				if old != next || oldOK != nextOK {
					expectedCandidates[key] = map[app.ConflictCandidate]bool{{Value: old, Deleted: !oldOK}: true, {Value: next, Deleted: !nextOK}: true}
				}
			}
			actualCandidates := map[string]map[app.ConflictCandidate]bool{}
			for _, conflict := range set.Conflicts {
				actualCandidates[conflict.Key] = map[app.ConflictCandidate]bool{}
				for _, candidate := range conflict.Candidates {
					actualCandidates[conflict.Key][candidate] = true
				}
			}
			if !reflect.DeepEqual(actualCandidates, expectedCandidates) {
				return fmt.Errorf("joiner conflict candidates got %v want %v", actualCandidates, expectedCandidates)
			}
		}
		if err := a.SyncEnvironment(ctx, "default"); err != nil {
			return err
		}
	}
	members, err := a.ListMembers(ctx)
	if err != nil {
		return err
	}
	actual := map[string]bool{}
	for _, member := range members {
		actual[member.DeviceID] = member.ManagesMembers
	}
	expected := map[string]bool{}
	for i, d := range w.Devices {
		if i != removed {
			expected[d.ID] = i == 0 || (i == 2 && c.Control == "promote-other")
		}
	}
	if !reflect.DeepEqual(actual, expected) {
		return fmt.Errorf("team membership: got %v want %v", actual, expected)
	}
	if removed >= 0 {
		if _, err := w.Devices[removed].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
			return err
		}
		if err := a.ApproveMember(ctx, w.Devices[removed].ID, ""); err != nil {
			return err
		}
		if err := w.Check(ctx, "default"); err != nil {
			return err
		}
		if err := w.Devices[removed].App.AddVariable(ctx, app.Env("default"), "", "AFTER_READMISSION", "new-control"); err != nil {
			return err
		}
		w.Model["default"]["AFTER_READMISSION"] = "new-control"
	}
	return w.Check(ctx, "default")
}
