package policy

import (
	"errors"
	"slices"
	"testing"
)

func TestCheckWideningNeedsACurrentReader(t *testing.T) {
	t.Parallel()
	r := team()
	strict := evaluate(t, compileDefault(t), r)
	generous := evaluate(t, compile(t, generousPolicy), r)

	err := CheckWidening(strict, generous, []string{"admin"})
	var we *WideningError
	if !errors.As(err, &we) || we.Env != "prod" || we.Device != "admin" {
		t.Fatalf("admin widening prod alone: err = %v, want a WideningError for admin on prod", err)
	}
	if err := CheckWidening(strict, generous, []string{"admin", "ops"}); err != nil {
		t.Errorf("signed by a prod reader too: %v", err)
	}
	narrowed := team()
	narrowed.Bindings = slices.DeleteFunc(narrowed.Bindings, func(b Binding) bool { return b.Device == "guest" })
	if err := CheckWidening(strict, evaluate(t, compileDefault(t), narrowed), []string{"dev"}); err != nil {
		t.Errorf("narrowing needs no reader: %v", err)
	}
}

func TestViewerPromotionNeedsAReaderEvenWhenReadersAreUnchanged(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	r := team()
	before := evaluate(t, p, r)
	r.Bindings = append(r.Bindings, Binding{Device: "guest", Role: "editor", Env: "prod"})
	after := evaluate(t, p, r)
	if _, _, ok := after.NewReader([]*Decision{before}); ok {
		t.Fatal("promotion added a reader")
	}
	var we *WideningError
	if err := CheckWidening(before, after, []string{"admin"}); !errors.As(err, &we) || we.Action != EnvWrite || we.Env != "prod" {
		t.Fatal(err)
	}
	if err := CheckWidening(before, after, []string{"ops"}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckWideningLetsAReaderCreateAnEnvironment(t *testing.T) {
	t.Parallel()
	before := team()
	after := team()
	after.Envs = append(after.Envs, Env{ID: "new", Labels: []string{"restricted"}})
	after.Bindings = append(after.Bindings, Binding{Device: "dev", Role: "editor", Env: "new"})
	p := compileDefault(t)
	if err := CheckWidening(evaluate(t, p, before), evaluate(t, p, after), []string{"dev"}); err != nil {
		t.Errorf("creating an environment: %v", err)
	}
}

// An environment the roster does not list is read by whoever reads
// UnlistedEnv, so the rule holds there too: an admin who is not a member may
// not make itself one, list an environment with a role for itself, or stop
// listing one it could not read.
func TestCheckWideningCoversUnlistedEnvironments(t *testing.T) {
	t.Parallel()
	p := compileDefault(t)
	before := team()
	before.Bindings = slices.DeleteFunc(before.Bindings, func(b Binding) bool { return b.Device == "admin" && b.Role == "member" })
	was := evaluate(t, p, before)
	if was.Allowed("admin", EnvRead, Target{Env: "elsewhere"}) {
		t.Fatal("an admin without the member role reads unlisted environments")
	}
	refused := func(was *Decision, after Roster, signer string) *WideningError {
		t.Helper()
		var we *WideningError
		if err := CheckWidening(was, evaluate(t, p, after), []string{signer}); !errors.As(err, &we) {
			return nil
		}
		return we
	}

	member := before
	member.Bindings = append(slices.Clone(before.Bindings), Binding{Device: "admin", Role: "member"})
	if we := refused(was, member, "admin"); we == nil || we.Device != "admin" || we.Env != "dev-env" {
		t.Errorf("taking the member role: %v", we)
	}
	if we := refused(was, member, "dev"); we != nil {
		t.Errorf("a member giving the member role: %v", we)
	}

	onlyProd := before
	onlyProd.Envs = []Env{{ID: "prod", Labels: []string{"restricted"}}}
	memberUnlisted := onlyProd
	memberUnlisted.Bindings = member.Bindings
	if we := refused(evaluate(t, p, onlyProd), memberUnlisted, "admin"); we == nil || we.Env != UnlistedEnv {
		t.Errorf("taking the member role with only unlisted environments to gain: %v", we)
	}

	listed := before
	listed.Envs = append(slices.Clone(before.Envs), Env{ID: "existing", Labels: []string{"restricted"}})
	listed.Bindings = append(slices.Clone(before.Bindings), Binding{Device: "admin", Role: "editor", Env: "existing"})
	if we := refused(was, listed, "admin"); we == nil || we.Device != "admin" || we.Env != "existing" {
		t.Errorf("listing an environment with a role for itself: %v", we)
	}

	purged := before
	purged.Envs = []Env{{ID: "dev-env", Labels: []string{}}}
	purged.Bindings = slices.DeleteFunc(slices.Clone(before.Bindings), func(b Binding) bool { return b.Env == "prod" })
	if we := refused(was, purged, "admin"); we == nil || we.Device != "dev" || we.Env != "prod" {
		t.Errorf("no longer listing a restricted environment: %v", we)
	}
	if we := refused(was, purged, "ops"); we != nil {
		t.Errorf("a reader of prod no longer listing it: %v", we)
	}
}
