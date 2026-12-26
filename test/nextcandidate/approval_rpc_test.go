//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/desktop/rpc"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
)

type candidateApprovalRPCReply struct {
	Result json.RawMessage
	Error  *rpc.Error
}

func TestCandidateDesktopApprovalRPCActualPartialRetry(t *testing.T) {
	t.Parallel()
	for _, mode := range approvalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			checkCandidateDesktopApprovalRPCActualPartialRetry(t, mode.signed)
		})
	}
}
func checkCandidateDesktopApprovalRPCActualPartialRetry(t *testing.T, signed bool) {
	t.Helper()
	ctx := t.Context()
	x := newApprovalPortFixtureMode(t, signed)
	f := x.f
	port := &desktop.NextCandidateApprovalWorkspace{Workspace: x.port}
	callRaw := func(raw []byte) candidateApprovalRPCReply {
		t.Helper()
		wire, e := rpc.HandleNextCandidateApproval(ctx, port, raw)
		if e != nil {
			t.Fatal(e)
		}
		var r candidateApprovalRPCReply
		if e = json.Unmarshal(wire, &r); e != nil {
			t.Fatal(e)
		}
		if r.Error != nil && len(r.Result) > 0 {
			t.Fatal("RPC returned both result and error")
		}
		return r
	}
	call := func(name string, params ...any) candidateApprovalRPCReply {
		t.Helper()
		if params == nil {
			params = []any{}
		}
		raw, e := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": name, "params": params})
		if e != nil {
			t.Fatal(e)
		}
		return callRaw(raw)
	}
	writes := func() int { f.r.mu.Lock(); defer f.r.mu.Unlock(); return f.r.writes }
	decode := func(r candidateApprovalRPCReply, out any) {
		t.Helper()
		if r.Error != nil {
			t.Fatal(r.Error)
		}
		if e := json.Unmarshal(r.Result, out); e != nil {
			t.Fatal(e)
		}
	}
	deny := func(r candidateApprovalRPCReply, code apperr.Code) {
		t.Helper()
		if r.Error == nil || code != "" && (r.Error.Data == nil || r.Error.Data.Code != code) {
			t.Fatal("incorrect rejection", r.Error)
		}
	}
	joinID := hex.EncodeToString(x.join.Join.Owner.Statement[:])
	readerID := hex.EncodeToString(x.reader.Approval.ExpectedDevice[:])
	reviewSelect := func(pending bool) []any {
		t.Helper()
		var page desktop.NextCandidateRosterPageResult
		decode(call("NextCandidateRosterPage", 0, pending), &page)
		if len(page.Choices) != 1 || len(page.Choices[0].Devices) != 1 || page.Choices[0].Devices[0] != readerID || page.Choices[0].Writer || page.Choices[0].Name != x.reader.Approval.Name {
			t.Fatal(page)
		}
		var review desktop.NextCandidateReviewResult
		decode(call("NextCandidateReview", joinID, pending), &review)
		if review.Device != hex.EncodeToString(x.join.ExpectedDevice[:]) || review.ComparisonCode != hex.EncodeToString(x.join.ExpectedNonce[:]) || review.DisplayName != x.join.Name || len(review.Token) != 64 {
			t.Fatal("invalid review DTO")
		}
		var selection desktop.NextCandidateSelectResult
		reply := call("NextCandidateSelect", page.Choices[0].Devices[0], pending)
		decode(reply, &selection)
		if selection.Device != readerID || len(selection.Token) != 64 || selection.LocalGeneration != review.LocalGeneration || selection.Token == review.Token || bytes.Contains(reply.Result, []byte("approval")) || bytes.Contains(reply.Result, []byte("person")) || bytes.Contains(reply.Result, []byte("slot")) {
			t.Fatal("invalid selection DTO")
		}
		return []any{review.Token, selection.Token, review.ComparisonCode, review.DisplayName, review.LocalGeneration}
	}
	for _, method := range []string{"NextCandidateApprovalStatus", "NextCandidateApprovalRecovery", "NextCandidateRosterPage", "NextCandidateReview", "NextCandidateSelect", "NextCandidateApprove", "NextCandidateRetry"} {
		if slices.Contains(rpc.Methods, method) {
			t.Fatal("experimental approval registered", method)
		}
	}
	deny(call("NextCandidateReview", strings.Repeat("z", 64), false), apperr.CodeInvalidArgument)
	deny(call("NextCandidateReview", strings.Repeat("f", 200), false), apperr.CodeInvalidArgument)
	deny(call("NextCandidateReview", joinID), "")
	deny(call("NextCandidateReview", joinID, nil), "")
	deny(call("NextCandidateSelect", readerID, "false"), "")
	deny(callRaw([]byte(`{"jsonrpc":"2.0","id":1,"method":"NextCandidateApprove","method":"NextCandidateReview","params":[]}`)), "")
	deny(callRaw([]byte(`{"jsonrpc":"2.0","id":{},"method":"NextCandidateApprovalStatus","params":[]}`)), "")
	deny(callRaw([]byte(`{"jsonrpc":"2.0","id":1,"method":"NextCandidateApprovalStatus","params":[],"unknown":true}`)), "")
	deny(callRaw([]byte(`{"jsonrpc":"2.0","method":"NextCandidateApprove","params":[]}`)), "")
	var recovery app.NextCandidateRecoveryStatus
	decode(call("NextCandidateApprovalRecovery"), &recovery)
	if recovery.Phase != nextissuancelocal.ScaleApprovalReady || recovery.Pending || recovery.LocalGeneration != 2 {
		t.Fatal(recovery)
	}
	req := reviewSelect(false)
	bad := slices.Clone(req)
	bad[2] = "00"
	deny(call("NextCandidateApprove", bad...), apperr.CodeInvalidArgument)
	bad = slices.Clone(req)
	bad[1] = bad[0]
	deny(call("NextCandidateApprove", bad...), apperr.CodeConflict)
	bad = slices.Clone(req)
	bad[4] = uint64(999)
	deny(call("NextCandidateApprove", bad...), apperr.CodeConflict)
	deny(call("NextCandidateApprove", req[:4]...), "")
	deny(call("NextCandidateRetry", req...), apperr.CodeConflict)
	x.fake.Advance(5 * time.Minute)
	deny(call("NextCandidateApprove", req...), apperr.CodeConflict)
	if writes() != 0 {
		t.Fatal("invalid RPC wrote")
	}
	req = reviewSelect(false)
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	deny(call("NextCandidateApprove", req...), "")
	before := writes()
	decode(call("NextCandidateApprovalRecovery"), &recovery)
	if recovery.Phase != nextissuancelocal.ScaleApprovalPendingReview || !recovery.Pending || !recovery.ReReviewRequired || recovery.LocalPinAtPendingNext || recovery.LocalGeneration != 2 {
		t.Fatal(recovery)
	}
	if writes() != before {
		t.Fatal("recovery observation wrote")
	}

	if before == 0 {
		t.Fatal("missing actual publication attempts")
	}
	deny(call("NextCandidateApprove", req...), apperr.CodeConflict)
	if writes() != before {
		t.Fatal("duplicate approval wrote")
	}
	var old app.NextCandidateStatus
	decode(call("NextCandidateApprovalStatus"), &old)
	if old.Sequence != 1 || old.LocalGeneration != 2 || old.LiveVersions != 1 {
		t.Fatal(old)
	}
	if signed {
		resumed, e := x.coldPort()
		if e != nil {
			t.Fatal("fresh signed RPC prior reconstruction", e)
		}
		port = &desktop.NextCandidateApprovalWorkspace{Workspace: resumed}
		deny(call("NextCandidateRetry", req...), apperr.CodeConflict)
		if writes() != before {
			t.Fatal("fresh signed RPC reconstruction wrote")
		}
	}
	req = reviewSelect(true)
	bad = slices.Clone(req)
	bad[2] = "00"
	deny(call("NextCandidateRetry", bad...), apperr.CodeInvalidArgument)
	deny(call("NextCandidateApprove", req...), apperr.CodeConflict)
	if writes() != before {
		t.Fatal("invalid retry wrote")
	}
	var done app.NextCandidateStatus
	decode(call("NextCandidateRetry", req...), &done)
	if done.Sequence != 2 || done.LocalGeneration != 3 || done.KeyGeneration != 3 || done.LiveVersions != 1 || writes() <= before {
		t.Fatal(done)
	}
	before = writes()
	deny(call("NextCandidateRetry", req...), apperr.CodeConflict)
	var current app.NextCandidateStatus
	decode(call("NextCandidateApprovalStatus"), &current)
	decode(call("NextCandidateApprovalRecovery"), &recovery)
	if recovery.Phase != nextissuancelocal.ScaleApprovalReady || recovery.Pending || recovery.LocalGeneration != 3 {
		t.Fatal(recovery)
	}
	if current != done || writes() != before {
		t.Fatal(current)
	}
	var page desktop.NextCandidateRosterPageResult
	decode(call("NextCandidateRosterPage", 0, false), &page)
	if page.LocalGeneration != 3 || len(page.Choices) != 1 || len(page.Choices[0].Devices) != 2 {
		t.Fatal(page)
	}
	persisted, e := x.readPin()
	if e != nil || persisted.Value.Sequence != 2 || persisted.LocalGeneration != 3 {
		t.Fatal("persisted exact candidate position differs", persisted, e)
	}
}
