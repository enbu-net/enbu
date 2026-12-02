package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/merge"
	"github.com/opencontainers/go-digest"
)

// KeyConflict is a key that concurrent edits changed differently. Nothing
// is chosen for the user: they pick one candidate, or give a new value.
type KeyConflict struct {
	Key string `json:"key"`
	// Path is the file the conflict is in, and Name the variable of that
	// key-value file, empty when the whole file is the conflict.
	Path       string              `json:"path"`
	Name       string              `json:"name"`
	Candidates []ConflictCandidate `json:"candidates"`
}

type ConflictCandidate struct {
	Value   string `json:"value"`
	Deleted bool   `json:"deleted"`
}

// ConflictSet is what a person looked at when deciding: the conflicted keys and
// the heads they were computed from. ResolveConflicts must be given the same
// Heads, so a value that appeared since is shown to the person rather than
// swept away by a choice made without seeing it.
type ConflictSet struct {
	Environment string `json:"environment"`
	// ID is a short name for Heads, for a person to repeat back when deciding.
	ID        string        `json:"id"`
	Heads     []string      `json:"heads"`
	Conflicts []KeyConflict `json:"conflicts"`
}

// ListConflicts returns the keys of env that are waiting for a decision.
func (a *App) ListConflicts(ctx context.Context, env string) (set *ConflictSet, err error) {
	defer apperr.NormalizeInto(&err)
	s, resolved, err := a.openEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	read, err := s.readResource(ctx, s.resource(resolved.Name), true)
	if IsNotFoundError(err) {
		return &ConflictSet{Environment: resolved.Name, Heads: []string{}, Conflicts: []KeyConflict{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return read.conflictSet(resolved.Name), nil
}

func (r *resourceRead) conflictSet(env string) *ConflictSet {
	heads := headNames(r.parents())
	return &ConflictSet{Environment: env, ID: conflictID(heads), Heads: heads, Conflicts: toKeyConflicts(r.conflicts, r.content.output())}
}

func conflictID(heads []string) string {
	sum := sha256.Sum256([]byte(strings.Join(heads, "\n")))
	return hex.EncodeToString(sum[:])[:12]
}

func headNames(heads []digest.Digest) []string {
	out := make([]string, len(heads))
	for i, h := range heads {
		out[i] = h.Encoded()
	}
	slices.Sort(out)
	return out
}

// ConflictChoice settles one conflicted key with a value, or by deleting it.
type ConflictChoice struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Delete bool   `json:"delete"`
}

// ResolveConflicts settles every conflicted key of env and publishes the result
// as a revision that merges all heads. Every conflict must be settled at once:
// a merge revision holds one value per key. seen is ConflictSet.Heads from the
// listing the choices were made from; if the heads are different now, nothing
// is published and the person looks again.
func (a *App) ResolveConflicts(ctx context.Context, env string, seen []string, choices []ConflictChoice) (err error) {
	defer apperr.NormalizeInto(&err)
	picked := make(map[string]merge.Choice, len(choices))
	for _, c := range choices {
		if _, dup := picked[c.Key]; dup {
			return apperr.New(apperr.CodeInvalidArgument, c.Key+" was decided twice", apperr.Params{paramKey: c.Key})
		}
		if err := checkFileChoice(c); err != nil {
			return err
		}
		picked[c.Key] = merge.Choice{Value: c.Value, Delete: c.Delete}
	}
	if len(seen) == 0 {
		return apperr.New(apperr.CodeInvalidArgument, "resolving needs the heads of the conflicts that were listed", nil)
	}
	slices.Sort(seen)
	return a.changeEnvironment(ctx, Env(env), writeRequest{op: OpResolve, choices: picked, seen: seen, change: func(envContent) error { return nil }})
}

// checkFileChoice refuses a value for a file that is not a file as enbu stores
// it. Every reader decodes every file of an environment, so one undecodable
// value would leave the environment unreadable for everyone. A deletion
// carries no value, which decodes as an empty file.
func checkFileChoice(c ConflictChoice) error {
	if !isFileKey(c.Key) {
		return nil
	}
	path := strings.TrimPrefix(c.Key, filePrefix)
	data, err := base64.StdEncoding.DecodeString(c.Value)
	if err != nil {
		return apperr.New(apperr.CodeInvalidArgument, fmt.Sprintf("the value chosen for file %s is not a file's stored content", strconv.QuoteToASCII(path)), apperr.Params{paramKey: c.Key})
	}
	if len(data) > MaxFileBytes {
		return fileTooLarge(path)
	}
	return nil
}

// toKeyConflicts are cs as a person reads them; output is the environment's
// own .env, whose variables are plain keys.
func toKeyConflicts(cs []merge.Conflict, output string) []KeyConflict {
	out := make([]KeyConflict, len(cs))
	for i, c := range cs {
		out[i] = KeyConflict{Key: c.Key, Path: output, Name: c.Key}
		if path, ok := strings.CutPrefix(c.Key, filePrefix); ok {
			out[i].Path, out[i].Name = path, ""
		} else if path, name, ok := splitVarKey(c.Key); ok {
			out[i].Path, out[i].Name = path, name
		}
		for _, v := range c.Candidates {
			out[i].Candidates = append(out[i].Candidates, ConflictCandidate{Value: v.Text, Deleted: v.Deleted})
		}
	}
	return out
}

func conflictError(cs []merge.Conflict) error {
	if len(cs) == 0 {
		return nil
	}
	keys := make([]string, len(cs))
	for i, c := range cs {
		keys[i] = displayKey(c.Key)
	}
	return apperr.New(apperr.CodeEditConflict, fmt.Sprintf("concurrent edits changed %s differently; choose a value with 'enbu resolve'", strings.Join(keys, ", ")),
		apperr.Params{"keys": apperr.List(keys)})
}
