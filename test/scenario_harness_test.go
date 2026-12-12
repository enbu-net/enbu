//go:build scenario

package test

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/cli"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/google/go-containerregistry/pkg/registry"
)

// The task starts a Docker registry. ENBU_SCENARIO_REGISTRY=local runs the
// same scenarios against a loopback Distribution server without Docker.
func scenarioStorage(t *testing.T) string {
	t.Helper()
	host := "localhost:5000"
	if os.Getenv("ENBU_SCENARIO_REGISTRY") == "local" {
		s := httptest.NewServer(registry.New())
		t.Cleanup(s.Close)
		host = s.Listener.Addr().String()
	}
	var id [16]byte
	rand.Read(id[:])
	return "oci://" + host + "/scenario/" + hex.EncodeToString(id[:]) + "?plain_http=true"
}

type actor struct {
	t *testing.T
	a *app.App
}

func newActor(t *testing.T) *actor {
	t.Helper()
	return &actor{t: t, a: &app.App{DataDir: t.TempDir(), RepositoryDir: t.TempDir(), Identities: &apptest.Identities{}}}
}

func startWorkspace(t *testing.T) *actor {
	t.Helper()
	user := newActor(t)
	user.run("init", scenarioStorage(t))
	return user
}

func (u *actor) invoke(args ...string) ([]byte, error) {
	var out, stderr bytes.Buffer
	cmd := cli.New("scenario", u.a, cli.Process{Dir: u.a.RepositoryDir})
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	cmd.SetIn(bytes.NewReader(nil))
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(u.t.Context())
	return out.Bytes(), err
}

func (u *actor) run(args ...string) []byte {
	u.t.Helper()
	out, err := u.invoke(args...)
	if err != nil {
		u.t.Fatalf("%v: %v", args, err)
	}
	return out
}

func (u *actor) refuse(args ...string) {
	u.t.Helper()
	if b, err := u.invoke(args...); err == nil || len(b) != 0 {
		u.t.Fatalf("%v: expected refusal with no data, got %d bytes, %v", args, len(b), err)
	}
}

func (u *actor) file(name string) string {
	return filepath.Join(u.a.RepositoryDir, filepath.FromSlash(name))
}

func (u *actor) write(name string, data []byte) {
	u.t.Helper()
	p := u.file(name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		u.t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0600); err != nil {
		u.t.Fatal(err)
	}
}

func (u *actor) read(name string) []byte {
	u.t.Helper()
	data, err := os.ReadFile(u.file(name))
	if err != nil {
		u.t.Fatal(err)
	}
	return data
}

func (u *actor) missing(name string) {
	u.t.Helper()
	if _, err := os.Lstat(u.file(name)); !errors.Is(err, os.ErrNotExist) {
		u.t.Fatalf("%s exists, %v", name, err)
	}
}

func (u *actor) check(name string, want []byte) {
	u.t.Helper()
	if got := u.read(name); !bytes.Equal(got, want) {
		u.t.Fatalf("%s: unexpected content (%d bytes)", name, len(got))
	}
}

func (u *actor) request(admin *actor) string {
	u.t.Helper()
	u.write(config.FileName, admin.read(config.FileName))
	doc := u.run("member", "request")
	var join app.ArtifactEnrollment
	if err := json.Unmarshal(doc, &join); err != nil || join.Device == "" || len(join.Request) == 0 {
		u.t.Fatal("invalid enrollment", err)
	}
	request := admin.file("request.json")
	admin.write("request.json", doc)
	u.refuse("pull", "--yes")
	admin.run("member", "approve", request, join.Device)
	return join.Device
}

func (u *actor) publish(name string, data []byte) {
	u.t.Helper()
	u.write(name, data)
	u.run("add", name, "--merge-mode", "dotenv")
	u.run("push")
}

func (u *actor) status() app.ArtifactQuery {
	u.t.Helper()
	var result struct{ Data app.ArtifactQuery }
	if err := json.Unmarshal(u.run("status"), &result); err != nil {
		u.t.Fatal(err)
	}
	return result.Data
}

func (u *actor) onlyArtifact() app.ArtifactSummary {
	u.t.Helper()
	rows := u.status().Artifacts
	if len(rows) != 1 {
		u.t.Fatalf("got %d artifacts", len(rows))
	}
	return rows[0]
}

func (u *actor) version() (string, string) {
	u.t.Helper()
	row := u.onlyArtifact()
	if len(row.Candidates) != 1 {
		u.t.Fatalf("got %d candidates", len(row.Candidates))
	}
	return row.ID, row.Candidates[0].Commit
}
