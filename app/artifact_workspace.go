package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/storage"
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
	defer normalizeError(&err)
	var workspace, scope artifact.ID
	rand.Read(workspace[:])
	rand.Read(scope[:])
	id := hex.EncodeToString(workspace[:])
	store, err := a.openStorage(storageURL)
	if err != nil {
		return ArtifactLocation{}, err
	}
	dev, _, _, err := a.Identities.Create(ctx, id)
	if err != nil {
		return ArtifactLocation{}, identityError(err)
	}
	defer dev.Close()
	repo, err := repository.Initialize(ctx, store, workspace, scope, dev.Signer, dev.Identity.Recipient().String())
	if err != nil {
		return ArtifactLocation{}, err
	}
	return ArtifactLocation{Storage: storageURL, Workspace: id, Scope: hex.EncodeToString(scope[:]), Genesis: hex.EncodeToString(repo.Genesis[:])}, nil
}

type artifactPin struct {
	Management *controlAttempt
	Generation uint64
	Replica    []byte
	Bases      []artifact.Version

	Files    []byte            `json:"files,omitempty"`
	Control  artifact.Digest   `json:"control"`
	Accepted []artifact.Proof  `json:"accepted"`
	Recovery []artifact.Digest `json:"recovery"`
}

type artifactSession struct {
	*repository.Workspace
	repo          *repository.Repository
	scope         artifact.ID
	device        *identity.Device
	root          *os.Root
	clock         clock.Clock
	directory     string
	pin           artifactPin
	pending       []artifact.Digest
	queued        []string
	acknowledged  map[string]artifact.Digest
	localRecovery map[artifact.Digest]string
	checkout      string
	copies        map[string][]ArtifactFile
	files         []ArtifactFile
}

func (s *artifactSession) close() {
	_ = s.root.Close()
	_ = s.device.Close()
}

func (a *App) artifactSession(ctx context.Context, where ArtifactLocation) (*artifactSession, error) {
	return a.openArtifactSession(ctx, where, false)
}

func (a *App) openArtifactSession(ctx context.Context, where ArtifactLocation, preview bool) (*artifactSession, error) {
	return a.openArtifactSessionMode(ctx, where, preview, false)
}

func (a *App) openArtifactSessionMode(ctx context.Context, where ArtifactLocation, preview, freshMetadata bool) (*artifactSession, error) {
	s, err := a.localArtifactSession(ctx, where)
	if err != nil {
		return nil, err
	}
	if err := a.openArtifactMode(ctx, where, s, preview, freshMetadata); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (a *App) localArtifactSession(ctx context.Context, where ArtifactLocation) (*artifactSession, error) {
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
	repo := &repository.Repository{Genesis: genesis}
	dev, err := a.Identities.Load(ctx, where.Workspace)
	if err != nil {
		_ = root.Close()
		if errors.Is(err, identity.ErrUninitialized) {
			return nil, apperr.Wrap(apperr.CodeEnrollmentRequired, "", err, nil)
		}
		return nil, identityError(err)
	}
	s := &artifactSession{repo: repo, scope: scope, root: root, clock: a.clock(), device: dev, directory: key}
	s.pin, err = s.readPin(ctx)
	if err == nil {
		err = s.loadFiles(a.folder())
	}
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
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

func (a *App) openArtifact(ctx context.Context, l ArtifactLocation, s *artifactSession, preview bool) error {
	return a.openArtifactMode(ctx, l, s, preview, false)
}

func (a *App) openArtifactMode(ctx context.Context, l ArtifactLocation, s *artifactSession, preview, freshMetadata bool) error {
	store, err := a.openStorage(l.Storage)
	if err != nil {
		return err
	}
	if preview && !freshMetadata && !storage.ArtifactGraph(store) {
		store = artifactCache(store, s.directory)
	} else {
		store = withManagementCache(store, s.directory)
	}
	s.repo.Store = store
	controls, err := s.repo.OpenControls(ctx, s.pin.Control)
	if err != nil {
		return err
	}
	if id := controls.Head.Workspace(); hex.EncodeToString(id[:]) != l.Workspace {
		return artifact.ErrAuthority
	}
	var waiting []artifact.Digest
	s.Workspace, s.pending, waiting, err = openArtifactFor(ctx, s.repo, controls, s.device, s.scope, &s.pin, s.directory, repository.LoadOptions{Preview: preview})
	s.pending = append(s.pending, waiting...)
	if err != nil {
		return err
	}
	if !preview {
		if err := s.rebindFiles(ctx); err != nil {
			return err
		}
	}
	return s.inspectOutbox(ctx, preview)
}

// openArtifactFor returns the Commits of the current epoch that are still
// pending, and apart from them the old-epoch Commits outside the cut that
// could not be kept for recovery yet.
func openArtifactFor(ctx context.Context, repo *repository.Repository, controls *repository.Controls, dev *identity.Device, scope artifact.ID, pin *artifactPin, dir string, opts repository.LoadOptions) (*repository.Workspace, []artifact.Digest, []artifact.Digest, error) {
	id, err := repository.DeviceAddress(dev.Signer.Public())
	if err != nil {
		return nil, nil, nil, err
	}
	if controls.Head.NeedsEnrollment(scope, id) {
		return nil, nil, nil, apperr.Wrap(apperr.CodeEnrollmentRequired, "", artifact.ErrInvalid, nil)
	}
	epoch, err := repo.OpenEpoch(ctx, controls, scope, id, dev.Identity)
	if err != nil {
		return nil, nil, nil, err
	}
	opts.Verified = pin.Accepted
	opts.LoadBase = func(v artifact.Version) (*repository.Base, error) { return pin.readBase(dir, dev, v) }
	if pin.Control == controls.Head.ID() && len(pin.Replica) > 0 {
		opts.Replica = pin.openReplica(dev)
		defer clear(opts.Replica)
	}
	view, pending, err := repo.Load(ctx, controls, epoch, opts)
	if err != nil {
		return nil, nil, nil, err
	}
	archive := local.New(filepath.Join(dir, "recovery"))
	preserve := func(d artifact.Digest) error {
		if opts.Preview {
			return view.InspectRecovery(ctx, id, dev.Identity, d)
		}
		return view.PreserveRecovery(ctx, archive, id, dev.Identity, d)
	}
	waiting, err := pin.advance(view, preserve)
	if err != nil {
		return nil, nil, nil, err
	}
	return view, pending, waiting, nil
}

const artifactPinName = "pin.cbor"
const artifactOutboxDir = "outbox"

type ArtifactQuery struct {
	Management   string               `json:"management,omitempty"`
	Files        []ArtifactFile       `json:"files"`
	MetadataOnly bool                 `json:"metadataOnly"`
	Control      string               `json:"control"`
	Outbox       []string             `json:"outbox"`
	Recovery     []string             `json:"recovery"`
	Keys         string               `json:"keys"`
	Artifacts    []ArtifactSummary    `json:"artifacts"`
	Pending      []artifact.Digest    `json:"pending"`
	History      ArtifactHistoryUsage `json:"history"`
	management   *ArtifactManagement
}

// ArtifactHistoryUsage is how many accepted file updates the next key change
// has to carry, against the most it can. Writes stop a little below Limit so
// that an admin can still add or remove a device.
type ArtifactHistoryUsage struct {
	Updates int  `json:"updates"`
	Limit   int  `json:"limit"`
	Warning bool `json:"warning"`
}

func historyUsage(updates int) ArtifactHistoryUsage {
	limit := repository.MaxReceipts
	return ArtifactHistoryUsage{Updates: updates, Limit: limit, Warning: updates*100 >= limit*repository.ReceiptWarning}
}

func (a *App) ArtifactQuery(ctx context.Context, where ArtifactLocation) (result ArtifactQuery, err error) {
	defer normalizeError(&err)
	s, err := a.openArtifactSession(ctx, where, true)
	if err != nil {
		return ArtifactQuery{}, err
	}
	defer s.close()
	outbox := s.queued
	keys := s.KeysID()
	recovery := make([]string, 0, len(s.pin.Recovery))
	for _, d := range s.pin.Recovery {
		recovery = append(recovery, hex.EncodeToString(d[:]))
	}
	control := s.ControlID()
	if err := a.describeFiles(s); err != nil {
		return ArtifactQuery{}, err
	}
	result = ArtifactQuery{
		Files: s.files, MetadataOnly: true, Control: hex.EncodeToString(control[:]),
		Outbox: outbox, Recovery: recovery, Keys: hex.EncodeToString(keys[:]),
		Artifacts: artifactSummaries(s.Query()), Pending: slices.Clone(s.pending),
		History:    historyUsage(s.Receipts()),
		management: artifactManagementStatus(s.pin.Management, where.Selection(), []artifact.Digest{control}),
	}
	if result.management != nil {
		result.Management = result.management.Control
	}
	return result, nil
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

func artifactSummaries(values []repository.ArtifactState) []ArtifactSummary {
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
