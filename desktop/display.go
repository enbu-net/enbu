package desktop

import (
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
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
func (s *Service) SaveDisplayPreferences(p config.DisplayPreferences) error {
	if !p.Valid() {
		return publicError(apperr.New(apperr.CodeInvalidArgument, "invalid display preferences", nil))
	}
	return publicError(config.SaveDisplayPreferences(s.app.DataDir, p))
}
