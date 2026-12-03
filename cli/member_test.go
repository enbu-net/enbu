package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/spf13/cobra"
)

// newFounder is a bootstrapped workspace whose only member is the test app.
func newFounder(t *testing.T) *app.App {
	t.Helper()
	a, _ := newSeededApp(t, map[string]string{"KEY": "value"})
	// A no-op when the workspace was initialized through the real flow.
	if err := apptest.Control(context.Background(), a.Storage, a.RepositoryDir, a.Identities); err != nil {
		t.Fatal(err)
	}
	return a
}

// newJoiner is another machine of the same repository: same storage and the
// committed enbu.toml, its own keys.
func newJoiner(t *testing.T, founder *app.App) *app.App {
	t.Helper()
	dir := t.TempDir()
	shared, err := os.ReadFile(filepath.Join(founder.RepositoryDir, "enbu.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "enbu.toml"), shared, 0o644); err != nil {
		t.Fatal(err)
	}
	return &app.App{Storage: founder.Storage, TokenProvider: &deleteTestTokenProvider{}, RepoDetector: &deleteTestRepoDetector{},
		Identities: &apptest.Identities{}, RepositoryDir: dir, DataDir: t.TempDir()}
}

// requestJoin leaves a join request the way `enbu init` does for a new device.
func requestJoin(t *testing.T, b *app.App) (deviceID, fingerprint string) {
	t.Helper()
	id, err := apptest.JoinRequest(context.Background(), b.Storage, testWorkspaceID, b.Identities, clock.New())
	if err != nil {
		t.Fatal(err)
	}
	return id, signing.DeviceID(id).Fingerprint()
}

func list(t *testing.T, a *app.App, args ...string) []any {
	t.Helper()
	env := executeJSON(t, NewWithApp("test", a), args...)
	data := objectField(t, env, "data")
	key := args[1]
	if key == "list" {
		key = "members"
	}
	items, _ := data[key].([]any)
	return items
}

func TestMemberApproveFlow(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	deviceID, fingerprint := requestJoin(t, bob)

	requests := list(t, alice, "member", "requests", "--json")
	if len(requests) != 1 || requests[0].(map[string]any)["device_id"] != deviceID {
		t.Fatalf("requests = %v", requests)
	}
	// The fingerprint a person reads aloud is enough to pick the device.
	approved := executeJSON(t, NewWithApp("test", alice), "member", "approve", "--device", fingerprint, "--json")
	if got := stringField(t, objectField(t, approved, "data"), "action"); got != "approve" {
		t.Fatalf("action = %q", got)
	}
	if left := list(t, alice, "member", "requests", "--json"); len(left) != 0 {
		t.Fatalf("approved request still listed: %v", left)
	}
	if members := list(t, alice, "member", "list", "--json"); len(members) != 2 {
		t.Fatalf("members = %v", members)
	}

	executeJSON(t, NewWithApp("test", alice), "member", "remove", "--device", deviceID, "--json")
	if members := list(t, alice, "member", "list", "--json"); len(members) != 1 {
		t.Fatalf("members after removal = %v", members)
	}
}

func TestMemberCommandsNeedExplicitDeviceWithoutTerminal(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	for range 2 {
		requestJoin(t, newJoiner(t, alice))
	}
	// Two candidates and no terminal: refuse rather than guess.
	cmd := NewWithApp("test", alice)
	cmd.SetArgs([]string{"member", "approve", "--json"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("approved without choosing a device")
	}
	if left := list(t, alice, "member", "requests", "--json"); len(left) != 2 {
		t.Fatalf("a request was approved implicitly: %v", left)
	}
	cmd = NewWithApp("test", alice)
	cmd.SetArgs([]string{"member", "approve", "--device", "0000-0000-0000-0000-0000", "--json"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("approved a device that never asked")
	}
}

func TestMemberRemoveLastAdminFails(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	members := list(t, alice, "member", "list", "--json")
	id := members[0].(map[string]any)["device_id"].(string)
	cmd := NewWithApp("test", alice)
	cmd.SetArgs([]string{"member", "remove", "--device", id, "--json"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("removed the only admin")
	}
}

func TestMemberRoleAdminGivesAndTakes(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	deviceID, _ := requestJoin(t, bob)
	executeJSON(t, NewWithApp("test", alice), "member", "approve", "--device", deviceID, "--json")

	adminOf := func() bool {
		for _, m := range list(t, alice, "member", "list", "--json") {
			if m.(map[string]any)["device_id"] == deviceID {
				return m.(map[string]any)["manages_members"] == true
			}
		}
		t.Fatal("device is not a member")
		return false
	}
	executeJSON(t, NewWithApp("test", alice), "member", "role", "admin", "--device", deviceID, "--json")
	if !adminOf() {
		t.Fatal("grant did not make the device an admin")
	}
	executeJSON(t, NewWithApp("test", alice), "member", "role", "admin", "--device", deviceID, "--remove", "--json")
	if adminOf() {
		t.Fatal("revoke did not remove the admin right")
	}
	// The workspace always keeps one admin.
	self := list(t, alice, "member", "list", "--json")[0].(map[string]any)
	for _, m := range list(t, alice, "member", "list", "--json") {
		if m.(map[string]any)["self"] == true {
			self = m.(map[string]any)
		}
	}
	cmd := NewWithApp("test", alice)
	cmd.SetArgs([]string{"member", "role", "admin", "--device", self["device_id"].(string), "--remove", "--json"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("the last admin was demoted")
	}
}

// withTerminal makes the prompts believe stdio is a terminal and answers them.
// withTerminal makes a command read answer from a person at a terminal.
func withTerminal(t *testing.T, answer string) func(*cobra.Command) {
	t.Helper()
	return func(c *cobra.Command) {
		c.SetIn(ttyReader{strings.NewReader(answer)})
		c.SetErr(ttyWriter{c.ErrOrStderr()})
	}
}

// ttyReader and ttyWriter stand in for a terminal's input and output.
type ttyReader struct{ io.Reader }

func (ttyReader) IsTerminal() bool { return true }

type ttyWriter struct{ io.Writer }

func (ttyWriter) IsTerminal() bool { return true }

// Approving at a terminal needs the fingerprint the person sent, pasted in
// any case and with or without separators; anything else approves nothing.
func TestApproveAsksToPasteTheFingerprint(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		answer   func(fingerprint string) string
		approved bool
	}{
		"as shown":          {func(fp string) string { return fp + "\n" }, true},
		"upper, no dashes":  {func(fp string) string { return strings.ToUpper(strings.ReplaceAll(fp, "-", "")) + "\n" }, true},
		"with spaces":       {func(fp string) string { return "  " + strings.ReplaceAll(fp, "-", " ") + "\n" }, true},
		"y is not enough":   {func(string) string { return "y\n" }, false},
		"just enter":        {func(string) string { return "\n" }, false},
		"end of input":      {func(string) string { return "" }, false},
		"another device's":  {func(fp string) string { return otherDigit(fp[:1]) + fp[1:] + "\n" }, false},
		"only the first 20": {func(fp string) string { return fp[:24] + "\n" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			alice := newFounder(t)
			_, fingerprint := requestJoin(t, newJoiner(t, alice))
			in := withTerminal(t, tc.answer(fingerprint))
			cmd := NewWithApp("test", alice)
			in(cmd)
			cmd.SetArgs([]string{"member", "approve"}) // a single candidate skips the list
			err := cmd.Execute()
			members := len(list(t, alice, "member", "list", "--json"))
			if tc.approved && (err != nil || members != 2) {
				t.Fatalf("approval refused: %v (%d members)", err, members)
			}
			if !tc.approved && (err == nil || members != 1) {
				t.Fatalf("approved without the fingerprint: %v (%d members)", err, members)
			}
		})
	}
}

func TestYesSkipsTheConfirmationButNotTheChoice(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	requestJoin(t, newJoiner(t, alice))
	in := withTerminal(t, "") // no answer is ever given
	cmd := NewWithApp("test", alice)
	in(cmd)
	cmd.SetArgs([]string{"member", "approve", "--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if got := len(list(t, alice, "member", "list", "--json")); got != 2 {
		t.Fatalf("members = %d", got)
	}
}

func TestExplicitDeviceNeedsNoPrompt(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	id, _ := requestJoin(t, newJoiner(t, alice))
	in := withTerminal(t, "")
	cmd := NewWithApp("test", alice)
	in(cmd)
	cmd.SetArgs([]string{"member", "approve", "--device", id})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("naming the device is the decision: %v", err)
	}
}

func TestGrantingAdminAsksForConfirmation(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	id, _ := requestJoin(t, bob)
	executeJSON(t, NewWithApp("test", alice), "member", "approve", "--device", id, "--json")
	in := withTerminal(t, "n\n")
	cmd := NewWithApp("test", alice)
	in(cmd)
	cmd.SetArgs([]string{"member", "role", "admin"}) // bob is the only other member
	if err := cmd.Execute(); err == nil {
		t.Fatal("an admin was granted without confirmation")
	}
	for _, m := range list(t, alice, "member", "list", "--json") {
		if m.(map[string]any)["device_id"] == id && m.(map[string]any)["manages_members"] == true {
			t.Fatal("the device became an admin anyway")
		}
	}
}

// Naming this device by fingerprint is a mistake worth explaining, not an
// unknown device.
func TestMemberCommandsExplainWhyThisDeviceIsNotOffered(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	var self map[string]any
	for _, m := range list(t, alice, "member", "list", "--json") {
		if m.(map[string]any)["self"] == true {
			self = m.(map[string]any)
		}
	}
	for _, args := range [][]string{
		{"member", "remove", "--device", self["fingerprint"].(string), "--yes", "--json"},
	} {
		cmd := NewWithApp("test", alice)
		cmd.SetArgs(args)
		err := cmd.Execute()
		if err == nil || !strings.Contains(err.Error(), "this device") {
			t.Fatalf("%v: err = %v", args, err)
		}
	}
}

// Running a member change again finishes a re-encryption that stopped part
// way: approving a member or removing a removed device succeeds, while a
// device that was never a member is still unknown.
func TestMemberChangesCanRunAgain(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	id, fingerprint := requestJoin(t, bob)
	run := func(args ...string) (string, error) {
		cmd := NewWithApp("test", alice)
		var out strings.Builder
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.Execute()
		return out.String(), err
	}
	if _, err := run("member", "approve", "--device", id); err != nil {
		t.Fatal(err)
	}
	out, err := run("member", "approve", "--device", fingerprint)
	if err != nil || !strings.Contains(out, "already a member") {
		t.Fatalf("approving again: %q %v", out, err)
	}
	if _, err := run("member", "remove", "--device", id, "--yes"); err != nil {
		t.Fatal(err)
	}
	out, err = run("member", "remove", "--device", id)
	if err != nil || !strings.Contains(out, "already removed") {
		t.Fatalf("removing again: %q %v", out, err)
	}
	if _, err := run("member", "remove", "--device", strings.Repeat("0", 64)); err == nil {
		t.Fatal("removing a device that was never a member succeeded")
	}
}

func TestFinishMemberChangeNamesTheCommand(t *testing.T) {
	t.Parallel()
	cmd := &cobra.Command{}
	var out strings.Builder
	cmd.SetErr(&out)
	err := apperr.New(apperr.CodeReencryptIncomplete, "incomplete", nil)
	if got := finishMemberChange(cmd, "remove", "abc", err); !errors.Is(got, err) {
		t.Fatalf("error = %v", got)
	}
	if !strings.Contains(out.String(), "enbu member remove --device abc") {
		t.Fatalf("hint = %q", out.String())
	}
	out.Reset()
	_ = finishMemberChange(cmd, "remove", "abc", apperr.New(apperr.CodeUnavailable, "down", nil))
	if out.Len() != 0 {
		t.Fatalf("hint for another error: %q", out.String())
	}
}

// A member who may not read an environment sees how many are hidden, not
// their names.
func TestSwitchListCountsHiddenEnvironments(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	deviceID, _ := requestJoin(t, bob)
	if err := alice.ApproveMember(ctx, deviceID, ""); err != nil {
		t.Fatal(err)
	}
	if err := alice.CreateEnvironment(ctx, "prod"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RestrictEnvironment(ctx, "prod", true); err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, bob, "", "switch", "--list")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "prod") || !strings.Contains(out, "1 more environment is hidden") {
		t.Fatalf("bob's list:\n%s", out)
	}
	data := objectField(t, executeJSON(t, NewWithApp("test", bob), "switch", "--list", "--json"), "data")
	if hidden, _ := data["hidden"].(float64); hidden != 1 {
		t.Fatalf("hidden = %v", data["hidden"])
	}
	// alice reads prod, so nothing is hidden from her.
	if out, _, err := run(t, alice, "", "switch", "--list"); err != nil || !strings.Contains(out, "prod") || strings.Contains(out, "hidden") {
		t.Fatalf("alice's list: %v\n%s", err, out)
	}
}

func TestHistoryExposedListsWhatARemovedDeviceRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice := newFounder(t)
	bob := newJoiner(t, alice)
	deviceID, fingerprint := requestJoin(t, bob)
	if err := alice.ApproveMember(ctx, deviceID, "bob-laptop"); err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, alice, "", "history", "exposed"); err != nil || !strings.Contains(out, "No value") {
		t.Fatalf("before the removal: %v\n%s", err, out)
	}
	// Taking access away points to the list.
	if out, _, err := run(t, alice, "", "member", "role", "member", "--device", deviceID, "--remove", "--yes"); err != nil || !strings.Contains(out, "`enbu history exposed --env <environment>`") {
		t.Fatalf("revoking member: %v\n%s", err, out)
	}
	if out, _, err := run(t, alice, "", "member", "remove", "--device", deviceID, "--yes"); err != nil || !strings.Contains(out, "enbu history exposed") {
		t.Fatalf("removing: %v\n%s", err, out)
	}
	out, _, err := run(t, alice, "", "history", "exposed")
	if err != nil || !strings.Contains(out, ".env  KEY  (bob-laptop "+fingerprint+", removed)") {
		t.Fatalf("after the removal: %v\n%s", err, out)
	}
	data := objectField(t, executeJSON(t, NewWithApp("test", alice), "history", "exposed", "--json"), "data")
	if exposed, _ := data["exposed"].([]any); len(exposed) != 1 {
		t.Fatalf("exposed = %v", data["exposed"])
	}
}

// Two requests that share a fingerprint are never approved by it.
func TestChooseRefusesAFingerprintTwoDevicesShare(t *testing.T) {
	t.Parallel()
	fp := "aaaa-bbbb-cccc-dddd-eeee-ffff-0000-1111"
	candidates := []memberTarget{{deviceID: "one", fingerprint: fp}, {deviceID: "two", fingerprint: fp}}
	if _, err := choose(NewWithApp("test", newFounder(t)), fp, "", candidates); err == nil {
		t.Fatal("chose one of two devices with the same fingerprint")
	}
	if got, err := choose(NewWithApp("test", newFounder(t)), "two", "", candidates); err != nil || got.deviceID != "two" {
		t.Fatalf("by device ID = %v, %v", got, err)
	}
}

// otherDigit is a hex digit other than d.
func otherDigit(d string) string {
	if d == "0" {
		return "1"
	}
	return "0"
}
