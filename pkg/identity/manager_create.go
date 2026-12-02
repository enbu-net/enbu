package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/mlkem"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"filippo.io/age"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Create returns the saved keys of workspaceID, or creates them: in hardware
// when it is available (unless Mode says otherwise), else in software, with a
// warning that says so. Once creation has started, a failure is returned
// rather than silently selecting another backend.
func (m *Manager) Create(ctx context.Context, workspaceID string) (d *Device, info PublicInfo, warning string, err error) {
	mode, err := m.mode()
	if err != nil {
		return nil, info, "", err
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return nil, info, "", err
	}
	path := m.Path(workspaceID)
	c := m.Clock
	if c == nil {
		c = clock.New()
	}
	lock, err := acquireCreationLock(ctx, c, path+".lockfile")
	if err != nil {
		return nil, info, "", fmt.Errorf("identity creation lock (%s): %w", path+".lockfile", err)
	}
	defer func() { _ = lock.Close() }()
	if _, err := os.Stat(path); err == nil {
		d, info, err := m.loadSaved(ctx, workspaceID)
		return d, info, "", err
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, info, "", err
	}
	d, md, warning, err := m.createKeys(ctx, mode)
	if err != nil {
		return nil, info, warning, err
	}
	if err := saveJSON(path, md); err != nil {
		_ = d.Close()
		if md.Reference != "" {
			_ = m.vault(md.Backend).Delete(vaultService, md.Reference)
		}
		return nil, info, warning, err
	}
	info = md.info()
	info.Created = true
	return d, info, warning, nil
}

// loadSaved returns the keys of workspaceID saved before.
func (m *Manager) loadSaved(ctx context.Context, workspaceID string) (*Device, PublicInfo, error) {
	d, err := m.Load(ctx, workspaceID)
	if err != nil {
		return nil, PublicInfo{}, err
	}
	md, err := m.read(workspaceID)
	if err != nil {
		_ = d.Close()
		return nil, PublicInfo{}, err
	}
	return d, md.info(), nil
}

// createKeys creates keys in hardware when mode allows and it is available,
// else in software with a warning that says why.
func (m *Manager) createKeys(ctx context.Context, mode string) (*Device, *Metadata, string, error) {
	warning := ""
	if mode != ModeKeyring {
		probe := Diagnosis{Reason: "hardware backend unavailable"}
		if m.Hardware != nil {
			probe = m.Hardware.Probe()
		}
		switch {
		case probe.Available:
			d, md, err := m.createHardware()
			return d, md, "", err
		case mode == ModeHardware:
			return nil, nil, "", unavailable("hardware identity unavailable: "+probe.Reason, nil)
		case probe.Denied:
			return nil, nil, "", deniedHardware("hardware identity", probe.Reason)
		}
		warning = "Hardware identity unavailable: " + probe.Reason
	}
	d, md, err := m.createSoftware(ctx)
	if err != nil {
		return nil, nil, warning, err
	}
	if warning != "" {
		warning += "; using " + softwareName(md.Backend) + "."
	}
	return d, md, warning, nil
}

func (m *Manager) createHardware() (*Device, *Metadata, error) {
	md := &Metadata{Algorithm: algHardware}
	key, signer, err := m.Hardware.Create(md)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*Device, *Metadata, error) {
		_ = key.Close()
		_ = signer.Close()
		return nil, nil, err
	}
	seed := make([]byte, mlkem.SeedSize)
	defer clear(seed)
	if _, err := rand.Read(seed); err != nil {
		return fail(err)
	}
	if md.SealedSeed, err = sealToECDH(key.PublicKey(), seed); err != nil {
		return fail(err)
	}
	id, err := NewHybridHardwareIdentity(key, seed)
	if err != nil {
		return fail(err)
	}
	md.Recipient, md.SigningKey = id.Recipient().String(), signer.Public()
	return &Device{Identity: id, Signer: signer}, md, nil
}

func (m *Manager) createSoftware(ctx context.Context) (*Device, *Metadata, error) {
	backend, vault, err := m.softwareVault(ctx)
	if err != nil {
		return nil, nil, err
	}
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, nil, err
	}
	seed := make([]byte, ed25519.SeedSize)
	defer clear(seed)
	if _, err := rand.Read(seed); err != nil {
		return nil, nil, err
	}
	ref := make([]byte, 24)
	if _, err := rand.Read(ref); err != nil {
		return nil, nil, err
	}
	secret, err := json.Marshal(softwareSecret{Age: key.String(), Ed25519: hex.EncodeToString(seed)})
	if err != nil {
		return nil, nil, err
	}
	defer clear(secret)
	md := &Metadata{Backend: backend, Algorithm: algSoftware, Recipient: key.Recipient().String(), Reference: hex.EncodeToString(ref)}
	if err := vault.Store(vaultService, md.Reference, secret); err != nil {
		return nil, nil, keyringError("saving OS keyring identity", err)
	}
	signer := signing.NewEd25519Signer(ed25519.NewKeyFromSeed(seed))
	md.SigningKey = signer.Public()
	return &Device{Identity: FromHybrid(key), Signer: signer}, md, nil
}
