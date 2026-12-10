package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/storage/local"
)

// ArtifactLocation is the repository descriptor shared with an enrolled device.
type ArtifactLocation struct {
	Storage   string `json:"storage"`
	Workspace string `json:"workspace"`
	Scope     string `json:"scope"`
	Genesis   string `json:"genesis"`
}

func (a *App) ArtifactInit(ctx context.Context, storageURL string) (result ArtifactLocation, err error) {
	defer apperr.NormalizeInto(&err)
	var workspace, scope artifact.ID
	rand.Read(workspace[:])
	rand.Read(scope[:])
	id := hex.EncodeToString(workspace[:])
	store, err := a.openStorage(&config.ProjectConfig{Storage: storageURL})
	if err != nil {
		return ArtifactLocation{}, err
	}
	dev, _, _, err := a.Identities.Create(ctx, id)
	if err != nil {
		return ArtifactLocation{}, err
	}
	defer dev.Close()
	repo, err := artifact.Initialize(ctx, store, workspace, scope, dev.Signer, dev.Identity.Recipient().String())
	if err != nil {
		return ArtifactLocation{}, err
	}
	return ArtifactLocation{Storage: storageURL, Workspace: id, Scope: hex.EncodeToString(scope[:]), Genesis: hex.EncodeToString(repo.Genesis[:])}, nil
}

type artifactPin struct {
	Control  artifact.Digest   `json:"control"`
	Accepted []artifact.Digest `json:"accepted"`
	Recovery []artifact.Digest `json:"recovery"`
}

type artifactSession struct {
	*artifact.Workspace
	device    *identity.Device
	root      *os.Root
	lock      *fsutil.Lock
	directory string
	pin       artifactPin
	pending   []artifact.Digest
}

func (s *artifactSession) close() {
	_ = s.lock.Close()
	_ = s.root.Close()
	_ = s.device.Close()
}

func (a *App) artifactSession(ctx context.Context, where ArtifactLocation) (*artifactSession, error) {
	scope, genesis, err := where.addresses()
	if err != nil {
		return nil, err
	}
	key := filepath.Join(a.dataDir(), "artifacts", where.Workspace, where.Genesis, where.Scope)
	if err := os.MkdirAll(key, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(key)
	if err != nil {
		return nil, err
	}
	lock, err := fsutil.LockFileContext(ctx, a.clock(), root, "operation.lock")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	view, pin, pending, dev, err := a.openArtifact(ctx, where, scope, genesis, root)
	if err != nil {
		_ = lock.Close()
		_ = root.Close()
		return nil, err
	}
	return &artifactSession{Workspace: view, root: root, lock: lock, device: dev, directory: key, pin: pin, pending: pending}, nil
}

func (l ArtifactLocation) addresses() (artifact.ID, artifact.Digest, error) {
	var workspace, scope artifact.ID
	var genesis artifact.Digest
	for _, p := range []struct {
		text string
		dst  []byte
	}{{l.Workspace, workspace[:]}, {l.Scope, scope[:]}, {l.Genesis, genesis[:]}} {
		if len(p.text) != 2*len(p.dst) {
			return scope, genesis, artifact.ErrInvalid
		}
		if _, err := hex.Decode(p.dst, []byte(p.text)); err != nil || hex.EncodeToString(p.dst) != p.text {
			return scope, genesis, artifact.ErrInvalid
		}
	}
	return scope, genesis, nil
}

func (a *App) openArtifact(ctx context.Context, l ArtifactLocation, scope artifact.ID, genesis artifact.Digest, root *os.Root) (*artifact.Workspace, artifactPin, []artifact.Digest, *identity.Device, error) {
	pin, err := loadArtifactPin(root)
	if err != nil {
		return nil, pin, nil, nil, err
	}
	store, err := a.openStorage(&config.ProjectConfig{Storage: l.Storage})
	if err != nil {
		return nil, pin, nil, nil, err
	}
	repo := artifact.Repository{Store: store, Genesis: genesis}
	controls, err := repo.OpenControls(ctx, pin.Control)
	if err != nil {
		return nil, pin, nil, nil, err
	}
	if id := controls.Head.Workspace(); hex.EncodeToString(id[:]) != l.Workspace {
		return nil, pin, nil, nil, artifact.ErrAuthority
	}
	dev, err := a.Identities.Load(ctx, l.Workspace)
	if err != nil {
		return nil, pin, nil, nil, err
	}
	view, pending, err := openArtifactFor(ctx, &repo, controls, dev, scope, &pin, root.Name())
	if err != nil {
		_ = dev.Close()
		return nil, pin, nil, nil, err
	}
	return view, pin, pending, dev, nil
}

func openArtifactFor(ctx context.Context, repo *artifact.Repository, controls *artifact.Controls, dev *identity.Device, scope artifact.ID, pin *artifactPin, dir string) (*artifact.Workspace, []artifact.Digest, error) {
	id, err := artifact.DeviceAddress(dev.Signer.Public())
	if err != nil {
		return nil, nil, err
	}
	epoch, err := repo.OpenEpoch(ctx, controls, scope, id, dev.Identity)
	if err != nil {
		return nil, nil, err
	}
	view, pending, err := repo.OpenWorkspacePinned(ctx, controls, epoch, pin.Accepted)
	if err != nil {
		return nil, nil, err
	}
	accepted := view.Accepted()
	known := make(map[artifact.Digest]bool, len(accepted))
	for _, d := range accepted {
		known[d] = true
	}
	for _, d := range pin.Accepted {
		if known[d] {
			continue
		}
		if pin.Control == view.ControlID() {
			return nil, nil, artifact.ErrDependency
		}
		if err := view.PreserveRecovery(ctx, local.New(filepath.Join(dir, "recovery")), id, dev.Identity, d); err != nil {
			return nil, nil, err
		}
		if !slices.Contains(pin.Recovery, d) {
			pin.Recovery = append(pin.Recovery, d)
		}
	}
	pin.Control = view.ControlID()
	pin.Accepted = accepted
	return view, pending, nil
}

const artifactPinName = "pin.json"
const artifactOutboxDir = "outbox"

func loadArtifactPin(root *os.Root) (artifactPin, error) {
	var p artifactPin
	f, err := root.Open(artifactPinName)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	defer f.Close()
	const limit = 16 << 20
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return p, err
	}
	if len(b) > limit {
		return p, artifact.ErrInvalid
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return artifactPin{}, err
	}
	return p, nil
}

func (s *artifactSession) savePin() error {
	b, err := json.Marshal(&s.pin)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(s.directory, artifactPinName), b, 0o600)
}

type ArtifactQuery struct {
	Control   string            `json:"control"`
	Outbox    []string          `json:"outbox"`
	Recovery  []string          `json:"recovery"`
	Keys      string            `json:"keys"`
	Artifacts []ArtifactSummary `json:"artifacts"`
	Pending   []artifact.Digest `json:"pending"`
}

func (a *App) ArtifactQuery(ctx context.Context, where ArtifactLocation) (result ArtifactQuery, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.artifactSession(ctx, where)
	if err != nil {
		return ArtifactQuery{}, err
	}
	defer s.close()
	if err := s.savePin(); err != nil {
		return ArtifactQuery{}, err
	}
	outbox, err := s.outboxItems()
	if err != nil {
		return ArtifactQuery{}, err
	}
	keys := s.KeysID()
	recovery := make([]string, 0, len(s.pin.Recovery))
	for _, d := range s.pin.Recovery {
		recovery = append(recovery, hex.EncodeToString(d[:]))
	}
	control := s.ControlID()
	return ArtifactQuery{Control: hex.EncodeToString(control[:]), Outbox: outbox, Recovery: recovery, Keys: hex.EncodeToString(keys[:]), Artifacts: artifactSummaries(s.Query()), Pending: slices.Clone(s.pending)}, nil
}

func (s *artifactSession) spool(name string) string {
	return filepath.Join(s.directory, artifactOutboxDir, name)
}

type ArtifactSummary struct {
	ID         string                     `json:"id"`
	Candidates []ArtifactCandidateSummary `json:"candidates"`
}

type ArtifactCandidateSummary struct {
	Commit   string             `json:"commit"`
	Metadata *artifact.Metadata `json:"metadata"`
	Size     uint64             `json:"size"`
}

func artifactSummaries(values []artifact.ArtifactState) []ArtifactSummary {
	summaries := make([]ArtifactSummary, 0, len(values))
	for i := range values {
		v := &values[i]
		row := ArtifactSummary{ID: hex.EncodeToString(v.ID[:]), Candidates: make([]ArtifactCandidateSummary, 0, len(v.Candidates))}
		for i := range v.Candidates {
			c := &v.Candidates[i]
			out := ArtifactCandidateSummary{Commit: hex.EncodeToString(c.Version.Commit[:])}
			if c.Value != nil {
				out.Metadata = &c.Value.Metadata
				out.Size = c.Value.Material.Identity().Size
			}
			row.Candidates = append(row.Candidates, out)
		}
		summaries = append(summaries, row)
	}
	return summaries
}

func (s *artifactSession) outboxItems() ([]string, error) {
	names := make([]string, 0)
	dir, err := s.root.Open(artifactOutboxDir)
	if errors.Is(err, os.ErrNotExist) {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	for {
		entries, err := dir.ReadDir(128)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() || len(name) != 32 {
				continue
			}
			if _, err := hex.DecodeString(name); err != nil {
				continue
			}
			if _, err := s.root.Stat(filepath.Join(artifactOutboxDir, name, artifactOutboxMarker)); err == nil {
				names = append(names, name)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
	}
	slices.Sort(names)
	return names, nil
}
