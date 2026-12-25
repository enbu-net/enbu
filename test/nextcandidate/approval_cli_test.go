//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/cli"
)

type approvalTerminalReader struct {
	io.Reader
	before func()
}

func (*approvalTerminalReader) IsTerminal() bool { return true }
func (r *approvalTerminalReader) Read(p []byte) (int, error) {
	if r.before != nil {
		r.before()
	}
	return r.Reader.Read(p)
}

type approvalTerminalWriter struct{ io.Writer }

func (approvalTerminalWriter) IsTerminal() bool { return true }

func TestCandidateCLIApprovalActualPartialThenFreshRetry(t *testing.T) {
	t.Parallel()
	for _, mode := range approvalModes() {
		t.Run(mode.name, func(t *testing.T) {
			t.Parallel()
			checkCandidateCLIApprovalActualPartialThenFreshRetry(t, mode.signed)
		})
	}
}
func checkCandidateCLIApprovalActualPartialThenFreshRetry(t *testing.T, signed bool) {
	t.Helper()
	ctx := t.Context()
	x := newApprovalPortFixtureMode(t, signed)
	f := x.f
	join := hex.EncodeToString(x.join.Join.Owner.Statement[:])
	code := hex.EncodeToString(x.join.ExpectedNonce[:])
	writes := func() int { f.r.mu.Lock(); defer f.r.mu.Unlock(); return f.r.writes }
	fresh := func() *app.NextCandidateApprovalWorkspace {
		t.Helper()
		p, e := x.freshPort()
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	run := func(c context.Context, p *app.NextCandidateApprovalWorkspace, in io.Reader, terminal bool, args ...string) (string, string, error) {
		t.Helper()
		cmd := cli.NewNextCandidateApprovalCommand(p)
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		if terminal {
			cmd.SetErr(approvalTerminalWriter{&stderr})
		} else {
			cmd.SetErr(&stderr)
		}
		cmd.SetIn(in)
		cmd.SetArgs(args)
		e := cmd.ExecuteContext(c)
		return stdout.String(), stderr.String(), e
	}
	tty := func(s string) *approvalTerminalReader { return &approvalTerminalReader{Reader: strings.NewReader(s)} }
	bad := func(in io.Reader, terminal bool, args ...string) {
		t.Helper()
		before := writes()
		out, _, err := run(ctx, fresh(), in, terminal, args...)
		if err == nil || writes() != before || out != "" {
			t.Fatal("invalid command accepted/wrote", args, err)
		}
	}
	oldRetry := false
	for _, cmd := range cli.NewWithApp("test", &app.App{}).Commands() {
		if cmd.Name() == "retry" && cmd.Use == "retry OUTBOX" {
			oldRetry = true
		}
		if cmd.Name() == "enbu-next-candidate-approval" || cmd.Name() == "approve" || cmd.Name() == "recovery" || (cmd.Name() == "retry" && cmd.Use != "retry OUTBOX") {
			t.Fatal("candidate registered on production CLI")
		}
	}
	if !oldRetry {
		t.Fatal("production retry OUTBOX missing")
	}
	bad(strings.NewReader("1\n"+code+"\n"), false, "approve", join)
	bad(tty("1\n"+code+"\n"), true, "approve", "bad-id")
	bad(tty("1\n"+code+"\n"), true, "retry", join)
	bad(tty("1\n"+code+"\n"), true, "approve", join, "--yes")
	bad(tty(""), true, "approve", join)
	bad(tty("q\n"), true, "approve", join)
	bad(tty("0\n"), true, "approve", join)
	bad(tty("2\n"), true, "approve", join)
	bad(tty("1\n"), true, "approve", join)
	bad(tty("1\n\n"), true, "approve", join)
	bad(tty("1\n00\n"), true, "approve", join)
	bad(tty("1\n"+code), true, "approve", join) // EOF must not approve.
	bad(tty("1\n"+strings.Repeat("f", 256)+"\n"), true, "approve", join)
	expired := tty("1\n" + code + "\n")
	expired.before = func() {
		if expired.before != nil {
			expired.before = nil
			x.fake.Advance(5 * time.Minute)
		}
	}
	bad(expired, true, "approve", join)
	canceled, cancel := context.WithCancel(ctx)
	stop := tty("1\n" + code + "\n")
	reads := 0
	stop.before = func() {
		reads++
		if reads >= 3 {
			cancel()
		}
	}
	before := writes()
	if out, _, e := run(canceled, fresh(), stop, true, "approve", join); e == nil || out != "" || writes() != before {
		t.Fatal("cancelled approval wrote", e)
	}
	cancel()
	if writes() != 0 {
		t.Fatal("invalid or cancelled CLI wrote")
	}
	f.r.mu.Lock()
	f.r.dropNextBlob = true
	f.r.mu.Unlock()
	// One terminal invocation with explicit comparison, then actual partial
	// OCI publication. No process- or command-external approval token.
	out, prompt, e := run(ctx, fresh(), tty("1\n"+code+"\n"), true, "approve", join)
	if e == nil || out != "" || !strings.Contains(prompt, "Approval is pending") || !strings.Contains(prompt, code) || !strings.Contains(prompt, x.reader.Approval.Name) || writes() == 0 {
		t.Fatal("partial CLI outcome incorrect", e)
	}
	before = writes()
	bad(tty("1\n"+code+"\n"), true, "approve", join)
	bad(tty("1\n00\n"), true, "retry", join)
	if writes() != before {
		t.Fatal("invalid pending command wrote")
	}
	// New app port and new command instance: tokens from the first call
	// are unavailable. Fresh observations + explicit code must suffice.
	resumed, e := x.coldPort()
	if e != nil {
		t.Fatal("cold session rebuild after partial", e)
	}
	if writes() != before {
		t.Fatal("cold reconstruction wrote")
	}
	out, prompt, e = run(ctx, resumed, tty("1\n"+code+"\n"), true, "retry", join)
	if e != nil || !strings.Contains(prompt, "Enter the code") || writes() <= before {
		t.Fatal("explicit retry failed", e)
	}
	var response struct {
		OK   bool
		Data app.NextCandidateStatus
	}
	if e = json.Unmarshal([]byte(out), &response); e != nil || !response.OK || response.Data.Sequence != 2 || response.Data.LocalGeneration != 3 || response.Data.KeyGeneration != 3 || response.Data.LiveVersions != 1 {
		t.Fatal(response, e)
	}
	before = writes()
	if out, _, e := run(ctx, fresh(), tty("1\n"+code+"\n"), true, "retry", join); e == nil || out != "" || writes() != before {
		t.Fatal("stale repeated invocation accepted", e)
	}
	out, _, e = run(ctx, resumed, strings.NewReader(""), false, "status")
	var current struct {
		OK   bool
		Data app.NextCandidateStatus
	}
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal([]byte(out), &current); e != nil || !current.OK || current.Data != response.Data || writes() != before {
		t.Fatal(current, e)
	}
	out, _, e = run(ctx, resumed, strings.NewReader(""), false, "recovery")
	if e != nil {
		t.Fatal(e)
	}
	var recovery struct {
		OK   bool
		Data app.NextCandidateRecoveryStatus
	}
	if e = json.Unmarshal([]byte(out), &recovery); e != nil || !recovery.OK || recovery.Data.Pending || recovery.Data.LocalGeneration != 3 || writes() != before {
		t.Fatal(recovery, e)
	}
	persisted, e := x.readPin()
	if e != nil || persisted.Value.Sequence != 2 || persisted.LocalGeneration != 3 {
		t.Fatal("persisted exact candidate position differs", persisted, e)
	}
}
