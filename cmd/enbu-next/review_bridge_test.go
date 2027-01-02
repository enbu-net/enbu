//go:build nextuitest

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

// Block only the next test publication before doing any write.
type reviewGate struct {
	*store.Memory
	stop string
}

func (r *reviewGate) Create(ctx context.Context, key string, raw []byte) error {
	if r.stop != "" && strings.HasPrefix(key, r.stop) {
		r.stop = ""
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(15 * time.Second):
			return errors.New("no user action")
		}
	}
	return r.Memory.Create(ctx, key, raw)
}

type reviewSession struct {
	d             *Desktop
	gate          *reviewGate
	owner, reader *next.Client
	scope         next.Scope
	src           string
}

func TestReviewBridge(t *testing.T) {
	t.Parallel()
	r := newReview(t)
	defer r.d.session.close()
	for data := range r.requests(t) {
		r.step(t, data)
	}
}

func newReview(t *testing.T) *reviewSession {
	t.Helper()
	ctx := t.Context()
	gate := &reviewGate{Memory: store.NewMemory()}
	owner, err := next.Init(ctx, gate, store.NewMemory(), testKeys(t))
	must(t, err)
	scope := owner.Info().Scopes[0]
	reader, err := next.OpenAt(ctx, gate, store.NewMemory(), testKeys(t), owner.Pin())
	must(t, err)
	raw, err := reader.Request(ctx, scope)
	must(t, err)
	must(t, owner.AdmitMany(ctx, scope, []next.Admission{{Device: reader.Device(), Request: raw, Role: next.Reader, Label: "田中"}}))
	src := filepath.Join(t.TempDir(), "会議資料.txt")
	must(t, os.WriteFile(src, []byte("提出前の資料"), 0600))
	s := &session{ctx: ctx, c: owner, url: "s3://example/team"}
	r := &reviewSession{gate: gate, owner: owner, reader: reader, scope: scope, src: src}
	folder := filepath.Join(t.TempDir(), "配布用")
	must(t, os.MkdirAll(filepath.Join(folder, "資料"), 0o700))
	must(t, os.WriteFile(filepath.Join(folder, "資料", "手順.txt"), []byte("一括送信"), 0o600))
	must(t, os.WriteFile(filepath.Join(folder, ".private"), []byte("skip"), 0o600))
	r.d = &Desktop{session: s, directory: func() (string, error) { return folder, nil }, open: func() (string, error) { return r.src, nil }}
	return r
}

func (r *reviewSession) requests(t *testing.T) <-chan string {
	t.Helper()
	requests := make(chan string)
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	go func() {
		defer close(requests)
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			if scanner.Text() == "@cancel" {
				r.d.Cancel()
				continue
			}
			select {
			case requests <- scanner.Text():
			case <-done:
				return
			}
		}
	}()
	return requests
}

func (r *reviewSession) step(t *testing.T, data string) {
	t.Helper()
	ctx := t.Context()
	scope, owner, reader, gate := r.scope, r.owner, r.reader, r.gate
	out := json.NewEncoder(os.Stdout)
	switch data {
	case "@observe":
		st, e := reader.Sync(ctx, scope)
		must(t, e)
		must(t, out.Encode(map[string]any{"files": len(st.Files), "role": st.Members[reader.Device()], "warning": r.d.needsWarning()}))
	case "@remote":
		_, e := reader.Share(ctx, scope, []next.Edit{{Name: "追加資料.txt", Data: []byte("new")}})
		must(t, e)
		must(t, out.Encode(true))
	case "@repeated":
		r.repeated(t)
		must(t, out.Encode(true))
	case "@many":
		r.src = filepath.Join(t.TempDir(), "参考資料.txt")
		must(t, os.WriteFile(r.src, []byte("draft"), 0600))
		batch := make([]next.Admission, 0, 10)
		for i := range 10 {
			dev, e := next.OpenAt(ctx, gate, store.NewMemory(), testKeys(t), owner.Pin())
			must(t, e)
			data, e := dev.Request(ctx, scope)
			must(t, e)
			batch = append(batch, next.Admission{Device: dev.Device(), Request: data, Role: next.Reader, Label: fmt.Sprintf("部署 %d", i+1)})
		}
		must(t, owner.AdmitMany(ctx, scope, batch))
		must(t, out.Encode(true))
	case "@stopUpload":
		gate.stop = "e-"
		must(t, out.Encode(true))
	case "@stopRole":
		gate.stop = "r-"
		must(t, out.Encode(true))
	default:
		_, err := fmt.Fprintln(os.Stdout, r.d.Execute(data))
		must(t, err)
	}
}

func (r *reviewSession) repeated(t *testing.T) {
	t.Helper()
	ctx := t.Context()
	scope, owner, reader, s := r.scope, r.owner, r.reader, r.d.session
	name := "座席表.csv"
	src := filepath.Join(t.TempDir(), name)
	_, e := reader.Share(ctx, scope, []next.Edit{{Name: name, Data: []byte("1\n0\n0\n0\n")}})
	must(t, e)
	st, e := owner.Sync(ctx, scope)
	must(t, e)
	var expected string
	for _, f := range st.Files {
		if f.Name == name {
			expected = f.Token
		}
	}
	res := s.call(&operation{Action: actDownload, Name: name, Path: src})
	if !res.OK {
		t.Fatal(res.Message)
	}
	must(t, os.WriteFile(src, []byte("1\n0\n1\n0\n"), 0600))
	_, e = reader.Share(ctx, scope, []next.Edit{{Name: name, Expected: expected, Data: []byte("0\n0\n0\n1\n")}})
	must(t, e)
	r.src = src
}
