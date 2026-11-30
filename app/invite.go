package app

import (
	"bytes"
	"compress/flate"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"uuid"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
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
	if _, err := uuid.Parse(cfg.WorkspaceID); err != nil || cfg.ControlGenesis == "" || cfg.Storage.URL == "" {
		return nil, invalid
	}
	return cfg, nil
}

// AcceptInvite writes the enbu.toml of an invite code into the repository
// folder, so `InitializeRepository` can then ask to join. A folder that
// already belongs to the same workspace keeps its own environments and takes
// only the invite's storage, which may have moved since; nothing tells an
// older invite from a newer one, so it never drops what the folder lists. A
// folder of another workspace is refused.
// Trust is unchanged: the trust root this device pinned for the workspace
// still has to match, or InitializeRepository stops with trust_root_changed.
func (a *App) AcceptInvite(code string) (err error) {
	defer apperr.NormalizeInto(&err)
	invite, err := ParseInviteCode(code)
	if err != nil {
		return err
	}
	lock, err := a.lockProject(context.Background())
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	current, err := config.LoadProjectFrom(a.RepositoryDir)
	switch {
	case err == nil:
		if current.WorkspaceID != invite.WorkspaceID || current.ControlGenesis != invite.ControlGenesis {
			return apperr.New(apperr.CodeInviteOtherWorkspace, "the folder belongs to another workspace", nil)
		}
		current.Storage = invite.Storage
		invite = current
	case apperr.Is(err, apperr.CodeConfigNotFound):
	default:
		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			return err
		}
		return apperr.Wrap(apperr.CodeInviteOtherWorkspace, "the folder holds an enbu.toml enbu cannot read", err, nil)
	}
	return config.SaveProjectTo(a.RepositoryDir, invite)
}
