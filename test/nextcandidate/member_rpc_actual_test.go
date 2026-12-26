//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/desktop/rpc"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestCandidateDesktopMemberRPCActual(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	fx := newMemberPortTestFixture(t)
	f := fx.f
	a := fx.access()
	owner := app.NextCandidateMemberIdentity{Workspace: a.Expected.Workspace, Scope: a.Expected.Scope, Device: a.Device}
	pos := []any{hex.EncodeToString(a.Expected.Anchor.Statement[:]), strconv.FormatUint(a.Expected.Term, 10), strconv.FormatUint(a.Expected.Sequence, 10)}
	known := make(map[nextwire.StatementID]nexttrust.CandidateFixtureLocator)
	resolveCalls, signerOpens, signerCalls, signerCloses := 0, 0, 0, 0
	resolve := func(_ context.Context, _ *nextmemberflow.ScopeContext, id nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error) {
		resolveCalls++
		v, ok := known[id]
		if !ok {
			return nil, errors.New("private resolver path secret marker")
		}
		return &v, nil
	}
	runtime := func(context.Context) (*nextmemberflow.ScopeContext, error) { return fx.scope(), nil }
	signer := func(context.Context) (signing.Signer, error) {
		signerOpens++
		return &memberPortSigner{Signer: fx.writerSigner, calls: &signerCalls, closes: &signerCloses}, nil
	}
	makePort := func(s *nextmemberlocal.Store) *desktop.NextCandidateMemberWorkspace {
		t.Helper()
		p, e := app.NewNextCandidateMember(fx.service(s), owner, &a.Expected, runtime, resolve, signer)
		if e != nil {
			t.Fatal(e)
		}
		return &desktop.NextCandidateMemberWorkspace{Workspace: p}
	}
	store := fx.open()
	defer func() { _ = store.Close() }()
	port := makePort(store)
	type response struct {
		Result json.RawMessage
		Error  *rpc.Error
	}
	callRaw := func(raw []byte) response {
		t.Helper()
		wire, e := rpc.HandleNextCandidateMember(ctx, port, raw)
		if e != nil {
			t.Fatal(e)
		}
		var r response
		if e = json.Unmarshal(wire, &r); e != nil || r.Error != nil && len(r.Result) > 0 || bytes.Contains(wire, []byte("private resolver path secret marker")) || bytes.Contains(wire, []byte("private fixture payload")) || bytes.Contains(wire, []byte("Locator")) || bytes.Contains(wire, []byte("Manifest")) {
			t.Fatal("invalid or leaked RPC response", e)
		}
		return r
	}
	call := func(method string, params ...any) response {
		t.Helper()
		raw, e := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		if e != nil {
			t.Fatal(e)
		}
		return callRaw(raw)
	}
	reject := func(v response, code apperr.Code) {
		t.Helper()
		if v.Error == nil || code != "" && (v.Error.Data == nil || v.Error.Data.Code != code) {
			t.Fatal("unexpected acceptance/error", v.Error)
		}
	}
	decode := func(r response) desktop.NextCandidateMemberResult {
		t.Helper()
		var v desktop.NextCandidateMemberResult
		if r.Error != nil || json.Unmarshal(r.Result, &v) != nil {
			t.Fatal("bad result", r.Error)
		}
		return v
	}
	for _, method := range []string{"NextCandidateMemberBegin", "NextCandidateMemberResume"} {
		if slices.Contains(rpc.Methods, method) {
			t.Fatal("registered candidate method", method)
		}
	}
	writes := fx.writesNow()
	value := func(name string, data []byte, blob bool) []any {
		return []any{name, "application/octet-stream", 1, []any{}, []any{}, base64.StdEncoding.EncodeToString(data), blob}
	}
	edits := []any{[]any{1, "", []any{}, value("rpc artifact A", bytes.Repeat([]byte{0x53}, 8193), true)}, []any{1, "", []any{}, value("rpc artifact B", []byte("private fixture payload"), false)}}
	badPos := slices.Clone(pos)
	badPos[2] = "01"
	reject(call("NextCandidateMemberBegin", badPos, []any{}, edits), apperr.CodeInvalidArgument)
	badPos = slices.Clone(pos)
	badPos[0] = strings.Repeat("02", 32)
	reject(call("NextCandidateMemberResume", badPos), apperr.CodeConflict)
	reject(call("NextCandidateMemberBegin", pos, []any{strings.Repeat("03", 32)}, edits), apperr.CodeUnavailable)
	reject(call("NextCandidateMemberBegin", pos, nil, edits), "")
	reject(callRaw([]byte(`{"jsonrpc":"2.0","method":"NextCandidateMemberBegin","params":[]}`)), "")
	if signerOpens != 0 || signerCalls != 0 || fx.writesNow() != writes {
		t.Fatal("rejected request signed/wrote")
	}
	// Actual nonwriter own key denied through the real same RPC handler.
	readOwner := owner
	readOwner.Device = fx.readerID
	readSigns, readCloses := 0, 0
	reader, e := app.NewNextCandidateMember(fx.service(store), readOwner, &a.Expected, func(context.Context) (*nextmemberflow.ScopeContext, error) {
		c := fx.scope()
		c.Access = fx.accessFor(fx.readerID, fx.readerPair)
		return c, nil
	}, resolve, func(context.Context) (signing.Signer, error) {
		return &memberPortSigner{Signer: fx.readerSigner, calls: &readSigns, closes: &readCloses}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	port = &desktop.NextCandidateMemberWorkspace{Workspace: reader}
	reject(call("NextCandidateMemberBegin", pos, []any{}, edits), apperr.CodeAccessDenied)
	if readSigns != 0 || readCloses != 1 || fx.writesNow() != writes {
		t.Fatal("reader signed/wrote")
	}
	port = makePort(store)
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	out := decode(call("NextCandidateMemberBegin", pos, []any{}, edits))
	if out.State != app.NextCandidateMemberPendingUnknown || out.Failure != apperr.CodeUnavailable || len(out.Versions) != 0 || signerCalls != 2 || signerCloses != 1 {
		t.Fatal("partial status", out)
	}
	raw, e := store.Read(ctx)
	if e != nil || len(raw) == 0 {
		t.Fatal(e)
	}
	pending, e := nexttrust.RecoverCandidateMemberPending(ctx, f.delta(), fx.scope().Access, raw, fx.b, fx.pendingLimit)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := pending.Prepared()
	if e != nil {
		t.Fatal(e)
	}
	bundle, loc, e := prepared.PublicationBundle()
	if e != nil {
		t.Fatal(e)
	}
	expect, e := prepared.Versions()
	if e != nil || len(expect) != 2 {
		t.Fatal(e)
	}
	root, e := nexttrust.EncodeCandidateOCIFixtureRoot(&bundle, &loc, f.oci)
	if e != nil {
		t.Fatal(e)
	}
	writes = fx.writesNow()
	out = decode(call("NextCandidateMemberBegin", pos, []any{}, edits))
	if out.State != app.NextCandidateMemberConflict || out.Failure != apperr.CodeConflict || len(out.Versions) != 0 || signerCalls != 2 || fx.writesNow() != writes {
		t.Fatal("competing RPC Begin", out)
	}
	got, e := store.Read(ctx)
	if e != nil || !bytes.Equal(got, raw) {
		t.Fatal("pending changed", e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	store = fx.open()
	port = makePort(store)
	opens := signerOpens
	m0, b0 := fx.counts()
	out = decode(call("NextCandidateMemberResume", pos))
	m1, b1 := fx.counts()
	if out.State != app.NextCandidateMemberCompleted || out.Failure != "" || len(out.Versions) != 2 || signerOpens != opens || signerCalls != 2 {
		t.Fatal("fresh resume", out)
	}
	for i, v := range out.Versions {
		if v.Commit != hex.EncodeToString(expect[i].Commit[:]) || v.Artifact != hex.EncodeToString(expect[i].Artifact[:]) {
			t.Fatal("wrong version")
		}
	}
	t.Logf("actual RPC fresh Resume GET%d/%d; no signer acquisition", m1-m0, b1-b0)
	if _, e = store.Read(ctx); !errors.Is(e, nextmemberlocal.ErrNoMemberPending) {
		t.Fatal(e)
	}
	writes = fx.writesNow()
	out = decode(call("NextCandidateMemberResume", pos))
	if out.State != app.NextCandidateMemberNoPending || out.Failure != "" || len(out.Versions) != 0 || fx.writesNow() != writes || signerOpens != opens {
		t.Fatal(out)
	}
	f.bindings = append(f.bindings, root.Binding)
	known[loc.Owner.Statement] = loc
	selected := hex.EncodeToString(loc.Owner.Statement[:])
	edits2 := []any{[]any{2, hex.EncodeToString(expect[0].Artifact[:]), []any{[]any{hex.EncodeToString(expect[0].Commit[:]), hex.EncodeToString(expect[0].Artifact[:])}}, value("rpc replaced A", []byte("changed"), false)}, []any{3, hex.EncodeToString(expect[1].Artifact[:]), []any{[]any{hex.EncodeToString(expect[1].Commit[:]), hex.EncodeToString(expect[1].Artifact[:])}}, nil}}
	reject(call("NextCandidateMemberBegin", pos, []any{selected, selected}, edits2), apperr.CodeInvalidArgument)
	if fx.writesNow() != writes || signerOpens != opens {
		t.Fatal("duplicate selected signed/wrote")
	}
	m0, b0 = fx.counts()
	out = decode(call("NextCandidateMemberBegin", pos, []any{selected}, edits2))
	m1, b1 = fx.counts()
	if out.State != app.NextCandidateMemberCompleted || len(out.Versions) != 2 || out.Failure != "" || signerOpens != opens+1 || signerCalls != 4 || signerOpens != signerCloses || resolveCalls < 3 {
		t.Fatal("actual selected edit RPC", out)
	}
	t.Logf("actual RPC selected replace/delete GET%d/%d, two own signatures", m1-m0, b1-b0)
}
