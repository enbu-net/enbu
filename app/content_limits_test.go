package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

func TestDecodeContentRejectsInvalidFileContent(t *testing.T) {
	t.Parallel()
	encode := base64.StdEncoding.EncodeToString
	many := envContent{}
	for i := range MaxFiles + 1 {
		many[fileKey(fmt.Sprintf("many-%d", i))] = ""
	}
	aggregate := envContent{}
	for i := 0; i <= MaxFilesBytes/MaxFileBytes; i++ {
		aggregate[fileKey(fmt.Sprintf("large-%d", i))] = encode(make([]byte, MaxFileBytes))
	}
	for name, content := range map[string]envContent{
		"unsafe path":       {fileKey("../outside"): encode([]byte("x"))},
		"noncanonical path": {fileKey("cafe\u0301.txt"): encode([]byte("x"))},
		"invalid base64":    {fileKey("bad.bin"): "%%%"},
		"large file":        {fileKey("large.bin"): encode(make([]byte, MaxFileBytes+1))},
		"many files":        many,
		"large aggregate":   aggregate,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeContent(content.encode()); err == nil {
				t.Fatal("invalid revision content was accepted")
			}
		})
	}
}

func TestDecodeContentAcceptsFileLimits(t *testing.T) {
	t.Parallel()
	encode := base64.StdEncoding.EncodeToString
	exactCount := envContent{fileKey("large.bin"): encode(make([]byte, MaxFileBytes))}
	for i := 1; i < MaxFiles; i++ {
		exactCount[fileKey(fmt.Sprintf("empty-%d", i))] = ""
	}
	exactTotal := envContent{}
	for i := range MaxFilesBytes / MaxFileBytes {
		exactTotal[fileKey(fmt.Sprintf("large-%d", i))] = encode(make([]byte, MaxFileBytes))
	}
	for name, content := range map[string]envContent{
		"file and count limits": exactCount,
		"aggregate limit":       exactTotal,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeContent(content.encode()); err != nil {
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
	oversized := base64.StdEncoding.EncodeToString(make([]byte, MaxFileBytes+1))
	sealed, err := encryptForTest(s, resource, map[string]string{fileKey("large.bin"): oversized})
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
	exact := base64.StdEncoding.EncodeToString(make([]byte, MaxFileBytes))
	if got, ok := mergeFileContents(fileKey("large.bin"), exact, exact, exact); !ok || got != exact {
		t.Fatal("a file at the byte limit did not merge")
	}
	oversized := base64.StdEncoding.EncodeToString(make([]byte, MaxFileBytes+1))
	if _, ok := mergeFileContents(fileKey("large.bin"), oversized, oversized, oversized); ok {
		t.Fatal("an oversized encoded file entered the merge")
	}
}
