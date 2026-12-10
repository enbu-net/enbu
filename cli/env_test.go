package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestEnvironmentSecretsAreIsolated(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := &app.App{DataDir: t.TempDir(),
		TokenProvider: apptest.Token("token", "alice"),
		RepoDetector:  apptest.Repo("owner", "repo"),
		Identities:    &apptest.Identities{},
		RepositoryDir: dir,
	}
	bootstrapCLIApp(t, a, storagetest.NewMemory())
	for _, env := range []string{"dev", "prod"} {
		if err := a.CreateEnvironment(context.Background(), env); err != nil {
			t.Fatal(err)
		}
	}

	for env, value := range map[string]string{"dev": "dev-secret", "prod": "prod-secret"} {
		if err := a.AddVariable(context.Background(), app.Env(env), "", "API_KEY", value); err != nil {
			t.Fatal(err)
		}
	}

	devOut, _, err := run(t, a, "", "pull", "--env", "dev", "--stdout")
	if err != nil {
		t.Fatalf("pull dev: %v", err)
	}
	if !strings.Contains(devOut, "dev-secret") || strings.Contains(devOut, "prod-secret") {
		t.Fatalf("unexpected dev output: %s", devOut)
	}

	prodOut, _, err := run(t, a, "", "pull", "--env", "prod", "--stdout")
	if err != nil {
		t.Fatalf("pull prod: %v", err)
	}
	if !strings.Contains(prodOut, "prod-secret") || strings.Contains(prodOut, "dev-secret") {
		t.Fatalf("unexpected prod output: %s", prodOut)
	}

	fileCmd := NewWithApp("test", a)
	fileCmd.SetArgs([]string{"pull", "--env", "dev", "--yes"})
	if err := fileCmd.Execute(); err != nil {
		t.Fatalf("pull dev file: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".env.dev"))
	if err != nil {
		t.Fatalf("read .env.dev: %v", err)
	}
	if !strings.Contains(string(data), "dev-secret") || strings.Contains(string(data), "prod-secret") {
		t.Fatalf("unexpected .env.dev content: %s", data)
	}
}
