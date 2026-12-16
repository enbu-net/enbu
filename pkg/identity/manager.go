package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"filippo.io/age"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/signing"
)

const vaultService = "enbu-identity-v1"

const (
	algSoftware = "MLKEM768-X25519"
	algHardware = "MLKEM768-P256"

	backendKeyring = "keyring"
	backendTPM     = "tpm"
)

// Values of the identity backend mode.
const (
	modeAuto     = "auto"
	ModeHardware = "hardware"
	ModeKeyring  = "keyring"
)

type Manager struct {
	Dir      string
	Mode     string
	Vault    Vault
	Hardware HardwareBackend
	// Clock paces the wait for the creation lock; nil is the real clock.
	Clock clock.Clock
}

// New keeps the identities' public metadata under dataDir. mode is
// ENBU_IDENTITY_BACKEND.
func New(c clock.Clock, dataDir, mode string) *Manager {
	return &Manager{Dir: filepath.Join(dataDir, "identities"), Mode: mode,
		Vault: &keystore.KeyringBackend{Clock: c}, Hardware: platformHardware(c), Clock: c}
}

func (m *Manager) mode() (string, error) {
	switch m.Mode {
	case "", modeAuto:
		return modeAuto, nil
	case ModeHardware, ModeKeyring:
		return m.Mode, nil
	default:
		return "", fmt.Errorf("invalid ENBU_IDENTITY_BACKEND %q (supported: auto, hardware, keyring)", m.Mode)
	}
}

// softwareBackend reports whether backend keeps a software key in the OS
// keyring. It is the only software backend: there is no file fallback.
func softwareBackend(backend string) bool { return backend == backendKeyring }

// vault is where a software backend keeps its keys.
func (m *Manager) vault(string) Vault { return m.Vault }

// softwareVault returns the OS keyring for a new software key, or why it
// cannot take one: missing, or locked until the person unlocks it.
func (m *Manager) softwareVault(ctx context.Context) (string, Vault, error) {
	if err := probeVault(ctx, m.Vault); err != nil {
		return "", nil, keyringUnavailable(err)
	}
	return backendKeyring, m.Vault, nil
}

// keyringUnavailable reports an OS keyring that cannot take a key. A locked
// keyring keeps keystore.ErrLocked in the chain, so the caller can ask the
// person to unlock it.
func keyringUnavailable(err error) error {
	if errors.Is(err, keystore.ErrLocked) {
		return &UnavailableError{Reason: err.Error(), Err: err}
	}
	return unavailable("OS keyring unavailable", err)
}

// softwareName names a software backend in messages.
func softwareName(string) string { return "OS keyring" }

// deniedHardware refuses to replace hardware the user may not use with a
// software key: a permission mistake must not quietly lower the protection.
func deniedHardware(kind, reason string) error {
	return unavailable(kind+" unavailable: "+reason+"; to use a software key in the OS keyring instead, set ENBU_IDENTITY_BACKEND=keyring", nil)
}

func probeVault(ctx context.Context, v Vault) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if v == nil {
		return errors.New("not configured")
	}
	return v.Probe(ctx)
}

// Path uses a hash so workspace IDs cannot escape the local identity directory.
func (m *Manager) Path(workspaceID string) string {
	sum := sha256.Sum256([]byte(workspaceID))
	return filepath.Join(m.Dir, hex.EncodeToString(sum[:])+".json")
}

func (m *Manager) read(workspaceID string) (*Metadata, error) {
	b, err := os.ReadFile(m.Path(workspaceID))
	if err != nil {
		return nil, err
	}
	var md Metadata
	if err := json.Unmarshal(b, &md); err != nil {
		return nil, fmt.Errorf("identity metadata: %w", err)
	}
	if md.Backend == "" || md.Recipient == "" || md.SigningKey.Validate() != nil {
		// An identity written by an older enbu keeps its signing key apart and
		// is not migrated: the device starts over with a new identity.
		return nil, unavailable("the identity in "+m.Path(workspaceID)+" was made by an older enbu and cannot be used; remove that file, run enbu init, and ask an admin to approve this device again", nil)
	}
	return &md, nil
}

// Load opens the saved keys of workspaceID and checks them against the
// metadata, so a swapped blob or vault entry cannot change the device's
// recipient or DeviceID.
func (m *Manager) Load(ctx context.Context, workspaceID string) (*Device, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	mode, err := m.mode()
	if err != nil {
		return nil, err
	}
	md, err := m.read(workspaceID)
	if errors.Is(err, os.ErrNotExist) {
		return nil, errors.Join(ErrUninitialized, err)
	}
	if err != nil {
		return nil, err
	}
	if mode == ModeHardware && softwareBackend(md.Backend) || mode == ModeKeyring && !softwareBackend(md.Backend) {
		return nil, fmt.Errorf("saved identity backend %s does not satisfy %s", md.Backend, mode)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var d *Device
	if softwareBackend(md.Backend) {
		d, err = m.loadSoftware(md)
	} else {
		d, err = m.loadHardware(md)
	}
	if err != nil {
		return nil, err
	}
	if d.Identity.Recipient().String() != md.Recipient || !d.Signer.Public().Equal(md.SigningKey) {
		_ = d.Close()
		return nil, errors.New("identity key does not match metadata")
	}
	return d, nil
}

func (m *Manager) loadSoftware(md *Metadata) (*Device, error) {
	if md.Algorithm != algSoftware || md.Reference == "" {
		return nil, errors.New("invalid keyring metadata")
	}
	vault := m.vault(md.Backend)
	if vault == nil {
		return nil, unavailable(md.Backend+" unavailable", nil)
	}
	raw, err := vault.Load(vaultService, md.Reference)
	if err != nil {
		return nil, keyringError("loading saved keyring identity", err)
	}
	defer clear(raw)
	var secret softwareSecret
	if err := json.Unmarshal(raw, &secret); err != nil {
		return nil, errors.New("saved keyring identity is malformed")
	}
	key, err := age.ParseHybridIdentity(secret.Age)
	if err != nil {
		return nil, fmt.Errorf("saved keyring identity: %w", err)
	}
	seed, err := hex.DecodeString(secret.Signing)
	if err != nil || len(seed) != signing.SoftwareSeedSize {
		return nil, errors.New("saved keyring signing key is malformed")
	}
	defer clear(seed)
	signer, err := signing.NewSoftwareSigner(seed)
	if err != nil {
		return nil, fmt.Errorf("saved keyring signing key: %w", err)
	}
	return &Device{Identity: FromHybrid(key), Signer: signer}, nil
}

func (m *Manager) loadHardware(md *Metadata) (*Device, error) {
	if m.Hardware == nil {
		return nil, unavailable("saved hardware backend unavailable", nil)
	}
	if md.Algorithm != algHardware {
		return nil, errors.New("invalid hardware identity metadata")
	}
	d, err := m.openHardware(md)
	if err != nil {
		return nil, fmt.Errorf("loading saved hardware identity: %w", err)
	}
	return d, nil
}

func (m *Manager) openHardware(md *Metadata) (*Device, error) {
	key, signer, err := m.Hardware.Load(md)
	if err != nil {
		return nil, err
	}
	seed, err := openFromECDH(key, md.SealedSeed)
	if err != nil {
		_ = key.Close()
		_ = signer.Close()
		return nil, err
	}
	defer clear(seed)
	return hardwareDevice(key, signer, seed)
}

// Info checks that the saved keys still open before reporting them.
func (m *Manager) Info(ctx context.Context, workspaceID string) (PublicInfo, error) {
	d, err := m.Load(ctx, workspaceID)
	if err != nil {
		return PublicInfo{}, err
	}
	defer func() { _ = d.Close() }()
	md, err := m.read(workspaceID)
	if err != nil {
		return PublicInfo{}, err
	}
	return md.info(), nil
}

// Doctor probes capabilities and software key storage without creating a
// durable key.
func (m *Manager) Doctor(ctx context.Context) Diagnosis {
	d := Diagnosis{Reason: "hardware backend unavailable"}
	if m.Hardware != nil {
		d = m.Hardware.Probe()
	}
	mode, err := m.mode()
	d.Mode = mode
	if err != nil {
		d.ModeError = err.Error()
	}
	keyringErr := probeVault(ctx, m.Vault)
	d.KeyringAvailable = keyringErr == nil
	if keyringErr != nil {
		d.KeyringReason = keyringErr.Error()
		d.KeyringLocked = errors.Is(keyringErr, keystore.ErrLocked)
	}
	d.FallbackAvailable = keyringErr == nil
	switch {
	case d.Denied:
		d.FallbackReason = "the hardware exists but this user may not use it, so a new key will not fall back to the OS keyring; set ENBU_IDENTITY_BACKEND=keyring to use it anyway"
	case keyringErr != nil:
		if u, ok := keyringUnavailable(keyringErr).(*UnavailableError); ok {
			d.FallbackReason = u.Reason
		}
	}
	return d
}

func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, b, 0o600)
}
