package environment

import (
	"encoding/base64"

	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/merge"
)

// MergeFile merges a file two people changed differently, line by line
// like Git (merge.Text), and a .env that way fails for variable by variable
// (dotenv.Merge): changes that do not touch the same lines or variables merge;
// anything else stays a conflict for a person.
func MergeFile(key, base, ours, theirs string) (string, bool) {
	if !IsFileKey(key) {
		return "", false
	}
	decode := func(v string) (string, bool) {
		if len(v) > base64.StdEncoding.EncodedLen(MaxFileBytes) {
			return "", false
		}
		b, err := base64.StdEncoding.DecodeString(v)
		return string(b), err == nil && len(b) <= MaxFileBytes
	}
	b, okB := decode(base)
	o, okO := decode(ours)
	t, okT := decode(theirs)
	if !okB || !okO || !okT {
		return "", false
	}
	merged, ok := merge.Text(b, o, t)
	if !ok {
		// Two people adding a variable each at the end of a .env touch the
		// same place; read as variables, they do not conflict.
		var m []byte
		m, ok = dotenv.Merge([]byte(b), []byte(o), []byte(t))
		merged = string(m)
	}
	if !ok || len(merged) > MaxFileBytes {
		return "", false
	}
	return base64.StdEncoding.EncodeToString([]byte(merged)), true
}

// MergeKeepingOurs merges three versions of a key-value file (base64), taking
// ours wherever both sides changed something differently; ok is false when a
// version is not a key-value file.
func MergeKeepingOurs(base, ours, theirs string) (string, bool) {
	var parts [3][]byte
	for i, v := range []string{base, ours, theirs} {
		if len(v) > base64.StdEncoding.EncodedLen(MaxFileBytes) {
			return "", false
		}
		b, err := base64.StdEncoding.DecodeString(v)
		if err != nil || len(b) > MaxFileBytes {
			return "", false
		}
		parts[i] = b
	}
	merged, ok := dotenv.MergeKeepingOurs(parts[0], parts[1], parts[2])
	if !ok || len(merged) > MaxFileBytes {
		return "", false
	}
	return base64.StdEncoding.EncodeToString(merged), true
}
