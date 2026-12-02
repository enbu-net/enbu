package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"uuid"

	"github.com/BurntSushi/toml"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

const currentVersion = "v1alpha3"

// FileName is the name of the shared workspace file.
const FileName = "enbu.toml"

// ProjectLockDir is reserved for the checkout lock beside enbu.toml.
const ProjectLockDir = ".enbu-lock"

// ProjectConfig is enbu.toml: which workspace, its trust root, and where its
// storage is. That is all a new device needs, so an invite code carries it.
// The environments are not in it: each environment names itself inside its
// own encrypted revisions, and a session fills Environments from storage.
type ProjectConfig struct {
	WorkspaceID string `toml:"workspace_id"`
	// ControlGenesis is the trusted digest of the workspace's first signed
	// Control. It is the bootstrap anchor shared through the invite code.
	ControlGenesis string `toml:"control_genesis,omitempty"`
	// Storage is the storage URL. Options a backend needs go in its query
	// (s3://bucket/prefix?region=…&endpoint=…&path_style=true,
	// oci://host/repo?plain_http=true), so the whole location is one value.
	Storage string `toml:"storage,omitempty"`
	Version string `toml:"version"`
	// Environments are the environments storage holds, once a session has
	// read them; never written to enbu.toml.
	Environments map[string]EnvironmentConfig `toml:"-"`
	// Current is the environment this user switched to, from the local state.
	// It is personal, so it is never written to enbu.toml.
	Current string `toml:"-"`
}

// HasWorkspaceID reports whether WorkspaceID is a UUID, the form every
// workspace ID takes.
func (c *ProjectConfig) HasWorkspaceID() bool {
	_, err := uuid.Parse(c.WorkspaceID)
	return err == nil
}

type EnvironmentConfig struct {
	// Output is the file a pull writes, derived from the name.
	Output string
	// Incarnation names this environment's lineage in storage: its resource is
	// secrets/{Incarnation}. Creating an environment draws a new one, so
	// re-creating a deleted name never mixes with the old revisions, and
	// renaming keeps the lineage.
	Incarnation string
}

func LoadProject() (*ProjectConfig, error) {
	return LoadProjectFrom("")
}

func LoadProjectFrom(dir string) (*ProjectConfig, error) {
	path, err := findProjectConfigFrom(dir)
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeConfigNotFound, "enbu.toml not found", err, nil)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading enbu.toml: %w", err)
	}
	return ParseProject(string(data))
}

func ParseProject(content string) (*ProjectConfig, error) {
	var cfg ProjectConfig
	if _, err := toml.Decode(content, &cfg); err != nil {
		return nil, fmt.Errorf("parsing enbu.toml: %w", err)
	}
	if cfg.Version != currentVersion {
		return nil, fmt.Errorf("enbu.toml: unsupported version %q (run 'enbu init' to recreate)", cfg.Version)
	}
	return &cfg, nil
}

// DecodeProject reads enbu.toml content without checking its version, so the
// values it protects can be compared even in a file enbu would refuse to use.
func DecodeProject(content string) (*ProjectConfig, error) {
	var cfg ProjectConfig
	if _, err := toml.Decode(content, &cfg); err != nil {
		return nil, fmt.Errorf("parsing enbu.toml: %w", err)
	}
	return &cfg, nil
}

// SaveProjectTo honors an explicit destination. Only an implicit destination
// searches ancestors, so a fresh explicit workspace cannot overwrite a parent.
func SaveProjectTo(dir string, cfg *ProjectConfig) error {
	path := filepath.Join(baseDir(dir), FileName)
	if dir == "" {
		if found, err := findProjectConfigFrom(""); err == nil {
			path = found
		}
	}

	content, err := MarshalProject(cfg)
	if err != nil {
		return fmt.Errorf("encoding enbu.toml: %w", err)
	}
	return WriteProjectFile(path, content)
}

// WriteProjectFile atomically replaces a project file while preserving its
// permissions and ownership. The caller holds the project transaction lock.
func WriteProjectFile(path string, content []byte) error {
	// A failed write must leave the shared workspace definition intact. Keep
	// existing regular-file permissions; new configurations remain private.
	mode := os.FileMode(0o600)
	previous, statErr := os.Lstat(path)
	if statErr == nil {
		if previous.Mode().IsRegular() {
			mode = previous.Mode().Perm()
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	return fsutil.WriteFileAtomicWith(path, content, mode, fsutil.AtomicOptions{
		Prepare: func(tmp *os.File) error { return preserveProjectOwner(tmp, previous) },
	})
}

// MarshalProject emits the compact, canonical enbu.toml layout.
func MarshalProject(cfg *ProjectConfig) ([]byte, error) {
	var buf bytes.Buffer
	header := struct {
		Version        string `toml:"version"`
		WorkspaceID    string `toml:"workspace_id,omitempty"`
		ControlGenesis string `toml:"control_genesis,omitempty"`
		Storage        string `toml:"storage,omitempty"`
	}{Version: cfg.Version, WorkspaceID: cfg.WorkspaceID, ControlGenesis: cfg.ControlGenesis, Storage: cfg.Storage}
	if err := toml.NewEncoder(&buf).Encode(header); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// NewProject creates the enbu.toml of a new workspace.
func NewProject() *ProjectConfig {
	return NewProjectWithIDs(func() string { return uuid.NewV4().String() })
}

// NewProjectWithIDs creates a project using an instance-owned identifier source.
func NewProjectWithIDs(newID func() string) *ProjectConfig {
	return &ProjectConfig{Version: currentVersion, WorkspaceID: newID()}
}

func ProjectConfigPathFrom(dir string) (string, error) {
	return findProjectConfigFrom(dir)
}

func findProjectConfigFrom(dir string) (string, error) {
	if dir != "" {
		path := filepath.Join(dir, FileName)
		_, err := os.Stat(path)
		return path, err
	}
	dir = baseDir("")

	for {
		path := filepath.Join(dir, FileName)
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return "", errors.New("enbu.toml not found (run 'enbu init' first)")
}

func baseDir(dir string) string {
	if dir != "" {
		return dir
	}
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}
