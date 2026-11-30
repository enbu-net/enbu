package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/storage"
)

const DefaultEnvironment = config.DefaultEnvironment

// loadDevice loads this device's keys for workspaceID.
func loadDevice(store IdentityStore, workspaceID string) (*identity.Device, error) {
	if store == nil {
		return nil, fmt.Errorf("identity store is not initialized")
	}
	d, err := store.Load(workspaceID)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, apperr.New(apperr.CodeNotInitialized, "no identity found (run 'enbu init' first)", nil)
	}
	if err != nil {
		return nil, identityError(fmt.Errorf("loading identity: %w", err))
	}
	return d, nil
}

func decryptSecretsObject(ciphertext []byte, identities ...agecrypto.Identity) (map[string]string, error) {
	plaintext, err := age.Decrypt(ciphertext, identities...)
	if err != nil {
		return nil, err
	}
	return decodeSecrets(plaintext)
}

// encodeSecrets is the plaintext of every revision: a JSON object of strings.
func encodeSecrets(secrets map[string]string) []byte {
	if secrets == nil {
		secrets = map[string]string{}
	}
	data, _ := json.Marshal(secrets)
	return data
}

func decodeSecrets(data []byte) (map[string]string, error) {
	var secrets map[string]string
	if err := json.Unmarshal(data, &secrets); err != nil {
		return nil, fmt.Errorf("parsing secrets: %w", err)
	}
	if secrets == nil {
		return nil, errors.New("parsing secrets: expected a JSON object")
	}
	return secrets, nil
}

func IsNotFoundError(err error) bool {
	return apperr.Is(err, apperr.CodeArtifactNotFound)
}

type ResolvedEnvironment struct {
	Name   string
	Output string
}

// resolveEnvironment finds name, or the current environment for "", among
// the environments cfg holds.
func resolveEnvironment(cfg *config.ProjectConfig, name string) (*ResolvedEnvironment, error) {
	if name == "" {
		name = cfg.CurrentEnvironment()
	}
	env, err := cfg.Environment(name)
	if err != nil {
		return nil, err
	}
	return &ResolvedEnvironment{Name: name, Output: env.Output}, nil
}

func errorsIsNotFound(err error) bool { return errors.Is(err, storage.ErrNotFound) }
