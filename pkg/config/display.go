package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

// DisplayPreferences contains the desktop window's non-secret preferences.
// Keep the file separate from gui.toml: workspace selection and display
// preferences are independent writes, and must not overwrite each other.
type DisplayPreferences struct {
	Theme                 string `json:"theme"`
	SidebarWidth          int    `json:"sidebarWidth"`
	FontSize              int    `json:"fontSize"`
	ClipboardClearSeconds int    `json:"clipboardClearSeconds"`
}

// Valid reports whether every value satisfies the frontend's settings ranges.
func (p DisplayPreferences) Valid() bool {
	return (p.Theme == "system" || p.Theme == "light" || p.Theme == "dark") &&
		p.SidebarWidth >= 200 && p.SidebarWidth <= 420 &&
		p.FontSize >= 10 && p.FontSize <= 24 &&
		p.ClipboardClearSeconds >= 0 && p.ClipboardClearSeconds <= 600
}

// LoadDisplayPreferences preserves os.ErrNotExist so callers can distinguish
// a first launch from a failed read of existing preferences.
func LoadDisplayPreferences(dataDir string) (DisplayPreferences, error) {
	data, err := fsutil.ReadFile(displayPreferencesPath(dataDir))
	if err != nil {
		return DisplayPreferences{}, err
	}
	var doc struct {
		DisplayPreferences
		Clipboard *int `json:"clipboardClearSeconds"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return DisplayPreferences{}, fmt.Errorf("parsing display preferences: %w", err)
	}
	p := doc.DisplayPreferences
	if doc.Clipboard == nil {
		return DisplayPreferences{}, errors.New("missing clipboard timeout")
	}
	p.ClipboardClearSeconds = *doc.Clipboard
	if !p.Valid() {
		return DisplayPreferences{}, errors.New("invalid display preferences")
	}
	return p, nil
}

// SaveDisplayPreferences commits the complete, validated value before the
// frontend acknowledges an edit. It does not depend on WebView disk flushing.
func SaveDisplayPreferences(dataDir string, p DisplayPreferences) error {
	if !p.Valid() {
		return errors.New("invalid display preferences")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(displayPreferencesPath(dataDir), data, 0o600)
}

func displayPreferencesPath(dataDir string) string {
	return filepath.Join(dataDir, "display.json")
}
