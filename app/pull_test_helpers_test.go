package app

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/dotenv"
)

func writeOutput(t *testing.T, a *App, content string) string {
	t.Helper()
	path := filepath.Join(a.RepositoryDir, ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPullWritesAndReadsJapaneseSecretName(t *testing.T) {
	alice := newAlice(t)
	if err := alice.AddSecret(bg, "default", "こんにちは", "Hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.PullSecretsToFileWith(bg, "default", false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(alice.RepositoryDir, ".env"))
	if err != nil || !strings.Contains(string(got), "こんにちは=\"Hello\"") {
		t.Fatalf("written file = %q, %v", got, err)
	}
	if _, err := alice.PullSecretsToFileWith(bg, "default", false); err != nil {
		t.Fatalf("pulling again: %v", err)
	}
}

// asEnvContent is what an environment holding vars as its variables stores:
// the .env file with them (written in sorted order), beside the meta keys. A
// .env file m already holds keeps its variables, under the bare ones.
func asEnvContent(m map[string]string) map[string]string { return asEnvContentFor(".env", m) }

// asEnvContentFor is asEnvContent for the environment whose .env file is path.
func asEnvContentFor(path string, m map[string]string) map[string]string {
	out := map[string]string{}
	vars, err := variablesOf(m, path)
	if err != nil {
		panic(err)
	}
	for k, v := range m {
		if isMetaKey(k) {
			out[k] = v
		} else {
			vars[k] = v
		}
	}
	if len(vars) > 0 {
		data, err := dotenv.Format(vars)
		if err != nil {
			panic(err)
		}
		out[fileKey(path)] = base64.StdEncoding.EncodeToString(data)
	}
	return out
}

// dotenvKey is the key of the default environment's .env file.
var dotenvKey = fileKey(".env")
