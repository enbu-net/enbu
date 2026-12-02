package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The traces of spec/keys.qnt replayed against PlanKeys: at every write of a
// trace, PlanKeys is given what the model's writer knew (the bundles, the
// heads, those it opens and those whose author is current) and must choose
// as the model did. The model computes the readers each key reaches on its
// own (effective), so EffectiveReaders is checked through it too.
//
// testdata/keys-traces.json holds a few traces `task spec/traces` wrote with
// a fixed seed; ENBU_KEYS_TRACES names a folder of many more (CI).
func TestPlanKeysFollowsTheModelTraces(t *testing.T) {
	t.Parallel()
	var traces []itfTrace
	if dir := os.Getenv("ENBU_KEYS_TRACES"); dir != "" {
		paths, err := filepath.Glob(filepath.Join(dir, "*.itf.json"))
		if err != nil || len(paths) == 0 {
			t.Fatalf("no traces in %s: %v", dir, err)
		}
		for _, path := range paths {
			traces = append(traces, readTrace(t, path))
		}
	} else {
		data, err := os.ReadFile(filepath.Join("testdata", "keys-traces.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &traces); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]int{}
	for n, trace := range traces {
		for i := 1; i < len(trace.States); i++ {
			var action string
			if err := itfDecode(func() error { action = itfString(trace.States[i]["lastAction"]); return nil }); err != nil {
				t.Fatalf("trace %d state %d: %v", n, i, err)
			}
			if !strings.HasPrefix(action, "write: ") {
				continue
			}
			seen[action]++
			if err := checkWrite(trace.States[i-1], trace.States[i]); err != nil {
				t.Errorf("trace %d state %d (%s): %v", n, i, action, err)
			}
		}
	}
	for _, action := range []string{"write: reuse", "write: extend", "write: rotate"} {
		if seen[action] == 0 {
			t.Errorf("no trace has a %q", action)
		}
	}
}

type itfTrace struct {
	States []map[string]any `json:"states"`
}

func readTrace(t *testing.T, path string) itfTrace {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var trace itfTrace
	if err := json.Unmarshal(data, &trace); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return trace
}

// checkWrite checks the write that took the model from before to after.
func checkWrite(before, after map[string]any) error {
	return itfDecode(func() error { return checkDecodedWrite(before, after) })
}

func checkDecodedWrite(before, after map[string]any) error {
	planned := itfRecord(after["planned"])
	controls := itfMap(before["controls"])
	readers := itfStrings(itfRecord(itfAt(controls, itfInt(before["nControls"])-1))["readers"])
	current := itfInts(planned["current"])
	bundles := map[string]Bundle{}
	stored := itfMap(before["bundles"])
	for i := range itfInt(before["nBundles"]) {
		b := itfRecord(itfAt(stored, i))
		bundle := Bundle{ID: bundleID(i), Readers: itfStrings(b["readers"]), Author: itfString(b["author"]), AuthorCurrent: slices.Contains(current, i)}
		if base := itfInt(b["base"]); base >= 0 {
			bundle.Extends = bundleID(base)
		}
		bundles[bundle.ID] = bundle
	}
	in := KeyInput{Readers: readers, Bundles: bundles, Opens: map[string]bool{}}
	for _, h := range itfInts(planned["heads"]) {
		in.Heads = append(in.Heads, bundleID(h))
	}
	slices.Sort(in.Heads)
	for _, h := range itfInts(planned["opens"]) {
		in.Opens[bundleID(h)] = true
	}
	plan := PlanKeys(in)
	action := itfString(after["lastAction"])
	if action != "write: rotate" && len(in.Heads) == 0 {
		return fmt.Errorf("the model's %q planned no heads", action)
	}
	switch action {
	case "write: reuse":
		if plan.Choice != KeyReuse || !KeysCurrent(in) {
			return fmt.Errorf("PlanKeys = %+v, the model reused a head", plan)
		}
	case "write: extend":
		made := itfRecord(itfAt(itfMap(after["bundles"]), itfInt(before["nBundles"])))
		if plan.Choice != KeyExtend || plan.Base != bundleID(itfInt(made["base"])) || !slices.Equal(plan.Added, itfStrings(made["readers"])) {
			return fmt.Errorf("PlanKeys = %+v, the model extended %v for %v", plan, made["base"], made["readers"])
		}
	case "write: rotate":
		if plan.Choice != KeyRotate {
			return fmt.Errorf("PlanKeys = %+v, the model rotated", plan)
		}
	default:
		return fmt.Errorf("unknown write %q", action)
	}
	return nil
}

func bundleID(i int) string { return fmt.Sprintf("bundle-%03d", i) }

// ITF values (https://apalache-mc.org/docs/adr/015adr-trace.html). A value
// of another shape than expected, a missing field included, fails the check
// (itfError, which checkWrite recovers) instead of reading as zero.

type itfError struct{ msg string }

func itfBad(want string, v any) {
	panic(itfError{fmt.Sprintf("ITF: want %s, got %T %v", want, v, v)})
}

// itfDecode runs f and returns the ITF error it panicked with.
func itfDecode(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			bad, ok := r.(itfError)
			if !ok {
				panic(r)
			}
			err = errors.New(bad.msg)
		}
	}()
	return f()
}

func itfInt(v any) int {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) {
			return int(x)
		}
	case map[string]any:
		if s, ok := x["#bigint"].(string); ok {
			if n, err := strconv.Atoi(s); err == nil {
				return n
			}
		}
	}
	itfBad("an integer", v)
	return 0
}

func itfString(v any) string {
	s, ok := v.(string)
	if !ok {
		itfBad("a string", v)
	}
	return s
}

func itfRecord(v any) map[string]any {
	r, ok := v.(map[string]any)
	if !ok {
		itfBad("a record", v)
	}
	return r
}

func itfSet(v any) []any {
	s, ok := itfRecord(v)["#set"].([]any)
	if !ok {
		itfBad("a set", v)
	}
	return s
}

func itfStrings(v any) []string {
	var out []string
	for _, e := range itfSet(v) {
		out = append(out, itfString(e))
	}
	slices.Sort(out)
	return out
}

func itfInts(v any) []int {
	var out []int
	for _, e := range itfSet(v) {
		out = append(out, itfInt(e))
	}
	slices.Sort(out)
	return out
}

// itfMap reads a map with int keys.
func itfMap(v any) map[int]any {
	pairs, ok := itfRecord(v)["#map"].([]any)
	if !ok {
		itfBad("a map", v)
	}
	out := map[int]any{}
	for _, p := range pairs {
		kv, ok := p.([]any)
		if !ok || len(kv) != 2 {
			itfBad("a key and a value", p)
		}
		out[itfInt(kv[0])] = kv[1]
	}
	return out
}

// itfAt is m[k], which must be there.
func itfAt(m map[int]any, k int) any {
	v, ok := m[k]
	if !ok {
		itfBad(fmt.Sprintf("key %d", k), m)
	}
	return v
}

// A trace of another shape fails the check instead of reading as zeros.
func TestITFDecodingRefusesOtherShapes(t *testing.T) {
	t.Parallel()
	for name, state := range map[string]map[string]any{
		"missing field": {"lastAction": "write: reuse"},
		"wrong type":    {"lastAction": "write: reuse", "planned": "heads"},
		"bad integer":   {"lastAction": "write: reuse", "planned": map[string]any{}, "controls": map[string]any{"#map": []any{}}, "nControls": map[string]any{"#bigint": "x"}},
	} {
		if err := checkWrite(state, state); err == nil {
			t.Errorf("%s: checkWrite accepted %v", name, state)
		}
	}
}
