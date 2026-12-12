package cli

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
)

func TestTeamRunChild(t *testing.T) {
	t.Parallel()
	if os.Getenv("ENBU_TEAM_RUN_CHILD") != "1" {
		return
	}
	var signal [1]byte
	if _, err := io.ReadFull(os.Stdin, signal[:]); err != nil {
		os.Exit(2)
	}
	a, b := os.Getenv("TEAM_A"), os.Getenv("TEAM_B")
	fmt.Printf("SNAPSHOT=%x\nA=%s\n", sha512.Sum384([]byte(a+"\x00"+b)), a)
	_, _ = fmt.Fprintf(os.Stderr, "B=%s\n", b)
	os.Exit(0)
}

type teamRunGate struct {
	once    sync.Once
	entered chan struct{}
	release chan struct{}
	read    bool
}

func (g *teamRunGate) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if g.read {
		return 0, io.EOF
	}
	g.once.Do(func() { close(g.entered) })
	<-g.release
	g.read = true
	p[0] = 1
	return 1, nil
}

func TestRunSnapshotDuringTeamChanges(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"edit", "remove"} {
		for _, unmasked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/unmasked-%t", change, unmasked), func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()
				before := map[string]string{"TEAM_A": "old-private-canary-a", "TEAM_B": "old-private-canary-b"}
				admin := seededRunApp(t, before)
				peer, device := runPeer(t, admin)
				gate := &teamRunGate{entered: make(chan struct{}), release: make(chan struct{})}
				var release sync.Once
				defer release.Do(func() { close(gate.release) })
				cmd := newRunCommand(peer, Process{Environ: testEnv("ENBU_TEAM_RUN_CHILD=1")})
				cmd.SetContext(ctx)
				cmd.SetIn(gate)
				var stdout, stderr bytes.Buffer
				cmd.SetOut(&stdout)
				cmd.SetErr(&stderr)
				args := []string{"--allow", "TEAM_A", "--allow", "TEAM_B"}
				if unmasked {
					args = append(args, "--no-masking")
				}
				cmd.SetArgs(append(args, "--", os.Args[0], "-test.run=^TestTeamRunChild$"))
				done := make(chan error, 1)
				go func() { done <- cmd.Execute() }()
				watchdog, stop := context.WithTimeout(ctx, 10*time.Second)
				defer stop()
				select {
				case <-gate.entered:
					// exec starts stdin copying only after freezing child.Env.
				case err := <-done:
					t.Fatalf("run stopped before child input: %v", err)
				case <-watchdog.Done():
					t.Fatal("child launch did not reach stdin")
				}
				if _, _, err := run(t, admin, "", "pull", "--yes"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(admin.RepositoryDir, ".env"), []byte("TEAM_A=new-private-canary-a\nTEAM_B=new-private-canary-b\n"), 0600); err != nil {
					t.Fatal(err)
				}
				if _, _, err := run(t, admin, "", "push"); err != nil {
					t.Fatal(err)
				}
				if change == "remove" {
					if _, _, err := run(t, admin, "", "member", "remove", device); err != nil {
						t.Fatal(err)
					}
				}
				release.Do(func() { close(gate.release) })
				select {
				case err := <-done:
					if err != nil {
						t.Fatal(err)
					}
				case <-watchdog.Done():
					t.Fatal("child did not finish")
				}
				// Revocation cannot retract plaintext already obtained. Require
				// the original complete snapshot, never mixed old/new values.
				digestLine := fmt.Sprintf("SNAPSHOT=%x\n", sha512.Sum384([]byte(before["TEAM_A"]+"\x00"+before["TEAM_B"])))
				wantA, wantB := "<concealed by enbu>", "<concealed by enbu>"
				if unmasked {
					wantA, wantB = before["TEAM_A"], before["TEAM_B"]
				}
				if stdout.String() != digestLine+"A="+wantA+"\n" || stderr.String() != "B="+wantB+"\n" {
					t.Fatal("child snapshot or stdout/stderr masking differed from the expected state")
				}
				if change == "remove" {
					denied := newRunCommand(peer, Process{Environ: testEnv("ENBU_TEAM_RUN_CHILD=1")})
					denied.SetContext(ctx)
					var output bytes.Buffer
					denied.SetOut(&output)
					denied.SetErr(&output)
					denied.SetArgs([]string{"--", os.Args[0], "-test.run=^TestTeamRunChild$"})
					// The current key has no wrap for this device.
					if err := denied.Execute(); !errors.Is(err, artifact.ErrInvalid) {
						t.Fatalf("expected the new key to reject the removed member, got %v", err)
					}
					if strings.Contains(output.String(), "SNAPSHOT=") {
						t.Fatal("denied export launched a child")
					}
				}
			})
		}
	}
}

func runPeer(t *testing.T, admin *app.App) (*app.App, string) {
	t.Helper()
	peer := &app.App{Storage: admin.Storage, DataDir: t.TempDir(), RepositoryDir: t.TempDir(), Identities: &apptest.Identities{}}
	descriptor, err := os.ReadFile(filepath.Join(admin.RepositoryDir, artifactDescriptor))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(peer.RepositoryDir, artifactDescriptor), descriptor, 0600); err != nil {
		t.Fatal(err)
	}
	loc, err := peer.ArtifactLocation()
	if err != nil {
		t.Fatal(err)
	}
	request, err := peer.ArtifactRequestDocument(t.Context(), loc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.AdmitArtifactRequest(t.Context(), loc, request.Request, request.Device); err != nil {
		t.Fatal(err)
	}
	return peer, request.Device
}
