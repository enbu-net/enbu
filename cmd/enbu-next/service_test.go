package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/next"
)

func TestHeadlessOwnerMaintenance(t *testing.T) {
	t.Parallel()
	admin, member, scope := participant(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err := admin.Share(ctx, scope, []next.Edit{{Name: "private-file", Data: []byte("private-data")}})
	must(t, err)
	if len(admin.Pending()) != 1 {
		t.Fatal("nothing to confirm")
	}
	var out bytes.Buffer
	s := &session{ctx: ctx, c: admin}
	timer := clock.NewFake()
	done := make(chan error, 1)
	go func() {
		defer cancel()
		done <- s.serve(json.NewEncoder(&out), timer)
	}()
	for range next.IdleTicks + 1 {
		must(t, timer.BlockUntilContext(ctx, 1))
		timer.Advance(serviceInterval)
	}
	must(t, timer.BlockUntilContext(ctx, 1))
	cancel()
	must(t, <-done)
	if len(admin.Pending()) != 0 {
		t.Fatal("no checkpoint while desktop was closed")
	}
	if out.String() != "{\"ok\":true,\"code\":\"running\"}\n{\"ok\":true,\"code\":\"stopped\"}\n" {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := member.serve(json.NewEncoder(&out), timer); !errors.Is(err, errReported) || !strings.Contains(out.String(), `"denied"`) {
		t.Fatalf("member service: %v %s", err, out.String())
	}
}

func TestServiceArguments(t *testing.T) {
	t.Parallel()
	args := []string{actService, "--json"}
	o, err := serviceArguments(args, strings.NewReader(`{"store":"s3://example/team","user":"id","token":"secret","region":"us-east-1","sessionToken":"temporary"}`))
	must(t, err)
	if o.Action != actOpen || o.SessionToken != "temporary" || o.Token != "secret" || o.Region != "us-east-1" {
		t.Fatal("lost credentials")
	}
	_, err = serviceArguments([]string{actService, "--store", "s3://example/team"}, nil)
	must(t, err)
	for _, raw := range []string{
		`{"action":"init","store":"s3://example/team","token":"secret"}`,
		`{"store":"s3://example/team","role":"writer","token":"secret"}`,
		`{"store":"s3://secret@example/team"}`,
		`{"store":"invalid","token":"secret"}`,
	} {
		var b bytes.Buffer
		if err := run(t.Context(), args, strings.NewReader(raw), &b); !errors.Is(err, errReported) || !strings.Contains(b.String(), `"invalid"`) || strings.Contains(b.String(), "secret") {
			t.Fatal("argument validation or redaction failure")
		}
	}
	if !errors.Is((&operation{Action: actService}).check(), next.ErrInvalid) {
		t.Fatal("RPC can start a service")
	}
}
