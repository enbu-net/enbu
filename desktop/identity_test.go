package desktop

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestGetIdentityDescribesThisDevice(t *testing.T) {
	t.Parallel()
	a := newTestApp(t)
	a.Storage = storagetest.NewMemory()
	s := NewService(a)
	s.repoPath = t.TempDir()
	if err := s.InitArtifact(s.repoPath, artifactSetupStorage); err != nil {
		t.Fatal(err)
	}
	info, err := s.GetIdentity()
	if err != nil || info.Recipient == "" || info.Fingerprint == "" {
		t.Fatalf("identity: %+v %v", info, err)
	}
}
