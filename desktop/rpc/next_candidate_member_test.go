//go:build enbu_next_candidate

package rpc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/desktop"
)

func TestCandidateMemberStrictJSONPositional(t *testing.T) {
	t.Parallel()
	anchor := strings.Repeat("01", 32)
	valid := `[["` + anchor + `","9007199254740993","18446744073709551615"],[],[[1,"",[],["\ud83d\ude00","application/octet-stream",1,[],[],"AAE=",true]]]]`
	p, e := desktop.DecodeNextCandidateMemberBegin([]byte(valid))
	if e != nil || len(p.Edits) != 1 || p.Edits[0].Value.Name != "😀" || p.Position.Term != "9007199254740993" {
		t.Fatal(e)
	}
	for _, s := range []string{
		strings.Replace(valid, `"9007199254740993"`, `9007199254740993`, 1),
		strings.Replace(valid, `"\ud83d\ude00"`, `"\ud83d"`, 1),
		strings.Replace(valid, `"\ud83d\ude00"`, `"\ude00"`, 1),
		strings.Replace(valid, `"\ud83d\ude00"`, `null`, 1),
		strings.Replace(valid, `[],[[1`, `null,[[1`, 1),
		strings.Replace(valid, `true`, `null`, 1),
		strings.Replace(valid, `[1,""`, `[1.0,""`, 1),
		valid + "[]",
	} {
		if _, e := desktop.DecodeNextCandidateMemberBegin([]byte(s)); e == nil {
			t.Fatal("invalid positional JSON accepted", s)
		}
	}
}
func TestCandidateMemberRPCRejectsEnvelopeWithoutDispatch(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"jsonrpc":"2.0","id":1,"id":2,"method":"NextCandidateMemberResume","params":[]}`,
		`{"JSONRPC":"2.0","id":1,"method":"NextCandidateMemberResume","params":[]}`,
		`{"jsonrpc":"2.0","method":"NextCandidateMemberResume","params":[]}`,
		`{"jsonrpc":"2.0","id":null,"method":"NextCandidateMemberResume","params":[]}`,
		`{"jsonrpc":"2.0","id":1,"method":"NextCandidateMemberResume","params":null}`,
		`{"jsonrpc":"2.0","id":1,"method":"NextCandidateMemberResume","params":[]}{}`,
		`{"jsonrpc":"2.0","id":1,"method":"NextCandidateMemberResume","params":[],"extra":"private-secret-marker"}`,
	} {
		reply, e := HandleNextCandidateMember(t.Context(), nil, []byte(raw))
		var out message
		if e != nil || json.Unmarshal(reply, &out) != nil || out.Error == nil || len(out.Result) != 0 || strings.Contains(string(reply), "private-secret-marker") {
			t.Fatal("malformed envelope accepted or leaked")
		}
	}
	if reply, e := HandleNextCandidateMember(t.Context(), nil, []byte(strings.Repeat(" ", candidateMemberRPCMaxBytes+1))); e != nil || !strings.Contains(string(reply), "invalid candidate request") {
		t.Fatal("oversized envelope accepted")
	}
}
