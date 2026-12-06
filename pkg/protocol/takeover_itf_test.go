package protocol

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The traces of spec/takeover.qnt replayed against Authority and
// TrustedHeads: before every Control change or compaction of a trace, the
// model records the heads that count (counted); TrustedHeads, deciding with
// Authority on the model's Controls and revisions, must pick the same.
//
// testdata/takeover-traces.json holds a few traces `task spec/traces` wrote
// with a fixed seed; ENBU_TAKEOVER_TRACES names a folder of many more (CI).
func TestAuthorityFollowsTheTakeoverTraces(t *testing.T) {
	t.Parallel()
	traces := loadTraces(t, "ENBU_TAKEOVER_TRACES", "takeover-traces.json")
	seen := map[string]int{}
	for n, trace := range traces {
		for i := 1; i < len(trace.States); i++ {
			var action string
			if err := itfDecode(func() error { action = itfString(trace.States[i]["lastAction"]); return nil }); err != nil {
				t.Fatalf("trace %d state %d: %v", n, i, err)
			}
			if !strings.HasPrefix(action, "change") && !strings.HasPrefix(action, "compact") {
				continue
			}
			seen[action]++
			if err := itfDecode(func() error { return checkCounted(trace.States[i-1], trace.States[i]) }); err != nil {
				t.Errorf("trace %d %s state %d (%s): %v", n, trace.Name, i, action, err)
			}
		}
	}
	for _, action := range []string{"change", "change: forged takeovers", "compact", "compact: forged record"} {
		if seen[action] == 0 {
			t.Errorf("no trace has a %q", action)
		}
	}
}

// loadTraces reads the traces in the folder env names, or else the file in
// testdata.
func loadTraces(t *testing.T, env, file string) []itfTrace {
	t.Helper()
	var traces []itfTrace
	if dir := os.Getenv(env); dir != "" {
		paths, err := filepath.Glob(filepath.Join(dir, "*.itf.json"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("no traces in %s: %v", dir, err)
		}
		for _, path := range paths {
			trace := readTrace(t, path)
			trace.Name = filepath.Base(path)
			traces = append(traces, trace)
		}
		return traces
	}
	data, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &traces); err != nil {
		t.Fatal(err)
	}
	return traces
}

// takeoverState is a state of spec/takeover.qnt as names.
type takeoverState struct {
	controls []map[string]any
	revs     map[string]map[string]any
	live     []string
}

func controlID(j int) string { return fmt.Sprintf("control-%03d", j) }
func revID(i int) string     { return fmt.Sprintf("rev-%03d", i) }

func readTakeoverState(s map[string]any) takeoverState {
	var st takeoverState
	controls := itfMap(s["controls"])
	for j := range itfInt(s["nControls"]) {
		st.controls = append(st.controls, itfRecord(itfAt(controls, j)))
	}
	deleted := itfInts(s["deleted"])
	revs := itfMap(s["revs"])
	st.revs = map[string]map[string]any{}
	for i := range itfInt(s["nRevs"]) {
		if !slices.Contains(deleted, i) {
			st.live = append(st.live, revID(i))
			st.revs[revID(i)] = itfRecord(itfAt(revs, i))
		}
	}
	return st
}

// authority is Authority on the model's linear history of Controls.
func (st takeoverState) authority() *Authority {
	index := func(c string) int {
		var j int
		if _, err := fmt.Sscanf(c, "control-%03d", &j); err != nil {
			itfBad("a Control", c)
		}
		return j
	}
	parents := func(c string) []string {
		if j := index(c); j > 0 {
			return []string{controlID(j - 1)}
		}
		return nil
	}
	return &Authority{
		Since: func(from, head string) []string {
			var out []string
			for j := index(from); j <= index(head); j++ {
				out = append(out, controlID(j))
			}
			return out
		},
		Parents:        parents,
		CountedParents: parents,
		MayWrite: func(c, device string) (bool, error) {
			ctl := st.controls[index(c)]
			return slices.Contains(itfStrings(ctl["members"]), device) && slices.Contains(itfStrings(ctl["writers"]), device), nil
		},
		TakeoverHeads: func(c string) []string { return revIDs(itfInts(st.controls[index(c)]["takeovers"])) },
		Memo:          map[Between]bool{},
	}
}

func revIDs(is []int) []string {
	out := make([]string, len(is))
	for k, i := range is {
		out[k] = revID(i)
	}
	return out
}

// checkCounted checks the heads that counted before the step that made the
// Control after records.
func checkCounted(before, after map[string]any) error {
	st := readTakeoverState(before)
	top := len(st.controls) - 1
	want := revIDs(itfInts(itfAt(itfMap(after["counted"]), top+1)))
	got, err := st.trustedHeads(controlID(top))
	if err != nil {
		return err
	}
	if !slices.Equal(got, want) {
		return fmt.Errorf("TrustedHeads = %v, the model counted %v", got, want)
	}
	return nil
}

func (st takeoverState) trustedHeads(head string) ([]string, error) {
	a := st.authority()
	top := st.controls[len(st.controls)-1]
	removed := revIDs(itfInts(top["removed"]))
	floors := revIDs(itfInts(top["floors"]))
	anc := func(rev string) []string { return revIDs(itfInts(st.revs[rev]["anc"])) }
	var failed error
	trusted := func(rev string) bool {
		if slices.Contains(removed, rev) {
			return false
		}
		r := Authored{Rev: rev, Author: itfString(st.revs[rev]["author"]), Control: controlID(itfInt(st.revs[rev]["control"]))}
		for _, check := range []func() (bool, error){
			func() (bool, error) { return a.Current(r, head) },
			func() (bool, error) {
				return a.Vouched(r, head, func(listed string) bool { return st.revs[listed] != nil && slices.Contains(anc(listed), rev) })
			},
			func() (bool, error) { return a.KeptByCompaction(r, head, floors) },
		} {
			if ok, err := check(); err != nil || ok {
				failed = err
				return ok
			}
		}
		return false
	}
	var heads []string
	for _, rev := range st.live {
		if !slices.ContainsFunc(st.live, func(o string) bool { return slices.Contains(st.parents(o), rev) }) {
			heads = append(heads, rev)
		}
	}
	picked := TrustedHeads(Revisions{
		Heads:   heads,
		Parents: st.parents,
		Covers:  func(rev, ancestor string) bool { return rev != ancestor && slices.Contains(anc(rev), ancestor) },
	}, trusted)
	return picked, failed
}

// parents are the parents of rev storage still holds.
func (st takeoverState) parents(rev string) []string {
	return slices.DeleteFunc(revIDs(itfInts(st.revs[rev]["parents"])), func(p string) bool { return st.revs[p] == nil })
}
