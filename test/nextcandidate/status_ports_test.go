//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/cli"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/desktop/rpc"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
)

func checkNextCandidateStatusPorts(t *testing.T, session, stale *nextissuancelocal.ScaleStatusSession, status *nextissuancelocal.ScaleWorkspaceStatus) {
	t.Helper()
	ctx := t.Context()
	w, err := app.NewNextCandidateWorkspace(session)
	if err != nil {
		t.Fatal(err)
	}
	want, err := w.Status(ctx)
	if err != nil || want.Sequence != status.Verified.Pin.Sequence || want.LocalGeneration != status.LocalGeneration || want.LiveVersions != len(status.Verified.Live) {
		t.Fatal(want, err)
	}
	c := cli.NewNextCandidateWorkspaceCommand(w)
	var output bytes.Buffer
	c.SetOut(&output)
	c.SetArgs([]string{"status"})
	if err = c.ExecuteContext(ctx); err != nil {
		t.Fatal(err)
	}
	var result struct {
		OK   bool
		Data app.NextCandidateStatus
	}
	if err = json.Unmarshal(output.Bytes(), &result); err != nil || !result.OK || result.Data != want {
		t.Fatal(result, err)
	}
	port := &desktop.NextCandidateWorkspace{Workspace: w}
	request := []byte(`{"jsonrpc":"2.0","id":1,"method":"NextCandidateStatus","params":[]}`)
	wire, err := rpc.HandleNextCandidateStatus(ctx, port, request)
	var resp struct {
		Result app.NextCandidateStatus
		Error  *rpc.Error
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(wire, &resp); err != nil || resp.Error != nil || resp.Result != want {
		t.Fatal(resp, err)
	}
	if slices.Contains(rpc.Methods, "NextCandidateStatus") {
		t.Fatal("candidate operation registered in default RPC")
	}
	bad, err := app.NewNextCandidateWorkspace(stale)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = bad.Status(ctx); apperr.PayloadOf(err).Code != apperr.CodeConflict {
		t.Fatal(err)
	}
	c = cli.NewNextCandidateWorkspaceCommand(bad)
	c.SetOut(&output)
	c.SetErr(&output)
	c.SetArgs([]string{"status"})
	if err = c.ExecuteContext(ctx); apperr.PayloadOf(err).Code != apperr.CodeConflict {
		t.Fatal(err)
	}
	wire, err = rpc.HandleNextCandidateStatus(ctx, &desktop.NextCandidateWorkspace{Workspace: bad}, request)
	if err != nil {
		t.Fatal(err)
	}
	resp = struct {
		Result app.NextCandidateStatus
		Error  *rpc.Error
	}{}
	if err = json.Unmarshal(wire, &resp); err != nil || resp.Error == nil || resp.Error.Data == nil || resp.Error.Data.Code != apperr.CodeConflict {
		t.Fatal(resp, err)
	}
	t.Log("actual candidate pinned status equals explicit CLI JSON and RPC result; stale exact pin typed conflict; default RPC unmodified")
}
