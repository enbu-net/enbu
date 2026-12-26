//go:build enbu_next_candidate

package desktop

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestCandidateMemberCanonicalDecimal(t *testing.T) {
	t.Parallel()
	good := map[string]uint64{"1": 1, "9007199254740991": (1 << 53) - 1, "9007199254740992": 1 << 53, "9007199254740993": (1 << 53) + 1, "18446744073709551615": ^uint64(0)}
	for s, want := range good {
		got, e := memberDecimal(s)
		if e != nil || got != want {
			t.Fatal(s, got, e)
		}
	}
	for _, s := range []string{"", "0", "00", "01", "+1", "-1", " 1", "1 ", "1.0", "1e1", "18446744073709551616", "184467440737095516150", "１"} {
		if _, e := memberDecimal(s); e == nil {
			t.Fatal("accepted noncanonical/out of range", s)
		}
	}
}
func TestCandidateMemberFixedIDsAndBudget(t *testing.T) {
	t.Parallel()
	pos := NextCandidateMemberPosition{Anchor: strings.Repeat("01", 32), Term: "9007199254740993", Sequence: "18446744073709551615"}
	v, e := memberPosition(pos)
	if e != nil || v.Term != (1<<53)+1 || v.Sequence != ^uint64(0) {
		t.Fatal(v, e)
	}
	for _, bad := range []string{"", strings.Repeat("00", 32), strings.Repeat("01", 31), strings.Repeat("01", 33), strings.Repeat("AB", 32), strings.Repeat("GG", 32)} {
		x := pos
		x.Anchor = bad
		if _, e := memberPosition(x); e == nil {
			t.Fatal("bad anchor accepted")
		}
	}
	good := NextCandidateMemberBegin{Position: pos, Edits: []NextCandidateMemberEdit{{Kind: 1, Observed: []NextCandidateMemberVersion{}, Value: &NextCandidateMemberValue{Name: "fixture", MediaType: "application/octet-stream", Merge: 1, Data: "AAE=", Blob: true}}}}
	out, e := memberBeginInput(&good)
	if e != nil || len(out.Edits) != 1 || len(out.Edits[0].Value.Data) != 2 || out.Edits[0].Value.Data[1] != 1 {
		t.Fatal(e)
	}
	for _, data := range []string{"AAE", "AAE=\n", "AAF=", "====", "AA==AA=="} {
		x := good
		v := *good.Edits[0].Value
		v.Data = data
		x.Edits = []NextCandidateMemberEdit{{Kind: 1, Value: &v}}
		if _, e := memberBeginInput(&x); e == nil {
			t.Fatal("bad base64 accepted", data)
		}
	}
	v2 := *good.Edits[0].Value
	v2.Annotations = []NextCandidateMemberAnnotation{{Key: "k", Value: "v1"}, {Key: "k", Value: "v2"}}
	x := good
	x.Edits = []NextCandidateMemberEdit{{Kind: 1, Value: &v2}}
	if _, e := memberBeginInput(&x); e == nil {
		t.Fatal("duplicate annotation accepted")
	}
	v2.Annotations = nil
	v2.Data = base64.StdEncoding.EncodeToString(make([]byte, candidateMemberMaxDataBytes+1))
	if _, e := memberBeginInput(&x); e == nil {
		t.Fatal("oversized data accepted")
	}
}
