package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func TestMachineCLI(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "共有データ.bin")
	dst := filepath.Join(dir, "保存したデータ")
	data := bytes.Repeat([]byte{0xff, 0, 0x80, 2, 10, 13}, 800000)
	must(t, os.WriteFile(path, data, 0o600))
	s := testSession(t)
	requests := []operation{{Action: actOpen, Store: s.url}, {Action: actUpload, Path: path},
		{Action: actDownload, Name: filepath.Base(path), Path: dst}, {Action: actCut, Confirm: true},
		{Action: actPrune, Confirm: true}, {Action: actClose}}
	var in, out bytes.Buffer
	for i := range requests {
		must(t, json.NewEncoder(&in).Encode(&requests[i]))
	}
	must(t, s.lines(&in, &out))
	if out.Len() > 24000 {
		t.Fatal("CLI printed file content")
	}
	decoder := json.NewDecoder(&out)
	for _, op := range requests {
		var result response
		must(t, decoder.Decode(&result))
		if !result.OK {
			t.Fatalf("%s: %s", op.Action, result.Message)
		}
	}
	got, err := os.ReadFile(dst)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("CLI changed file")
	}
	out.Reset()
	err = run(t.Context(), []string{"delete", "--json"}, strings.NewReader(`{"token":"sensitive"}`), &out)
	if !errors.Is(err, errReported) || !strings.Contains(out.String(), "confirmation_required") || strings.Contains(out.String(), "sensitive") {
		t.Fatal(out.String())
	}
}

func TestOpaqueDotenvFile(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	src := filepath.Join(t.TempDir(), ".env")
	dst := filepath.Join(t.TempDir(), ".env")
	data := []byte("A=one\r\nA=two\r\nB=${A}\r\n\x00\xff")
	must(t, os.WriteFile(src, data, 0o600))
	if r := s.call(&operation{Action: actUpload, Path: src}); !r.OK {
		t.Fatal(r.Message)
	}
	if r := s.call(&operation{Action: actDownload, Name: ".env", Path: dst}); !r.OK {
		t.Fatal(r.Message)
	}
	got, err := os.ReadFile(dst)
	must(t, err)
	if !bytes.Equal(got, data) {
		t.Fatal("file contents changed")
	}
}

func TestHumanAndMachineConfirmations(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	_, err := s.c.Share(s.ctx, s.c.Info().Scopes[0], []next.Edit{{Name: "data", Data: []byte("before")}})
	must(t, err)
	result := s.call(&operation{Action: actStatus})
	if !result.OK {
		t.Fatal(result.Message)
	}
	f := result.View.Files[0]
	path := filepath.Join(t.TempDir(), "data")
	must(t, os.WriteFile(path, []byte("a"), 0o600))
	old := &operation{Action: actUpload, Name: f.Name, Expected: f.Expected, Path: path}
	if s.call(old).Code != "confirmation_required" {
		t.Fatal("implicit overwrite")
	}
	old.Confirm = true
	if s.call(old).Code != "conflict" {
		t.Fatal("untracked file silently replaced an existing version")
	}
	old.Resolve = true
	if !s.call(old).OK || s.call(old).Code != "conflict" {
		t.Fatal("stale replacement")
	}
	if _, err := parseOperation([]byte(`{"action":"delete","force":true}`)); err == nil {
		t.Fatal("unknown option accepted")
	}
	if _, err := parseOperation([]byte(`{"action":"status"}{}`)); err == nil {
		t.Fatal("ambiguous input")
	}
	o, err := arguments([]string{"role", "--role", "writer", "--from", "reader", "--confirm"}, strings.NewReader(""))
	must(t, err)
	if o.Role != "writer" || o.From != "reader" || !o.Confirm {
		t.Fatal("flags")
	}
	if err := run(t.Context(), nil, strings.NewReader(""), io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestNativePickerAndSingleUseTickets(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "データ")
	dest := filepath.Join(dir, "取得")
	data := []byte{0xff, 0, 1, 2}
	must(t, os.WriteFile(path, data, 0o600))
	s := testSession(t)
	d := Desktop{session: s, open: func() (string, error) { return path, nil }, save: func(string) (string, error) { return dest, nil }}
	opened := d.execute(`{"action":"status"}`)
	if !opened.OK {
		t.Fatal(opened.Code)
	}
	if d.execute(`{"action":"upload","path":"/tmp/other"}`).OK {
		t.Fatal("raw path accepted")
	}
	ticket := d.execute(`{"action":"choose"}`)
	if !ticket.OK || ticket.Size != "4" {
		t.Fatal(ticket)
	}
	op := operation{Action: actUpload, Name: ticket.Name, ID: ticket.ID, Anchor: opened.View.Anchor}
	raw, err := json.Marshal(&op)
	must(t, err)
	var result response
	must(t, json.Unmarshal([]byte(d.Execute(string(raw))), &result))
	if !result.OK || d.execute(string(raw)).OK {
		t.Fatal("wrong ticket behavior", result.Code)
	}
	if !d.execute(`{"action":"download","name":"データ"}`).OK {
		t.Fatal("save")
	}
	b, err := os.ReadFile(dest)
	must(t, err)
	if !bytes.Equal(data, b) {
		t.Fatal("wrong file")
	}
	ticket = d.execute(`{"action":"choose"}`)
	must(t, os.WriteFile(path, []byte("changed"), 0o600))
	op.ID, op.Name = ticket.ID, ticket.Name
	raw, err = json.Marshal(&op)
	must(t, err)
	if d.execute(string(raw)).Code != "conflict" {
		t.Fatal("picked file changed")
	}
}

func TestTwoDeviceJoin(t *testing.T) {
	t.Parallel()
	k, other := testKeys(t), testKeys(t)
	r := store.NewMemory()
	ctx := t.Context()
	a, err := next.Init(ctx, r, store.NewMemory(), k)
	must(t, err)
	b, err := next.OpenAt(ctx, r, store.NewMemory(), other, a.Pin())
	must(t, err)
	scope := a.Info().Scopes[0]
	path := filepath.Join(t.TempDir(), "join")
	raw, err := b.Request(ctx, scope)
	must(t, err)
	must(t, saveBytes(path, raw))
	req, err := wire.DecodeJoinRequest(raw, joinLimit)
	must(t, err)
	s := session{ctx: ctx, c: a}
	op := &operation{Action: actApprove, Path: path, Code: "123", Label: "田中", Role: "reader", Confirm: true}
	if s.call(op).Code != "denied" {
		t.Fatal("missing independent confirmation")
	}
	op.Code = req.ComparisonCode()
	if !s.call(op).OK {
		t.Fatal("approval")
	}
	st, err := b.Sync(ctx, scope)
	must(t, err)
	if st.Labels[b.Device()] != "田中" || st.Members[b.Device()] != next.Reader {
		t.Fatal("wrong rights")
	}
}

func TestNativeWarningAndReviewBindings(t *testing.T) {
	t.Parallel()
	s := &session{ctx: t.Context()}
	defer s.close()
	d := Desktop{session: s}
	if d.needsWarning() {
		t.Fatal("no space was open")
	}
	d.mu.Lock()
	if !d.needsWarning() {
		t.Fatal("busy operation allowed close")
	}
	d.mu.Unlock()
	s = testSession(t)
	withConflict(t, s)
	d.session = s
	opened := d.execute(`{"action":"status"}`)
	if !opened.OK || d.needsWarning() {
		t.Fatal("unexpected pending work")
	}
	var f fileInfo
	for i := range opened.View.Files {
		if opened.View.Files[i].Related {
			f = opened.View.Files[i]
		}
	}
	op := operation{Action: actSuggest, Name: f.Name, Anchor: opened.View.Anchor, Expected: f.Expected}
	preview := s.call(&op)
	if !preview.OK || preview.ID == "" || preview.Text != "" {
		t.Fatal("unrequested plaintext")
	}
	op.Preview = true
	preview = s.call(&op)
	if !preview.OK || !strings.Contains(preview.Text, "東口") {
		t.Fatal("missing suggestion")
	}
	op.Action, op.ID = actMerge, preview.ID
	if s.call(&op).Code != "confirmation_required" {
		t.Fatal("accepted without review")
	}
	op.Confirm = true
	if !s.call(&op).OK || !d.needsWarning() {
		t.Fatal("expected incomplete sync warning")
	}
	if s.call(&op).Code != "conflict" {
		t.Fatal("stale review accepted")
	}
	must(t, s.c.Cut(t.Context(), s.c.Info().Scopes[0]))
	if d.needsWarning() {
		t.Fatal("acknowledgement did not clear warning")
	}
	if failure(next.ErrFull).Code != "full" {
		t.Fatal("unhelpful capacity error")
	}
}

func TestPagedMetadataSearchAndStaleCursor(t *testing.T) {
	t.Parallel()
	s := &session{}
	v := &view{Anchor: "pin", Environment: environment{ID: "here"}}
	for i := range 302 {
		v.Files = append(v.Files, fileInfo{Name: fmt.Sprintf("report-%03d", i), Versions: []version{{Size: strconv.Itoa(i)}}})
	}
	s.paginate(v, "")
	if v.Total != 302 || len(v.Files) != 100 {
		t.Fatal("unbounded first page")
	}
	o := &operation{Action: actBrowse, Catalog: v.Catalog, Anchor: v.Anchor, Scope: v.Environment.ID, Offset: 100, SortSize: true}
	r := s.call(o)
	if !r.OK || len(r.Rows) != 100 || r.Rows[0].Name != "report-201" {
		t.Fatal("page sort", r.Code)
	}
	o.Offset, o.Name = 0, "REPORT-30"
	r = s.call(o)
	if !r.OK || len(r.Rows) != 2 || r.Rows[0].Name != "report-301" {
		t.Fatal("search")
	}
	o.Exact = true
	o.Name = "report-300"
	if len(s.call(o).Rows) != 1 {
		t.Fatal("offscreen name collision not found")
	}
	nextPage := &view{Environment: v.Environment, Anchor: "next"}
	s.paginate(nextPage, v.Catalog)
	if !s.call(o).OK {
		t.Fatal("background refresh disrupted the displayed file list")
	}
	s.paginate(nextPage, "")
	if s.call(o).OK {
		t.Fatal("old cursor survived foreground refresh")
	}
	s.close()
	if s.call(o).OK {
		t.Fatal("stale catalog")
	}
}

func TestOffboardConfirmation(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	opened := s.call(&operation{Action: actStatus})
	if !opened.OK {
		t.Fatal(opened.Code)
	}
	o := operation{Action: actOffboard, From: "reader", Anchor: opened.View.Anchor}
	for _, x := range opened.View.Members {
		if x.Role == next.Reader {
			o.Device = x.ID
		}
	}
	if o.Device == "" {
		t.Fatal("missing reader")
	}
	for _, pair := range [][2]bool{{true, false}, {false, true}, {false, false}} {
		o.Confirm, o.StorageRevoked = pair[0], pair[1]
		if s.call(&o).Code != "confirmation_required" {
			t.Fatal("missing second confirmation")
		}
	}
	o.Confirm, o.StorageRevoked = true, true
	o.Action, o.Remove = actRole, true
	if s.call(&o).Code != "invalid" {
		t.Fatal("option silently ignored")
	}
	o.Action, o.Remove = actOffboard, false
	o.Anchor = ""
	if s.call(&o).OK {
		t.Fatal("missing reviewed snapshot")
	}
	o.Anchor = opened.View.Anchor
	if !s.call(&o).OK || s.call(&o).Code != "conflict" {
		t.Fatal("duplicate departure accepted")
	}
}
