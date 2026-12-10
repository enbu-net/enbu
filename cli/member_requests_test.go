package cli

import "testing"

func TestMemberRejectAndDeleteOldRequests(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	_, bobPrint := requestJoin(t, newJoiner(t, alice))
	carolID, _ := requestJoin(t, newJoiner(t, alice))
	rejected := executeJSON(t, NewWithApp("test", alice), "member", "reject", "--device", bobPrint, "--json")
	if got := objectField(t, rejected, "data")["deleted"]; got != float64(1) {
		t.Fatalf("deleted = %v", got)
	}
	requests := list(t, alice, "member", "requests", "--json")
	if len(requests) != 1 || requests[0].(map[string]any)["device_id"] != carolID {
		t.Fatalf("requests after rejecting bob = %v", requests)
	}
	// Carol asked just now, so nothing is a day old.
	deleted := executeJSON(t, NewWithApp("test", alice), "member", "requests", "--delete-older-than", "1", "--json")
	if got := objectField(t, deleted, "data")["deleted"]; got != float64(0) {
		t.Fatalf("deleted = %v", got)
	}
	cmd := NewWithApp("test", alice)
	cmd.SetArgs([]string{"member", "requests", "--delete-older-than", "0", "--json"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("deleted requests of no age")
	}
	if left := list(t, alice, "member", "requests", "--json"); len(left) != 1 {
		t.Fatalf("requests = %v", left)
	}
}

func TestOneTargetPerDevice(t *testing.T) {
	t.Parallel()
	got := oneTargetPerDevice([]memberTarget{{deviceID: "b", detail: "new key"}, {deviceID: "a"}, {deviceID: "b", detail: "old key"}})
	if len(got) != 2 || got[0].deviceID != "b" || got[0].detail != "new key" || got[1].deviceID != "a" {
		t.Fatalf("targets = %+v", got)
	}
}

// A single pending device is still shown, and kept, until the admin says yes.
func TestRejectingTheOnlyRequestAsksFirst(t *testing.T) {
	t.Parallel()
	alice := newFounder(t)
	requestJoin(t, newJoiner(t, alice))
	cmd := NewWithApp("test", alice)
	withTerminal(t, "n\n")(cmd)
	cmd.SetArgs([]string{"member", "reject"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("rejected without confirmation")
	}
	if left := list(t, alice, "member", "requests", "--json"); len(left) != 1 {
		t.Fatalf("requests after cancelling = %v", left)
	}
	cmd = NewWithApp("test", alice)
	withTerminal(t, "y\n")(cmd)
	cmd.SetArgs([]string{"member", "reject"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if left := list(t, alice, "member", "requests", "--json"); len(left) != 0 {
		t.Fatalf("requests after confirming = %v", left)
	}
}
