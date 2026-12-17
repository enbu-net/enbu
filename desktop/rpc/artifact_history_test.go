package rpc

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func historyRequest(c *client, id int, method string, args ...any) json.RawMessage {
	c.t.Helper()
	c.request(id, method, args...)
	reply := c.receive()
	if reply.Error != nil {
		c.t.Fatalf("%s: %+v", method, reply.Error)
	}
	return reply.Result
}

func TestEditorRPCArtifactHistoryContainsNoValues(t *testing.T) {
	t.Parallel()
	c := startServer(t)
	c.app.Storage = storagetest.NewMemory()
	dir := t.TempDir()
	historyRequest(c, 1, "SelectRepository", dir)
	historyRequest(c, 2, "InitArtifact", dir, "s3://synthetic-rpc-history")
	loc, err := app.ReadArtifactLocation(filepath.Join(dir, app.ArtifactDescriptor))
	if err != nil {
		t.Fatal(err)
	}
	sel, path := loc.Selection(), filepath.Join(dir, ".env")
	const before, after = "TOKEN=synthetic-original\n", "TOKEN=synthetic-new\n"
	if err := os.WriteFile(path, []byte(before), 0600); err != nil {
		t.Fatal(err)
	}
	historyRequest(c, 3, "TrackArtifact", dir, sel, ".env")
	historyRequest(c, 4, "PushArtifacts", dir, sel)
	if err := os.WriteFile(path, []byte(after), 0600); err != nil {
		t.Fatal(err)
	}
	historyRequest(c, 5, "PushArtifacts", dir, sel)
	var screen app.ArtifactScreen
	if err := json.Unmarshal(historyRequest(c, 6, "GetArtifacts", dir, sel), &screen); err != nil || len(screen.Files) != 1 {
		t.Fatal(screen, err)
	}
	id := screen.Files[0].ID
	payload := historyRequest(c, 7, "GetArtifactHistory", dir, sel, id)
	if bytes.Contains(payload, []byte("synthetic-original")) || bytes.Contains(payload, []byte("synthetic-new")) {
		t.Fatal("RPC returned file contents")
	}
	var history app.ArtifactHistoryList
	if err := json.Unmarshal(payload, &history); err != nil || len(history.Versions) != 2 {
		t.Fatal(history, err)
	}
	rows := history.Versions
	if history.ID != id || rows[0].Name != ".env" || !rows[0].Current || rows[1].Current || rows[0].Commit == rows[1].Commit {
		t.Fatal(history)
	}
	historyRequest(c, 8, "RemoveArtifact", dir, sel, id, ".env", screen.Files[0].Base)
	payload = historyRequest(c, 9, "GetArtifactHistory", dir, sel, id)
	if err := json.Unmarshal(payload, &history); err != nil || len(history.Versions) != 3 || !history.Versions[0].Deleted {
		t.Fatal(history, err)
	}
	c.request(10, "GetArtifactHistory", dir, "wrong-selection", id)
	if r := c.receive(); r.Error == nil || r.Error.Data == nil || r.Error.Data.Code != apperr.CodeConflict {
		t.Fatal(r)
	}
}
