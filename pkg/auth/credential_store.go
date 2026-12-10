package auth

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/winbridge"
	"github.com/google/go-tpm/tpm2"
)

const (
	tokenKeyringService = "enbu"
	tokenKeyringAccount = "github-oauth" //nolint:gosec // keyring service and account names, not credentials.
	tpmSelectionFile    = "tpm-selected"
)

// CredentialStore is where this OS user keeps the GitHub accounts it signed
// in with: an encrypted file sealed by the TPM, or the OS keyring, or, inside
// WSL, the Windows enbu.exe. Accounts use SystemCredentials unless given one.
type CredentialStore struct {
	// Mode is ENBU_AUTH_BACKEND: auto (""), hardware or keyring.
	Mode string
	// Dir holds the TPM-sealed file and its lock.
	Dir string
	// Keyring is the OS keyring.
	Keyring keystore.Backend
	// Bridge hands every operation to the Windows enbu.exe (inside WSL).
	Bridge bool
	// Getenv reads the process environment (os.Getenv): GITHUB_TOKEN,
	// GITHUB_ACTOR and ENBU_CLIENT_ID. Nil sets nothing.
	Getenv func(string) string
	// tpm opens this machine's TPM, or returns nil without one.
	tpm func() tpmKeys
}

// SystemCredentials is this OS user's credential store, set up by the
// process environment getenv reads (os.Getenv; nil sets nothing).
func SystemCredentials(getenv func(string) string) *CredentialStore {
	c := &CredentialStore{
		Dir:     filepath.Join(config.DefaultDataDir(getenv), "github-auth"),
		Getenv:  getenv,
		Keyring: keystore.New(),
		Bridge:  winbridge.InWSL(),
		tpm: func() tpmKeys {
			if tpm := identity.SystemTPM(); tpm != nil {
				return tpm
			}
			return nil
		},
	}
	c.Mode = c.getenv("ENBU_AUTH_BACKEND")
	return c
}

func (c *CredentialStore) getenv(key string) string {
	if c.Getenv == nil {
		return ""
	}
	return c.Getenv(key)
}

type credentialStore interface {
	load() (storedAccounts, error)
	save(accounts storedAccounts) error
	reset() error
	diagnose() CredentialDiagnosis
}

type credentialStores struct {
	mode string
	path string
	tpm  tpmKeys
	ring keyringStore
}

// local is the store on this OS, never the bridge.
func (c *CredentialStore) local() credentialStores {
	mode := c.Mode
	if mode == "" {
		mode = backendAuto
	}
	var tpm tpmKeys
	if c.tpm != nil {
		tpm = c.tpm()
	}
	return credentialStores{
		mode: mode, path: filepath.Join(c.Dir, storeFile),
		tpm: tpm, ring: keyringStore{backend: c.Keyring},
	}
}

func (s credentialStores) hasTPMStore() (bool, error) {
	if err := checkPrivateDirectory(filepath.Dir(s.path)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	// Even an invalid file occupies the backend slot. It must not cause a
	// fallback to the keyring.
	if _, err := os.Lstat(s.path); !errors.Is(err, fs.ErrNotExist) {
		return err == nil, err
	}
	return hasBackendMarker(filepath.Dir(s.path), tpmSelectionFile)
}

func hasBackendMarker(dir, name string) (bool, error) {
	_, err := regularFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func markBackend(dir, name string) error {
	if exists, err := hasBackendMarker(dir, name); err != nil || exists {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, name), nil, 0o600)
}

func checkPrivateDirectory(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() || insecurePermissions(fi) {
		return errors.New("GitHub credential directory must be a private directory")
	}
	return nil
}

func insecurePermissions(fi os.FileInfo) bool {
	// Windows uses the per-user LocalAppData ACL inherited by new files.
	return runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0
}

func (s credentialStores) lock() (*fsutil.Lock, error) {
	dir := filepath.Dir(s.path)
	if err := fsutil.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := checkPrivateDirectory(dir); err != nil {
		return nil, err
	}
	lock := filepath.Join(dir, "accounts.lock")
	if _, err := regularFile(lock); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return fsutil.LockFile(lock, true)
}

func (s credentialStores) choose() (credentialStore, string, error) {
	switch s.mode {
	case backendAuto, backendHardware, backendKeyring:
	default:
		return nil, "", apperr.New(apperr.CodeInvalidArgument, "ENBU_AUTH_BACKEND must be auto, hardware, or keyring", nil)
	}
	exists, err := s.hasTPMStore()
	if err != nil {
		return nil, "", err
	}
	if s.mode == backendKeyring {
		if exists {
			return nil, "", apperr.New(apperr.CodeAuthBackendConflict, "ENBU_AUTH_BACKEND=keyring conflicts with the GitHub TPM store; use auto or hardware", nil)
		}
		return s.ring, "", nil
	}
	if s.tpm == nil {
		err = identity.ErrTPMUnsupported
	} else {
		err = tpmAccessError(s.tpm.ProbeECDH())
	}
	if err == nil {
		return tpmStore{path: s.path, keys: s.tpm}, "", nil
	}
	state := tpmStatus(err)
	if !exists && s.mode == backendAuto && (state == stateTPMAbsent || state == stateTPMUnsupported) {
		return s.ring, state, nil
	}
	if exists && (state == stateTPMAbsent || state == stateTPMUnsupported) {
		return nil, state, apperr.Wrap(apperr.CodeAuthTPMRecovery, "saved GitHub credentials require the original TPM", err, nil)
	}
	if apperr.Is(err, apperr.CodeAuthTPMAccessDenied) {
		return nil, state, err
	}
	return nil, state, apperr.Wrap(apperr.CodeUnavailable, "GitHub TPM store unavailable: "+err.Error(), err, nil)
}

func tpmAccessError(err error) error {
	if errors.Is(err, fs.ErrPermission) || errors.Is(err, tpm2.TPMRCAuthFail) || errors.Is(err, tpm2.TPMRCBadAuth) {
		return apperr.Wrap(apperr.CodeAuthTPMAccessDenied, "cannot access the TPM for GitHub credentials", err, nil)
	}
	return err
}

func tpmStatus(err error) string {
	switch {
	case apperr.Is(err, apperr.CodeAuthTPMAccessDenied):
		return "tpm_permission_denied"
	case errors.Is(err, fs.ErrNotExist):
		return stateTPMAbsent
	case errors.Is(err, identity.ErrTPMUnsupported):
		return stateTPMUnsupported
	case errors.Is(err, identity.ErrTPMParentChanged):
		return "tpm_changed"
	case errors.Is(err, errCorruptStore):
		return "corrupt"
	default:
		return stateUnavailable
	}
}

func authStoreError(err error) error {
	switch {
	case errors.Is(err, identity.ErrTPMParentChanged):
		return apperr.Wrap(apperr.CodeAuthTPMRecovery, "the GitHub store belongs to the previous TPM; run 'enbu auth reset --yes' and sign in again", err, nil)
	case errors.Is(err, errCorruptStore):
		return apperr.Wrap(apperr.CodeAuthTPMRecovery, errCorruptStore.Error(), err, nil)
	}
	return err
}
