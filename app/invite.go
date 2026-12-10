package app

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"io"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// invitePrefix starts every invite code, so a pasted code is recognizable and
// a later format can take another prefix.
const invitePrefix = "enbu1-"

// maxInviteBytes bounds what a pasted code may inflate to: an enbu.toml is a
// few hundred bytes.
const maxInviteBytes = 64 * 1024

// InviteCode is the workspace's shared enbu.toml as one line a person can send
// by chat. Whoever opens it gets the same workspace, trust root and storage
// enbu.toml names; it holds no secret, so it can be sent to anyone and used
// again. Joining with it still needs an admin's approval, and the admin
// approves only after the joining device's fingerprint came back by a channel
// nobody can alter.
func (a *App) InviteCode() (code string, err error) {
	defer apperr.NormalizeInto(&err)
	cfg, err := a.loadProject()
	if err != nil {
		return "", err
	}
	if cfg.ControlGenesis == "" {
		return "", apperr.New(apperr.CodeNotInitialized, "the workspace is not founded yet", nil)
	}
	content, err := config.MarshalProject(cfg)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err := w.Write(content); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return invitePrefix + base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

// ParseInviteCode returns the enbu.toml an invite code carries. Spaces and
// line breaks a chat app added are ignored.
func ParseInviteCode(code string) (*config.ProjectConfig, error) {
	code = strings.Join(strings.Fields(code), "")
	invalid := apperr.New(apperr.CodeInviteInvalid, "not an enbu invite code", nil)
	encoded, ok := strings.CutPrefix(code, invitePrefix)
	if !ok {
		return nil, invalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, invalid
	}
	content, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(raw)), maxInviteBytes+1))
	if err != nil || len(content) > maxInviteBytes {
		return nil, invalid
	}
	cfg, err := config.ParseProject(string(content))
	if err != nil {
		return nil, invalid
	}
	// A root of another digest algorithm (an older version's) never verifies,
	// so it is not written over a working enbu.toml.
	if !cfg.HasWorkspaceID() || !storage.IsDigest(digest.Digest(cfg.ControlGenesis)) || cfg.Storage == "" {
		return nil, invalid
	}
	return cfg, nil
}

// AcceptInvite writes the enbu.toml of an invite code into the repository
// folder, so `InitializeRepository` can then ask to join. A folder that
// already belongs to the same workspace takes the invite's storage, which may
// have moved since; one of another workspace is refused.
// Trust is unchanged: the trust root this device pinned for the workspace
// still has to match, or InitializeRepository stops with trust_root_changed.
func (a *App) AcceptInvite(ctx context.Context, code string) (err error) {
	defer apperr.NormalizeInto(&err)
	invite, err := ParseInviteCode(code)
	if err != nil {
		return err
	}
	lock, err := a.lockProject(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	current, err := config.LoadProjectFrom(a.RepositoryDir)
	switch {
	case err == nil:
		if current.WorkspaceID != invite.WorkspaceID {
			return apperr.New(apperr.CodeInviteOtherWorkspace, "the folder belongs to another workspace", nil)
		}
		current.Storage = invite.Storage
		current.ControlGenesis = invite.ControlGenesis
		invite = current
	case apperr.Is(err, apperr.CodeConfigNotFound):
	default:
		return err
	}
	// An invite naming another trust root for a workspace this device already
	// trusts is refused before anything is written, so a forged invite cannot
	// leave the folder pointing at it. A device with no pin decides at
	// InitializeRepository, like any first join.
	pinned, err := a.trust().Pinned(invite.WorkspaceID)
	if err != nil {
		return wspError(err)
	}
	if pinned != (wsp.Root{}) && string(pinned.Genesis) != invite.ControlGenesis {
		return wspError(&wsp.TrustRootChangedError{
			Pinned:     pinned,
			Configured: wsp.Root{Workspace: invite.WorkspaceID, Genesis: digest.Digest(invite.ControlGenesis)},
		})
	}
	return config.SaveProjectTo(a.RepositoryDir, invite)
}
