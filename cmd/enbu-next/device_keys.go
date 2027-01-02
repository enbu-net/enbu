package main

import (
	"context"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

type deviceKeys interface {
	Create(ctx context.Context, workspaceID string) (*identity.Device, identity.PublicInfo, string, error)
	Load(ctx context.Context, workspaceID string) (*identity.Device, error)
}

// keysFor returns the key store of one device journal and the name of its
// keys there. Like the current client, WSL never uses the Linux keystore.
// The Windows side keeps the keys of every journal in one directory, so
// there the name carries the journal's directory, which never moves.
func keysFor(dir string) (deviceKeys, string) {
	if winbridge.InWSL() {
		return winbridge.Shared(), bridgedName(dir)
	}
	return identity.New(clock.New(), dir, ""), program
}

func bridgedName(dir string) string { return program + "/" + filepath.Base(dir) }

func closeKeys() {
	if winbridge.InWSL() {
		_ = winbridge.Shared().Close()
	}
}
