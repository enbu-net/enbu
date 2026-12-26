//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/cli"
	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberflow"
	"github.com/enbu-net/enbu/pkg/artifact/nextmemberlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
)

type memberCLIReadFailure struct{}

func (memberCLIReadFailure) Read([]byte) (int, error) {
	return 0, errors.New("private stdin path secret marker")
}

type memberCLIBlockingReader struct {
	*io.PipeReader
	started chan struct{}
}

func (r *memberCLIBlockingReader) Read(p []byte) (int, error) {
	select {
	case <-r.started:
	default:
		close(r.started)
	}
	return r.PipeReader.Read(p)
}
func TestCandidateCLIMemberActual(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	defaultRoot := cli.NewWithApp("test", app.New(clock.New(), t.TempDir(), nil))
	for _, cmd := range defaultRoot.Commands() {
		if cmd.Name() == "enbu-next-candidate-member" {
			t.Fatal("candidate CLI registered")
		}
	}
	fx := newMemberPortTestFixture(t)
	f := fx.f
	a := fx.access()
	owner := app.NextCandidateMemberIdentity{Workspace: a.Expected.Workspace, Scope: a.Expected.Scope, Device: a.Device}
	pos := []any{hex.EncodeToString(a.Expected.Anchor.Statement[:]), strconv.FormatUint(a.Expected.Term, 10), strconv.FormatUint(a.Expected.Sequence, 10)}
	known := make(map[nextwire.StatementID]nexttrust.CandidateFixtureLocator)
	resolverCalls, signerOpens, signerCalls, signerCloses := 0, 0, 0, 0
	resolve := func(_ context.Context, _ *nextmemberflow.ScopeContext, id nextwire.StatementID) (*nexttrust.CandidateFixtureLocator, error) {
		resolverCalls++
		v, ok := known[id]
		if !ok {
			return nil, errors.New("private resolver path secret marker")
		}
		return &v, nil
	}
	signer := func(context.Context) (signing.Signer, error) {
		signerOpens++
		return &memberPortSigner{Signer: fx.writerSigner, calls: &signerCalls, closes: &signerCloses}, nil
	}
	makePort := func(s *nextmemberlocal.Store) *app.NextCandidateMember {
		t.Helper()
		p, e := app.NewNextCandidateMember(fx.service(s), owner, &a.Expected, func(context.Context) (*nextmemberflow.ScopeContext, error) { return fx.scope(), nil }, resolve, signer)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	store := fx.open()
	defer func() { _ = store.Close() }()
	port := makePort(store)
	type response struct {
		OK    bool
		Data  desktop.NextCandidateMemberResult
		Error struct{ Code apperr.Code }
	}
	type invocation struct {
		err            error
		stdout, stderr []byte
	}
	run := func(c context.Context, args []string, input io.Reader) invocation {
		t.Helper()
		cmd := cli.NewNextCandidateMemberCommand(port)
		var stdout, stderr bytes.Buffer
		cmd.SetArgs(args)
		cmd.SetIn(input)
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		e := cmd.ExecuteContext(c)
		return invocation{err: e, stdout: stdout.Bytes(), stderr: stderr.Bytes()}
	}
	checkRedaction := func(got invocation) {
		t.Helper()
		all := append(append([]byte{}, got.stdout...), got.stderr...)
		if got.err != nil {
			all = append(all, []byte(got.err.Error())...)
		}
		for _, s := range []string{"private stdin path secret marker", "private resolver path secret marker", "private fixture payload", "private-secret-argv", "Locator", "Manifest"} {
			if bytes.Contains(all, []byte(s)) {
				t.Fatal("redaction failure")
			}
		}
	}
	marshal := func(v any) []byte {
		t.Helper()
		p, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	call := func(mode string, v any) invocation {
		t.Helper()
		return run(ctx, []string{mode}, bytes.NewReader(marshal(v)))
	}
	deny := func(got invocation, code apperr.Code) {
		t.Helper()
		checkRedaction(got)
		if got.err == nil || apperr.CodeOf(got.err) != code || len(got.stdout) != 0 {
			t.Fatal("unsafe invalid CLI result", got.err)
		}
	}
	decode := func(got invocation, ok bool) response {
		t.Helper()
		checkRedaction(got)
		var r response
		if json.Unmarshal(got.stdout, &r) != nil || r.OK != ok || (got.err == nil) != ok {
			t.Fatal("wrong typed CLI result", got.err)
		}
		return r
	}
	writes := fx.writesNow()
	value := func(name string, data []byte, blob bool) []any {
		return []any{name, "application/octet-stream", 1, []any{}, []any{}, base64.StdEncoding.EncodeToString(data), blob}
	}
	edits := []any{[]any{1, "", []any{}, value("CLI artifact A", bytes.Repeat([]byte{0x53}, 8193), true)}, []any{1, "", []any{}, value("CLI artifact B", []byte("private fixture payload"), false)}}
	req := []any{pos, []any{}, edits}
	deny(run(ctx, []string{"begin", "private-secret-argv"}, bytes.NewReader(marshal(req))), apperr.CodeInvalidArgument)
	deny(run(ctx, []string{"--private-secret-argv"}, bytes.NewReader(marshal(req))), apperr.CodeInvalidArgument)
	deny(run(ctx, []string{"begin"}, strings.NewReader("{not valid JSON}")), apperr.CodeInvalidArgument)
	deny(run(ctx, []string{"begin"}, strings.NewReader(strings.Repeat(" ", desktop.NextCandidateMemberJSONMaxBytes+1))), apperr.CodeInvalidArgument)
	deny(run(ctx, []string{"begin"}, memberCLIReadFailure{}), apperr.CodeInvalidArgument)
	deny(call("begin", []any{pos, []any{strings.Repeat("04", 32)}, edits}), apperr.CodeUnavailable)
	deny(call("resume", req), apperr.CodeInvalidArgument) // never accepts new edits on resume
	// Explicit cancellation during an incomplete stdin read. The
	// test closes its own pipe after observing return; no callback.
	c, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	defer func() { _ = pr.Close(); _ = pw.Close() }()
	block := &memberCLIBlockingReader{PipeReader: pr, started: make(chan struct{})}
	done := make(chan invocation, 1)
	go func() { done <- run(c, []string{"begin"}, block) }()
	select {
	case <-block.started:
	case <-done:
		t.Fatal("CLI returned before reading redirected input")
	case <-ctx.Done():
		t.Fatal("CLI read start cancelled")
	}
	cancel()
	var got invocation
	select {
	case got = <-done:
	case <-ctx.Done():
		t.Fatal("CLI did not return after cancellation")
	}
	_ = pr.Close()
	_ = pw.Close()
	deny(got, apperr.CodeUnavailable)
	if fx.writesNow() != writes || signerOpens != 0 || signerCalls != 0 {
		t.Fatal("invalid/cancelled CLI wrote/signed")
	}
	// Actual admitted read-only own key must fail through CLI too.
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
	port = reader
	deny(call("begin", req), apperr.CodeAccessDenied)
	if readSigns != 0 || readCloses != 1 || fx.writesNow() != writes {
		t.Fatal("read-only CLI wrote/signed")
	}
	port = makePort(store)
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	// Actual synthetic caller-provided JSON file redirected as stdin,
	// not a plaintext file written by the candidate service.
	path := filepath.Join(t.TempDir(), "member-input.json")
	if e = os.WriteFile(path, marshal(req), 0o600); e != nil {
		t.Fatal(e)
	}
	input, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	first := run(ctx, []string{"begin"}, input)
	if e = input.Close(); e != nil {
		t.Fatal(e)
	}
	out := decode(first, false)
	if out.Data.State != app.NextCandidateMemberPendingUnknown || out.Error.Code != apperr.CodeUnavailable || len(out.Data.Versions) != 0 || signerCalls != 2 || signerCloses != 1 {
		t.Fatal("partial result", out)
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
	out = decode(call("begin", req), false)
	if out.Data.State != app.NextCandidateMemberConflict || out.Error.Code != apperr.CodeConflict || len(out.Data.Versions) != 0 || signerCalls != 2 || fx.writesNow() != writes {
		t.Fatal("competing CLI begin", out)
	}
	loaded, e := store.Read(ctx)
	if e != nil || !bytes.Equal(loaded, raw) {
		t.Fatal("pending changed", e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	store = fx.open()
	port = makePort(store)
	opens := signerOpens
	m0, b0 := fx.counts()
	out = decode(call("resume", []any{pos}), true)
	m1, b1 := fx.counts()
	if out.Data.State != app.NextCandidateMemberCompleted || len(out.Data.Versions) != 2 || signerOpens != opens || signerCalls != 2 {
		t.Fatal("fresh resume", out)
	}
	for i, v := range out.Data.Versions {
		if v.Commit != hex.EncodeToString(expect[i].Commit[:]) || v.Artifact != hex.EncodeToString(expect[i].Artifact[:]) {
			t.Fatal("wrong signed version")
		}
	}
	t.Logf("actual CLI fresh Resume GET%d/%d no signer acquisition", m1-m0, b1-b0)
	writes = fx.writesNow()
	out = decode(call("resume", []any{pos}), true)
	if out.Data.State != app.NextCandidateMemberNoPending || len(out.Data.Versions) != 0 || fx.writesNow() != writes || signerOpens != opens {
		t.Fatal(out)
	}
	f.bindings = append(f.bindings, root.Binding)
	known[loc.Owner.Statement] = loc
	selected := hex.EncodeToString(loc.Owner.Statement[:])
	edits2 := []any{[]any{2, hex.EncodeToString(expect[0].Artifact[:]), []any{[]any{hex.EncodeToString(expect[0].Commit[:]), hex.EncodeToString(expect[0].Artifact[:])}}, value("CLI replaced A", []byte("changed"), false)}, []any{3, hex.EncodeToString(expect[1].Artifact[:]), []any{[]any{hex.EncodeToString(expect[1].Commit[:]), hex.EncodeToString(expect[1].Artifact[:])}}, nil}}
	deny(call("begin", []any{pos, []any{selected, selected}, edits2}), apperr.CodeInvalidArgument)
	if fx.writesNow() != writes || signerOpens != opens {
		t.Fatal("duplicate CLI selection wrote/signed")
	}
	m0, b0 = fx.counts()
	out = decode(call("begin", []any{pos, []any{selected}, edits2}), true)
	m1, b1 = fx.counts()
	if out.Data.State != app.NextCandidateMemberCompleted || len(out.Data.Versions) != 2 || signerOpens != opens+1 || signerCalls != 4 || signerOpens != signerCloses || resolverCalls < 3 {
		t.Fatal("actual selected CLI edit", out)
	}
	t.Logf("actual selected CLI replace/delete GET%d/%d own2 signatures", m1-m0, b1-b0)
}
