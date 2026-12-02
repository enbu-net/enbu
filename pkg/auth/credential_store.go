package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/google/go-tpm/tpm2"
)

const (
	tokenKeyringService  = "enbu"
	tokenKeyringAccount  = "github-oauth" //nolint:gosec // keyring service and account names, not credentials.
	tpmSelectionFile     = "tpm-selected"
	keyringSelectionFile = "keyring-selected"
	migrationPending     = "cleanup_pending"
	migrationComplete    = "complete"
)

var (
	tokenBackend = keystore.New()
	authStoreDir = func() string { return filepath.Join(config.DefaultDataDir(), "github-auth") }
	systemTPM    = func() tpmKeys {
		if tpm := identity.SystemTPM(); tpm != nil {
			return tpm
		}
		return nil
	}
)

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

func localStores() credentialStores {
	mode := os.Getenv("ENBU_AUTH_BACKEND")
	if mode == "" {
		mode = backendAuto
	}
	dir := authStoreDir()
	return credentialStores{
		mode: mode, path: filepath.Join(dir, storeFile),
		tpm: systemTPM(), ring: keyringStore{backend: tokenBackend, dir: dir},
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
	// fallback to the old keyring.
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

func (s credentialStores) lock() (*os.File, error) {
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

func (s credentialStores) choose(forceHardware bool) (credentialStore, string, error) {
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
		if exists || forceHardware {
			return nil, "", apperr.New(apperr.CodeAuthBackendConflict, "ENBU_AUTH_BACKEND=keyring conflicts with the GitHub TPM store or migration; use auto or hardware", nil)
		}
		return s.ring, "", nil
	}
	if s.mode == backendHardware && !exists && !forceHardware {
		keyring, err := hasBackendMarker(filepath.Dir(s.path), keyringSelectionFile)
		if err != nil {
			return nil, "", err
		}
		if keyring {
			return nil, "", apperr.New(apperr.CodeAuthBackendConflict, "saved GitHub credentials use the OS keyring; run 'enbu auth migrate' to move them to the TPM", nil)
		}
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
	if !exists && !forceHardware && s.mode == backendAuto && (state == stateTPMAbsent || state == stateTPMUnsupported) {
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

func (s credentialStores) migrate(store credentialStore) error {
	current, err := store.load()
	if err != nil || current.Migration == migrationComplete {
		return err
	}
	legacy, err := s.ring.read()
	if errors.Is(err, fs.ErrNotExist) {
		current.Migration, current.LegacyDigest = migrationComplete, ""
		return store.save(current)
	}
	if err != nil {
		return keyringError("reading the legacy GitHub entry", err)
	}
	defer clear(legacy)
	sum := sha256.Sum256(legacy)
	digest := hex.EncodeToString(sum[:])
	if current.Migration != migrationPending {
		if current, err = importLegacy(store, current, legacy, digest); err != nil {
			return err
		}
	} else if digest != current.LegacyDigest {
		return errors.New("the legacy GitHub entry changed after migration; its credentials were kept")
	}
	if err := s.ring.deleteEntry(); err != nil {
		return err
	}
	current.Migration, current.LegacyDigest = migrationComplete, ""
	return store.save(current)
}

// importLegacy adds the legacy entry's accounts the store lacks, marks the
// migration pending under the entry's digest, and reads the store back to
// check it kept them, before the legacy entry may be deleted. It returns
// what it saved.
func importLegacy(store credentialStore, current storedAccounts, legacy []byte, digest string) (storedAccounts, error) {
	accounts, err := parseAccounts(legacy)
	if err != nil {
		return storedAccounts{}, err
	}
	seen := make(map[int64]bool, len(current.Accounts))
	for _, token := range current.Accounts {
		seen[token.UserID] = true
	}
	merged := accounts[:0]
	for _, token := range accounts {
		if !seen[token.UserID] {
			merged = append(merged, token)
		}
	}
	current.Accounts = append(merged, current.Accounts...)
	current.Migration, current.LegacyDigest = migrationPending, digest
	if err := store.save(current); err != nil {
		return storedAccounts{}, err
	}
	verified, err := store.load()
	if err != nil {
		return storedAccounts{}, err
	}
	if verified.Migration != current.Migration || verified.LegacyDigest != current.LegacyDigest ||
		!slices.Equal(verified.Accounts, current.Accounts) {
		return storedAccounts{}, errors.New("verifying GitHub credential migration failed")
	}
	return current, nil
}

func (s storedAccounts) validMigration() bool {
	switch s.Migration {
	case migrationPending:
		digest, err := hex.DecodeString(s.LegacyDigest)
		return err == nil && len(digest) == sha256.Size
	case "", migrationComplete:
		return s.LegacyDigest == ""
	default:
		return false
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
