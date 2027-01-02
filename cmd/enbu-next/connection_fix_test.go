package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type unlistable struct{ next.Remote }

func (unlistable) List(context.Context, string) ([]string, error) {
	return nil, errors.New("listing forbidden")
}

func TestFailedFirstViewReleasesOnlyNewSession(t *testing.T) {
	t.Parallel()
	ctx, repo, disk, keys := t.Context(), store.NewMemory(), store.NewMemory(), testKeys(t)
	_, err := next.Init(ctx, repo, disk, keys)
	must(t, err)
	fresh := func() *session {
		c, err := next.Open(ctx, unlistable{repo}, disk, keys, next.ID{})
		must(t, err)
		return &session{ctx: ctx, c: c, url: "s3://example/team"}
	}
	for _, action := range []string{actOpen, actInit, actStatus} {
		s := fresh()
		released := false
		s.release = func() { released = true }
		err = s.first(&operation{Action: action, Paged: true}, new(response))
		if err == nil || s.c != nil || !released || errors.Is(err, errCreated) != (action == actInit) {
			t.Fatal("kept a session that never showed anything", action, err)
		}
	}
	if failure(errors.Join(errCreated, io.ErrUnexpectedEOF)).Code != "created" {
		t.Fatal("completed creation reported as a plain failure")
	}
	s := fresh()
	if r := s.call(&operation{Action: actStatus}); r.OK || s.c == nil {
		t.Fatal("closed an established session")
	}
	// The creating device can repeat init after its first view failed.
	c, err := initialize(ctx, repo, disk, keys)
	must(t, err)
	_, err = c.Share(ctx, c.Info().Scopes[0], []next.Edit{{Name: "a", Data: []byte("b")}})
	must(t, err)
	must(t, c.Cut(ctx, c.Info().Scopes[0]))
	if _, err = initialize(ctx, repo, disk, keys); !errors.Is(err, next.ErrConflict) {
		t.Fatal("init reopened a used workspace", err)
	}
	if _, err = initialize(ctx, repo, store.NewMemory(), testKeys(t)); err == nil {
		t.Fatal("another device initialized an occupied store")
	}
}

func TestStorageAddressForms(t *testing.T) {
	t.Parallel()
	const custom = "s3://bucket/team?endpoint=https%3A%2F%2Fminio.example&path_style=true"
	for raw, want := range map[string]string{
		"s3://bucket/team": "s3://bucket/team",
		"s3://bucket/team?path_style=true&endpoint=https://MinIO.example:443/": custom,
		"s3://bucket/team?endpoint=https://s3.amazonaws.com":                   "s3://bucket/team",
		"s3://bucket/team?endpoint=http://localhost:9000":                      "s3://bucket/team?endpoint=http%3A%2F%2Flocalhost%3A9000",
	} {
		got := canonicalStore(raw)
		if _, err := location(got); err != nil || got != want {
			t.Fatal(raw, got, err)
		}
	}
	for _, raw := range []string{
		"s3://bucket/team?endpoint=http://minio.example", "s3://bucket/team?endpoint=https://user@minio.example",
		"s3://bucket/team?endpoint=https://minio.example/path", "s3://bucket/team?endpoint=https://minio.example&endpoint=https://b.example",
		"s3://bucket/team?path_style=false", "s3://bucket/team?token=x", "s3://bucket/team?region=", "s3://bucket/team?region=A%20B",
		"oci://ghcr.io/owner/team?endpoint=https://minio.example", "s3://bucket/team?", "s3://bucket/team?endpoint=https://例え.example",
	} {
		if _, err := location(canonicalStore(raw)); err == nil {
			t.Fatal("accepted", raw)
		}
	}
	if _, err := location("s3://bucket/team?path_style=true&endpoint=https://minio.example"); err == nil {
		t.Fatal("a second spelling is not canonical")
	}
	if !samePlace(custom, custom+"&region=auto") || samePlace(custom, "s3://bucket/team") {
		t.Fatal("one place must have one journal, two services two")
	}
	code, err := encodeInvite(invite{Store: custom, Pin: next.Pin{Genesis: next.ID{1}, Head: next.ID{2}}})
	must(t, err)
	r := (&session{ctx: t.Context()}).call(&operation{Action: actInspect, Invite: code})
	if !r.OK || r.Endpoint != "https://minio.example" || r.Name != custom {
		t.Fatal("invite does not show its endpoint", r)
	}
}

func TestCustomEndpointNeedsConsentForSystemKeys(t *testing.T) {
	t.Parallel()
	p, err := location(canonicalStore("s3://bucket/team?endpoint=https://minio.example&path_style=true"))
	must(t, err)
	if _, err = awsClient(new(operation), p); !errors.Is(err, errEndpoint) || failure(err).Code != "endpoint_confirmation" {
		t.Fatal("system credentials offered to an unconfirmed endpoint", err)
	}
	for _, o := range []*operation{{SystemCredentials: true}, {User: "id", Token: "key"}} {
		c, err := awsClient(o, p)
		must(t, err)
		if c.EndpointURL().String() != "https://minio.example" {
			t.Fatal(c.EndpointURL())
		}
	}
	c, err := awsClient(new(operation), new(place))
	must(t, err)
	if c.EndpointURL().Host != amazonHost {
		t.Fatal(c.EndpointURL())
	}
}

func TestRoleRemovalIsExplicit(t *testing.T) {
	t.Parallel()
	for _, x := range []struct {
		args string
		err  error
	}{
		{"--from writer --confirm", errRole},
		{"--from writer --role reader --remove --confirm", errRole},
		{"--from writer --remove", errConfirm},
		{"--from writer --remove --confirm", nil},
		{"--from writer --role reader --confirm", nil},
	} {
		o, err := arguments(append([]string{actRole}, strings.Fields(x.args)...), nil)
		must(t, err)
		if err = o.check(); !errors.Is(err, x.err) {
			t.Fatal(x.args, err)
		}
	}
	if (&operation{Action: actDelete, Remove: true, Confirm: true}).check() == nil {
		t.Fatal("ignored option")
	}
}

func TestRPCStopsWhileWaitingForInput(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	in, w := io.Pipe()
	defer func() { _ = w.Close() }()
	done := make(chan error, 1)
	go func() { done <- (&session{ctx: ctx}).lines(in, io.Discard) }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, errCancel) {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("interrupt ignored")
	}
}

func TestJournalInUseIsNamed(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	dir, held, err := deviceJournal(base, "s3://example/team", true)
	must(t, err)
	_, _, err = deviceJournal(base, "s3://example/team", false)
	if !errors.Is(err, store.ErrInUse) || failure(err).Code != "in_use" {
		t.Fatal(err)
	}
	must(t, held.Close())
	if name := bridgedName(dir); name != program+"/"+storeID("s3://example/team") || strings.ContainsRune(name, os.PathSeparator) && filepath.IsAbs(name) {
		t.Fatal("bridged keys of two journals would collide", name)
	}
}
