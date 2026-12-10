package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/enbu-net/enbu/pkg/environment"
	"io"

	"github.com/enbu-net/enbu/pkg/dotenv"
)

const (
	// maxContentBytes preserves historical direct-entry revisions up to the
	// protocol's existing per-ciphertext limit; aggregate merge limits are lower.
	maxContentBytes = 10 << 20
	// Older revisions may hold variables as direct entries, so retain the
	// dotenv entry limit in addition to current file and metadata entries.
	maxContentEntries = dotenv.MaxEntries + environment.MaxFiles + 2
	// contentEntryAllocationBytes accounts for map buckets, string headers
	// and merge bookkeeping beyond the strings themselves.
	contentEntryAllocationBytes = 128
)

type contentMeasure struct {
	plaintext  int
	allocation int
}

// measureContent validates the bounded JSON shape before json.Unmarshal
// materializes a map. It accepts exactly one object whose values are strings.
func measureContent(data []byte) (contentMeasure, error) {
	if len(data) > maxContentBytes {
		return contentMeasure{}, newResourceLimitError("one revision's plaintext exceeds the content budget")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	open, err := dec.Token()
	if err != nil {
		return contentMeasure{}, fmt.Errorf("parsing environment content: %w", err)
	}
	if open != json.Delim('{') {
		return contentMeasure{}, errors.New("parsing environment content: expected a JSON object")
	}
	entries, stringsBytes := 0, 0
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return contentMeasure{}, fmt.Errorf("parsing environment content: %w", err)
		}
		name, ok := key.(string)
		if !ok {
			return contentMeasure{}, errors.New("parsing environment content: expected a string key")
		}
		var value string
		if err := dec.Decode(&value); err != nil {
			return contentMeasure{}, fmt.Errorf("parsing environment content: %w", err)
		}
		entries++
		if entries > maxContentEntries {
			return contentMeasure{}, newResourceLimitError("one revision has too many content entries")
		}
		stringsBytes += len(name) + len(value)
	}
	if _, err := dec.Token(); err != nil {
		return contentMeasure{}, fmt.Errorf("parsing environment content: %w", err)
	}
	if err := consumeJSONEnd(dec); err != nil {
		return contentMeasure{}, err
	}
	return contentMeasure{plaintext: len(data), allocation: len(data) + stringsBytes + entries*contentEntryAllocationBytes}, nil
}

func consumeJSONEnd(dec *json.Decoder) error {
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("parsing environment content: expected one JSON object")
		}
		return fmt.Errorf("parsing environment content: %w", err)
	}
	return nil
}
