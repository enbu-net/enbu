package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

const (
	originURL = "s3://sample/team"
	copiedURL = "s3://newcopy/team"
	lastURL   = "s3://lastcopy/team"
)

func remoteCopy(t *testing.T, source next.Remote) *store.Memory {
	t.Helper()
	ctx := t.Context()
	dst := store.NewMemory()
	names, err := source.List(ctx, "")
	must(t, err)
	for _, name := range names {
		b, e := source.Get(ctx, name)
		must(t, e)
		must(t, dst.Create(ctx, name, b))
	}
	return dst
}

func blockedAddress(t *testing.T, base, url string) {
	t.Helper()
	for _, create := range []bool{false, true} {
		if _, j, err := deviceJournal(base, url, create); err == nil {
			_ = j.Close()
			t.Fatalf("opened retired address %q, create=%v", url, create)
		}
	}
}

func TestSwitchPreservesJournalAndPin(t *testing.T) {
	t.Parallel()
	ctx, base := t.Context(), t.TempDir()
	dir, j, err := deviceJournal(base, originURL, true)
	must(t, err)
	t.Cleanup(func() { _ = j.Close() })
	a, k := store.NewMemory(), testKeys(t)
	c, err := next.Init(ctx, a, j, k)
	must(t, err)
	rollback := remoteCopy(t, a)
	_, err = c.NewScope(ctx)
	must(t, err)
	pinned := c.Pin()
	b := remoteCopy(t, a)
	s := session{ctx: ctx, c: c, url: originURL, release: func() { _ = j.Close() }}
	r := &response{}
	if err = s.switchVerified(base, copiedURL, a, rollback, r); err == nil || s.c == nil {
		t.Fatal("switched to stale copy")
	}
	must(t, s.switchVerified(base, copiedURL, a, b, r))
	if s.c != nil || r.Message == "" {
		t.Fatal("session still open")
	}
	blockedAddress(t, base, originURL)
	actual, j2, err := deviceJournal(base, copiedURL, false)
	must(t, err)
	t.Cleanup(func() { _ = j2.Close() })
	if actual != dir {
		t.Fatal("identity was moved")
	}
	if _, e := next.Open(ctx, rollback, j2, k, next.ID{}); !errors.Is(e, next.ErrFork) {
		t.Fatalf("rollback accepted: %v", e)
	}
	reopened, err := next.Open(ctx, b, j2, k, next.ID{})
	must(t, err)
	if reopened.Pin() != pinned || reopened.Device() != c.Device() {
		t.Fatal("lost local trust")
	}
	must(t, commitAddress(ctx, base, copiedURL, lastURL))
	must(t, j2.Close())
	blockedAddress(t, base, originURL)
	blockedAddress(t, base, copiedURL)
	actual, j3, err := deviceJournal(base, lastURL, false)
	must(t, err)
	must(t, j3.Close())
	if actual != dir {
		t.Fatal("followed chained aliases")
	}
}

func TestSwitchReservationAndCollision(t *testing.T) {
	t.Parallel()
	ctx, base := t.Context(), t.TempDir()
	_, j, err := deviceJournal(base, originURL, true)
	must(t, err)
	must(t, j.Close())
	_, j, err = deviceJournal(base, lastURL, true)
	must(t, err)
	must(t, j.Close())
	if e := commitAddress(ctx, base, originURL, lastURL); !errors.Is(e, next.ErrConflict) {
		t.Fatal("overwrote identity")
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if e := commitAddress(stop, base, originURL, copiedURL); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	blockedAddress(t, base, copiedURL)
	_, j, err = deviceJournal(base, originURL, false)
	must(t, err)
	must(t, j.Close())
	must(t, commitAddress(ctx, base, originURL, copiedURL))
	book, err := store.OpenDisk(filepath.Join(base, program))
	must(t, err)
	must(t, book.Remove(storeID(originURL)+currentSuffix))
	must(t, book.Close())
	blockedAddress(t, base, originURL)
	blockedAddress(t, base, copiedURL)
}

func TestSwitchChecksEveryObjectAndInbox(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := store.NewMemory()
	owner, err := next.Init(ctx, a, store.NewMemory(), testKeys(t))
	must(t, err)
	must(t, a.Write("b-example", []byte{1}))
	b := remoteCopy(t, a)
	must(t, b.Write("b-example", []byte{2}))
	if !errors.Is(store.VerifyCopy(ctx, a, b), next.ErrConflict) {
		t.Fatal("different body accepted")
	}
	must(t, b.Write("b-example", []byte{1}))
	must(t, b.Write("b-extra", []byte{3}))
	if !errors.Is(store.VerifyCopy(ctx, a, b), next.ErrConflict) {
		t.Fatal("extra object accepted")
	}
	s := session{ctx: ctx, c: owner, url: originURL}
	for _, url := range []string{originURL, "oci://ghcr.io/owner/team", "not a URL"} {
		if s.call(&operation{Action: actSwitchStorage, NewStore: url, Confirm: true}).Code != "invalid" {
			t.Fatal("invalid change allowed")
		}
	}
	if s.call(&operation{Action: actSwitchStorage, NewStore: copiedURL}).Code != "confirmation_required" {
		t.Fatal("confirmation bypass")
	}
	member, err := next.OpenAt(ctx, a, store.NewMemory(), testKeys(t), owner.Pin())
	must(t, err)
	scope := owner.Info().Scopes[0]
	req, err := member.Request(ctx, scope)
	must(t, err)
	must(t, owner.Admit(ctx, scope, req, member.Device(), next.Writer))
	_, err = member.Share(ctx, scope, []next.Edit{{Name: "changed", Data: []byte("new")}})
	must(t, err)
	b = remoteCopy(t, a)
	for _, c := range []*next.Client{owner, member} {
		if !errors.Is(c.CheckStorageCopy(ctx, a, b), next.ErrPending) {
			t.Fatal("accepted active writers")
		}
	}
}
