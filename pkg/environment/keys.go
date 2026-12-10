package environment

import (
	"crypto/sha512"
	"encoding/hex"
	"strings"
)

// DisplayKey is how a person sees key: a variable of the environment's .env
// by its name, one of another key-value file as PATH:NAME, a file as
// file:PATH.
func DisplayKey(key string) string {
	if path, ok := strings.CutPrefix(key, FilePrefix); ok {
		return "file:" + path
	}
	if path, name, ok := splitVarKey(key); ok {
		return path + ":" + name
	}
	return key
}

func FileDigest(data []byte) string {
	sum := sha512.Sum384(data)
	return hex.EncodeToString(sum[:])
}

// Place is where key sits: a variable of the environment's own .env (output)
// by output and its name, one of another key-value file by its path and
// name, and a whole file by its path and no name.
func Place(key, output string) (path, name string) {
	if path, ok := strings.CutPrefix(key, FilePrefix); ok {
		return path, ""
	}
	if path, name, ok := splitVarKey(key); ok {
		return path, name
	}
	return output, key
}
