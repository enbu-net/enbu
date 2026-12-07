package storage

import (
	"context"
	"reflect"
	"testing"

	"oras.land/oras-go/v2/registry/remote/auth"
)

func TestNewOCIPlainHTTPWithoutCredentialIsAnonymous(t *testing.T) {
	t.Parallel()
	s, err := newOCI("registry.example/team/secrets", nil, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, ok := s.repo.Client.(*auth.Client)
	if !ok {
		t.Fatalf("client is %T, want *auth.Client", s.repo.Client)
	}
	got, err := client.Credential(context.Background(), "registry.example")
	if err != nil || !reflect.DeepEqual(got, auth.EmptyCredential) {
		t.Fatalf("plaintext credential = %+v, %v; want anonymous", got, err)
	}
}

func TestNewOCIKeepsExplicitCredential(t *testing.T) {
	t.Parallel()
	want := auth.Credential{Username: "alice", Password: "token"}
	explicit := func(context.Context, string) (auth.Credential, error) { return want, nil }
	s, err := newOCI("registry.example/team/secrets", explicit, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	client, ok := s.repo.Client.(*auth.Client)
	if !ok {
		t.Fatalf("client is %T, want *auth.Client", s.repo.Client)
	}
	got, err := client.Credential(context.Background(), "registry.example")
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("explicit credential = %+v, %v; want %+v", got, err, want)
	}
}
