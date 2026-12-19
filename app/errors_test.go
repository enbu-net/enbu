package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestNormalizeError(t *testing.T) {
	t.Parallel()
	for cause, want := range map[error]apperr.Code{
		artifact.ErrConflict: apperr.CodeConflict, artifact.ErrControlFork: apperr.CodeControlForked,
		artifact.ErrAuthority: apperr.CodeAccessDenied, artifact.ErrIncompleteCut: apperr.CodeUntrusted,
		storage.ErrCorrupt: apperr.CodeUntrusted, storage.ErrNotFound: apperr.CodeUnavailable,
		artifact.ErrDependency: apperr.CodeUnavailable, repository.ErrHistoryFull: apperr.CodeHistoryFull,
		apperr.Wrap(apperr.CodeConflict, "", artifact.ErrAuthority, nil): apperr.CodeConflict,
	} {
		err := fmt.Errorf("reading object: %w", cause)
		normalizeError(&err)
		normalizeError(&err)
		if !errors.Is(err, cause) || !apperr.Is(err, want) {
			t.Fatalf("%v became %v, want %s", cause, err, want)
		}
	}
}

func TestProjectIdentityAndStorage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := &App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), RepoDetector: apptest.Repo("Test", "Example"), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	url, err := a.DefaultStorageURL(ctx)
	if err != nil || url != "oci://ghcr.io/test/example-enbu" {
		t.Fatal(url, err)
	}
	path := filepath.Join(a.RepositoryDir, ArtifactDescriptor)
	if _, err := a.InitArtifactRepository(ctx, path, url); err != nil {
		t.Fatal(err)
	}
	info, _, err := a.CreateIdentity(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.IdentityInfo(ctx)
	if err != nil || !reflect.DeepEqual(got, info) {
		t.Fatal(got, err)
	}
}

// A storage or GitHub request that got no answer tells the person to check
// the connection; a cancelled one stays a cancellation.
func TestNormalizeErrorNetworkFailures(t *testing.T) {
	t.Parallel()
	refused := &url.Error{Op: "Get", URL: "https://registry.example/v2/", Err: &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}}
	unresolved := &url.Error{Op: "Get", URL: "https://registry.example/v2/", Err: &net.DNSError{Err: "no such host", Name: "registry.example", IsNotFound: true}}
	for _, cause := range []error{refused, unresolved} {
		err := fmt.Errorf("listing roots: %w", cause)
		normalizeError(&err)
		if !apperr.Is(err, apperr.CodeNetworkUnreachable) || !errors.Is(err, cause) {
			t.Errorf("%v became %v, want network_unreachable", cause, err)
		}
	}
	timedOut := &url.Error{Op: "Get", URL: "https://registry.example/v2/", Err: context.DeadlineExceeded}
	err := fmt.Errorf("listing roots: %w", timedOut)
	normalizeError(&err)
	if !apperr.Is(err, apperr.CodeNetworkUnreachable) {
		t.Errorf("a request that timed out became %v, want network_unreachable", err)
	}
	// context.DeadlineExceeded is a net.Error too, but a deadline that expires
	// with no request in flight says nothing about the network.
	for _, cause := range []error{
		&url.Error{Op: "Get", URL: "https://registry.example/v2/", Err: context.Canceled},
		context.DeadlineExceeded,
	} {
		err := fmt.Errorf("waiting: %w", cause)
		normalizeError(&err)
		if apperr.Is(err, apperr.CodeNetworkUnreachable) {
			t.Errorf("%v became %v", cause, err)
		}
	}
}
