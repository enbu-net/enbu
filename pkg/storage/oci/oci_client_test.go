package oci

import (
	"context"
	"errors"
	"strings"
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
	if err != nil || got != auth.EmptyCredential {
		t.Fatalf("expected anonymous credential, err = %v", err)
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
	if err != nil || got != want {
		t.Fatalf("explicit credential changed, err = %v", err)
	}
}

// A storage URL that names no repository is the URL's mistake: the caller
// tells it apart from a registry failure through ErrInvalidRepository.
func TestNewOCIRefusesWhatIsNotARepository(t *testing.T) {
	t.Parallel()
	for _, ref := range []string{"registry.example", "registry.example/Team/App", "registry.example/team/app:v1", "registry.example/team/app@sha256:" + strings.Repeat("0", 64)} {
		if _, err := New(ref, nil, true); !errors.Is(err, ErrInvalidRepository) {
			t.Errorf("New(%q) error = %v, want ErrInvalidRepository", ref, err)
		}
	}
}
