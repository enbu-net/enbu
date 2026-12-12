package config

import (
	"errors"
	"os"
	"path/filepath"
)

const FileName = "enbu.artifact.json"

// FindProject looks for the nearest artifact repository.
func FindProject(start string) (string, error) {
	for dir := start; ; dir = filepath.Dir(dir) {
		_, err := os.Stat(filepath.Join(dir, FileName))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if filepath.Dir(dir) == dir {
			return "", errors.New("enbu.artifact.json not found (run 'enbu init' first)")
		}
	}
}
