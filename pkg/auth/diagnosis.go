package auth

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

// CredentialDiagnosis describes local storage independently of the usable
// authentication source. A TPM diagnosis never reads the keyring.
type CredentialDiagnosis struct {
	Backend     string `json:"backend,omitempty"`
	State       string `json:"state"`
	TPM         string `json:"tpm,omitempty"`
	Environment bool   `json:"environment_token"`
	SignedIn    bool   `json:"saved_sign_in"`
	// Reason says why the Windows enbu.exe did not answer: it is missing,
	// interop is off, or its version does not match.
	Reason string `json:"reason,omitempty"`
}

// DiagnoseCredentials checks this OS user's saved credentials without
// changing state.
func DiagnoseCredentials() CredentialDiagnosis { return SystemCredentials().Diagnose() }

// Diagnose checks the saved credentials without changing state.
func (c *CredentialStore) Diagnose() CredentialDiagnosis {
	var d CredentialDiagnosis
	if c.Bridge {
		if err := winbridge.Shared().GitHubAuth(context.TODO(), "diagnose", struct{}{}, &d); err != nil {
			d = CredentialDiagnosis{State: "bridge_unavailable", Reason: err.Error()}
		}
	} else {
		d = c.local().diagnose()
	}
	d.Environment = c.envToken() != nil
	return d
}

func (s credentialStores) diagnose() CredentialDiagnosis {
	store, tpm, err := s.choose()
	if err != nil {
		d := CredentialDiagnosis{Backend: backendTPM, TPM: tpm, State: tpm}
		switch {
		case apperr.Is(err, apperr.CodeAuthBackendConflict):
			d.State = "configuration_conflict"
		case apperr.Is(err, apperr.CodeInvalidArgument):
			d.State = "invalid_configuration"
		case d.State == "":
			d.State = stateUnavailable
		}
		return d
	}
	d := store.diagnose()
	if tpm != "" {
		d.TPM = tpm
	}
	return d
}

func (s keyringStore) diagnose() CredentialDiagnosis {
	d := CredentialDiagnosis{Backend: backendKeyring, State: stateAvailable}
	stored, err := s.load()
	if err != nil {
		d.State = keyringStatus(err)
	}
	d.SignedIn = len(stored.Accounts) > 0
	return d
}

func (s tpmStore) diagnose() CredentialDiagnosis {
	d := CredentialDiagnosis{Backend: backendTPM, TPM: stateAvailable, State: stateAvailable}
	stored, err := s.load()
	if err != nil {
		d.State = tpmStatus(err)
		return d
	}
	d.SignedIn = len(stored.Accounts) > 0
	return d
}

func keyringStatus(err error) string {
	switch {
	case errors.Is(err, keystore.ErrLocked):
		return "keyring_locked"
	case errors.Is(err, keystore.ErrNoKeyring), errors.Is(err, fs.ErrNotExist):
		return "keyring_missing"
	default:
		return stateUnavailable
	}
}

// ResetCredentials resets this OS user's credential store without changing
// Workspace Identity.
func ResetCredentials() error { return SystemCredentials().Reset() }

// Reset resets the selected credential store without changing Workspace
// Identity.
func (c *CredentialStore) Reset() error {
	if c.Bridge {
		return bridgeAuthError(winbridge.Shared().GitHubAuth(context.TODO(), opReset, struct{}{}, nil))
	}
	return c.local().reset()
}

func (s credentialStores) reset() error {
	return s.withLock(func() error {
		if s.mode == backendKeyring {
			return s.resetToKeyring()
		}
		store, _, err := s.choose()
		if err != nil {
			return err
		}
		return authStoreError(store.reset())
	})
}

// resetToKeyring is an explicit destructive recovery for a removed TPM. The
// keyring is cleared before the TPM binding is released, so an account kept
// there cannot resurface.
func (s credentialStores) resetToKeyring() error {
	paths := []string{s.path, filepath.Join(filepath.Dir(s.path), tpmSelectionFile)}
	for _, path := range paths {
		if _, err := regularFile(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := s.ring.reset(); err != nil {
		return err
	}
	for _, path := range paths {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func bridgeAuthError(err error) error {
	if errors.Is(err, identity.ErrUnavailable) {
		return apperr.Wrap(apperr.CodeIdentityUnavailable, "Windows enbu bridge unavailable", err, nil)
	}
	return err
}
