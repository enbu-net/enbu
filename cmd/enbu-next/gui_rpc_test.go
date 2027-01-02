//go:build nextuitest

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// Drive the real desktop entry point. Both native dialogs point to the
// test's disposable working directory. No test actions exist in the API.
func TestGUIBridge(t *testing.T) {
	t.Parallel()
	s := testSession(t)
	withConflict(t, s)
	_, err := s.c.Share(s.ctx, s.c.Info().Scopes[0], []next.Edit{
		{Name: "議事録.txt", Data: []byte("開始　9時\n会場　本社\n")},
		{Name: "見積書.csv", Data: []byte("品名,数量\n用紙,1\n")},
	})
	must(t, err)
	must(t, s.c.Cut(s.ctx, s.c.Info().Scopes[0]))
	prepareOffline(t, s)
	d := Desktop{session: s,
		open: func() (string, error) {
			if _, err := os.Stat("手順書.bin"); err == nil {
				return filepath.Abs("手順書.bin")
			}
			return filepath.Abs("議事録.txt")
		},
		save: func(string) (string, error) { return filepath.Abs("保存.bin") },
	}
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		if s.c == nil {
			t.Fatal("operation after close")
		}
		_, err = fmt.Fprintln(os.Stdout, d.Execute(in.Text()))
		must(t, err)
	}
	must(t, in.Err())
}

func prepareOffline(t *testing.T, s *session) {
	t.Helper()
	const name = "議事録.txt"
	if r := s.call(&operation{Action: actDownload, Name: name, Path: name}); !r.OK {
		t.Fatal(r.Message)
	}
	st, err := s.c.Sync(s.ctx, s.c.Info().Scopes[0])
	must(t, err)
	for _, f := range st.Files {
		if f.Name == name {
			_, err = s.c.Share(s.ctx, st.Scope, []next.Edit{{Name: name, Expected: f.Token, Data: []byte("開始　9時\n会場　大阪支社\n")}})
			must(t, err)
			must(t, s.c.Cut(s.ctx, st.Scope))
			return
		}
	}
	t.Fatal("missing test document")
}
