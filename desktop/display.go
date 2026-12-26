package desktop

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/fsutil"
)

// DisplayPreferencesState distinguishes an absent file from a failed read.
// Preferences is meaningful only when Found is true.
type DisplayPreferencesState struct {
	Found       bool                      `json:"found"`
	Preferences config.DisplayPreferences `json:"preferences"`
}

// GetDisplayPreferences returns the desktop's durable preferences, or marks
// them absent on the first launch using this storage.
func (s *Service) GetDisplayPreferences() (DisplayPreferencesState, error) {
	slog.Debug("loading native display preferences")
	p, err := config.LoadDisplayPreferences(s.app.DataDir)
	if errors.Is(err, os.ErrNotExist) {
		return DisplayPreferencesState{}, nil
	}
	if err != nil {
		return DisplayPreferencesState{}, publicError(err)
	}
	return DisplayPreferencesState{Found: true, Preferences: p}, nil
}

// SaveDisplayPreferences persists an edited, complete preference document.
func (s *Service) SaveDisplayPreferences(previous DisplayPreferencesState, p config.DisplayPreferences) error {
	slog.Debug("saving native display preferences")
	if !p.Valid() {
		return publicError(apperr.New(apperr.CodeInvalidArgument, "invalid display preferences", nil))
	}
	if err := os.MkdirAll(s.app.DataDir, 0o700); err != nil {
		return publicError(err)
	}
	l, err := fsutil.LockFile(filepath.Join(s.app.DataDir, "display.lock"), true)
	if err != nil {
		return publicError(err)
	}
	defer func() { _ = l.Close() }()
	current, err := s.GetDisplayPreferences()
	if err != nil {
		return err
	}
	if previous.Found != current.Found || (current.Found && previous.Preferences != current.Preferences) {
		return publicError(apperr.New(apperr.CodeConflict, "display preferences changed", nil))
	}
	return publicError(config.SaveDisplayPreferences(s.app.DataDir, p))
}
