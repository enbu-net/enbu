package cli

import (
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/app"
)

// pushMessages tells the user what the push did.
func pushMessages(r *app.PushResult) []string {
	if len(r.Pushed) == 0 {
		if r.Updated {
			return append([]string{"No file changed here. Brought the environment up to date for the current members."}, app.WarningMessages(r.Warnings)...)
		}
		return append([]string{"Nothing to push: no file changed here."}, app.WarningMessages(r.Warnings)...)
	}
	out := []string{fmt.Sprintf("Pushed %d file(s): %s", len(r.Pushed), strings.Join(r.Pushed, ", "))}
	if len(r.Merged) > 0 {
		out = append(out, "Merged changes from others into: "+strings.Join(r.Merged, ", "))
	}
	if len(r.Unmerged) > 0 {
		out = append(out, fmt.Sprintf("Changed here again during the push, so not updated: %s (pull brings the merged content)", strings.Join(r.Unmerged, ", ")))
	}
	return append(out, app.WarningMessages(r.Warnings)...)
}

// pullMessages tells the user what the pull did.
func pullMessages(w *app.WrittenFile) []string {
	var out []string
	if len(w.Files.Written) > 0 {
		out = append(out, fmt.Sprintf("Wrote %d file(s): %s", len(w.Files.Written), strings.Join(w.Files.Written, ", ")))
	}
	if len(w.Files.Removed) > 0 {
		out = append(out, fmt.Sprintf("Removed %d file(s) no longer in the environment: %s", len(w.Files.Removed), strings.Join(w.Files.Removed, ", ")))
	}
	if len(w.Files.Blocked) > 0 {
		out = append(out, fmt.Sprintf("Did not replace %d file(s) changed here or not written by enbu: %s (pull --replace overwrites them)", len(w.Files.Blocked), strings.Join(w.Files.Blocked, ", ")))
	}
	if len(w.Files.Pending) > 0 {
		out = append(out, fmt.Sprintf("Not written yet, waiting for your confirmation: %s (pull --yes saves them)", strings.Join(w.Files.Pending, ", ")))
	}
	return append(out, app.WarningMessages(w.Files.Warnings)...)
}
