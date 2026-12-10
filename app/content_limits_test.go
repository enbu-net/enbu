package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/wsp"
)

func TestDecodeContentRejectsInvalidFileContent(t *testing.T) {
	t.Parallel()
	encode := base64.StdEncoding.EncodeToString
	many := environment.Content{}
	for i := range environment.MaxFiles + 1 {
		many[environment.FileKey(fmt.Sprintf("many-%d", i))] = ""
	}
	aggregate := environment.Content{}
	for i := 0; i <= environment.MaxFilesBytes/environment.MaxFileBytes; i++ {
		aggregate[environment.FileKey(fmt.Sprintf("large-%d", i))] = encode(make([]byte, environment.MaxFileBytes))
	}
	for name, content := range map[string]environment.Content{
		"invalid base64":  {environment.FileKey("bad.bin"): "%%%"},
		"large file":      {environment.FileKey("large.bin"): encode(make([]byte, environment.MaxFileBytes+1))},
		"many files":      many,
		"large aggregate": aggregate,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := environment.Decode(content.Encode()); err == nil {
				t.Fatal("invalid revision content was accepted")
			}
		})
	}
}

func TestDecodeContentAcceptsFileLimits(t *testing.T) {
	t.Parallel()
	encode := base64.StdEncoding.EncodeToString
	exactCount := environment.Content{environment.FileKey("large.bin"): encode(make([]byte, environment.MaxFileBytes))}
	for i := 1; i < environment.MaxFiles; i++ {
		exactCount[environment.FileKey(fmt.Sprintf("empty-%d", i))] = ""
	}
	exactTotal := environment.Content{}
	for i := range environment.MaxFilesBytes / environment.MaxFileBytes {
		exactTotal[environment.FileKey(fmt.Sprintf("large-%d", i))] = encode(make([]byte, environment.MaxFileBytes))
	}
	for name, content := range map[string]environment.Content{
		"file and count limits": exactCount,
		"aggregate limit":       exactTotal,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := environment.Decode(content.Encode()); err != nil {
				t.Fatalf("valid revision content was rejected: %v", err)
			}
		})
	}
}

func TestSessionRejectsInvalidFileBeforeCaching(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource(stagingEnv)
	oversized := base64.StdEncoding.EncodeToString(make([]byte, environment.MaxFileBytes+1))
	sealed, err := encryptForTest(s, resource, map[string]string{environment.FileKey("large.bin"): oversized})
	if err != nil {
		t.Fatal(err)
	}
	rev := publishRevision(t, alice.Storage, alice, mustWorkspace(t, alice), resource, s.head.Digest, sealed)
	_, err = s.readResource(bg, resource, true)
	if !apperr.Is(err, apperr.CodeUntrusted) || !errors.Is(err, wsp.ErrInvalid) {
		t.Fatalf("invalid revision content = %v, want untrusted state", err)
	}
	if _, ok := s.plain[rev]; ok {
		t.Fatal("invalid revision content entered the plaintext cache")
	}
}

func TestMergeFileContentsBoundsDecodedInputs(t *testing.T) {
	t.Parallel()
	exact := base64.StdEncoding.EncodeToString(make([]byte, environment.MaxFileBytes))
	if got, ok := environment.MergeFile(environment.FileKey("large.bin"), exact, exact, exact); !ok || got != exact {
		t.Fatal("a file at the byte limit did not merge")
	}
	oversized := base64.StdEncoding.EncodeToString(make([]byte, environment.MaxFileBytes+1))
	if _, ok := environment.MergeFile(environment.FileKey("large.bin"), oversized, oversized, oversized); ok {
		t.Fatal("an oversized encoded file entered the merge")
	}
}

func TestPublishRejectsOversizedMergedContent(t *testing.T) {
	t.Parallel()
	s := &session{}
	content := environment.Content{environment.FileKey("file"): base64.StdEncoding.EncodeToString(make([]byte, environment.MaxFileBytes+1))}
	if _, err := s.publishState(t.Context(), "resource", content, nil); !apperr.Is(err, apperr.CodeFileTooLarge) {
		t.Fatalf("publish before sealing = %v", err)
	}
}
