package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/keystore"
)

type keyringStore struct {
	backend keystore.Backend
	dir     string
}

func (s keyringStore) read() ([]byte, error) {
	data, err := s.backend.Load(tokenKeyringService, tokenKeyringAccount)
	return bytes.Clone(data), err
}

func (s keyringStore) load() (storedAccounts, error) {
	data, err := s.read()
	if errors.Is(err, fs.ErrNotExist) {
		return storedAccounts{}, nil
	}
	if err != nil {
		return storedAccounts{}, keyringError("loading token", err)
	}
	accounts, err := parseAccounts(data)
	clear(data)
	return storedAccounts{Accounts: accounts}, err
}

func (s keyringStore) save(stored storedAccounts) error {
	if len(stored.Accounts) == 0 {
		return s.reset()
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	defer clear(data)
	if err := s.backend.Store(tokenKeyringService, tokenKeyringAccount, data); err != nil {
		return keyringError("saving token", err)
	}
	saved, err := s.read()
	if err != nil {
		return keyringError("verifying saved token", err)
	}
	defer clear(saved)
	if !bytes.Equal(saved, data) {
		return errors.New("verifying saved GitHub token failed")
	}
	return markBackend(s.dir, keyringSelectionFile)
}

func (s keyringStore) reset() error {
	if err := s.deleteEntry(); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(s.dir, keyringSelectionFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (s keyringStore) deleteEntry() error {
	if err := s.backend.Delete(tokenKeyringService, tokenKeyringAccount); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return keyringError("removing token", err)
	}
	return nil
}

func keyringError(op string, err error) error {
	switch {
	case errors.Is(err, keystore.ErrLocked):
		return apperr.Wrap(apperr.CodeKeyringLocked, op+": "+err.Error(), err, nil)
	case errors.Is(err, keystore.ErrNoKeyring):
		return apperr.Wrap(apperr.CodeUnavailable, op+": "+err.Error(), err, nil)
	}
	return fmt.Errorf("%s: %w", op, err)
}
