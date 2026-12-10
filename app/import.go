package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/environment"
)

// ImportResult names what one import did to an environment.
type ImportResult struct {
	Environment string   `json:"environment"`
	Added       []string `json:"added"`
	Updated     []string `json:"updated"`
	Unchanged   []string `json:"unchanged"`
}

// EnvironmentTarget identifies an environment lineage in a workspace.
type EnvironmentTarget struct {
	WorkspaceID string `json:"workspace_id"`
	Environment string `json:"environment"`
	Incarnation string `json:"incarnation"`
}

// ImportVariables adds every variable of vars to target in one signed state. A key
// that already exists with the same value is left alone; one with another
// value is refused unless overwrite is set, so an import never changes a
// secret nobody meant to change.
func (a *App) ImportVariables(ctx context.Context, target EnvironmentTarget, vars map[string]string, overwrite bool) (result *ImportResult, err error) {
	defer apperr.NormalizeInto(&err)
	if len(vars) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "nothing to import", nil)
	}
	for _, key := range slices.Sorted(maps.Keys(vars)) {
		if err := validateVariableName(key); err != nil {
			return nil, err
		}
	}
	s, resolved, reopen, err := a.openTarget(ctx, target)
	if err != nil {
		return nil, err
	}
	result = &ImportResult{Environment: resolved.Name, Added: []string{}, Updated: []string{}, Unchanged: []string{}}
	_, err = a.changeResource(ctx, s, reopen, writeRequest{resource: s.resource(resolved.Name), op: OpImport, change: func(content environment.Content) error {
		return content.EditVariables(fileIn(content, resolved.Output, resolved.Output), func(doc *dotenv.Document) error {
			return importInto(doc, vars, overwrite, result)
		})
	}})
	if err != nil {
		return nil, err
	}
	sort.Strings(result.Added)
	sort.Strings(result.Updated)
	sort.Strings(result.Unchanged)
	return result, nil
}

// importInto sets vars in doc, refusing to change a variable to another
// value unless overwrite is set.
func importInto(doc *dotenv.Document, vars map[string]string, overwrite bool, result *ImportResult) error {
	current := doc.Values()
	{
		result.Added, result.Updated, result.Unchanged = result.Added[:0], result.Updated[:0], result.Unchanged[:0]
		var conflicts []string
		for key, value := range vars {
			old, exists := current[key]
			switch {
			case !exists:
				result.Added = append(result.Added, key)
			case old == value:
				result.Unchanged = append(result.Unchanged, key)
			case overwrite:
				result.Updated = append(result.Updated, key)
			default:
				conflicts = append(conflicts, key)
			}
		}
		if len(conflicts) > 0 {
			sort.Strings(conflicts)
			if len(conflicts) > 1 {
				return apperr.New(apperr.CodeImportConflict, "import conflicts", apperr.Params{"count": strconv.Itoa(len(conflicts)), "keys": apperr.List(conflicts)})
			}
			return apperr.New(apperr.CodeVariableExists,
				fmt.Sprintf("%d secret(s) already exist with another value (use --overwrite to replace them): %s", len(conflicts), strings.Join(conflicts, ", ")),
				apperr.Params{paramKey: apperr.List(conflicts)})
		}
		if len(result.Added)+len(result.Updated) == 0 {
			return errNoChange
		}
		for _, key := range slices.Sorted(maps.Keys(vars)) {
			if err := doc.Set(key, vars[key]); err != nil {
				return err
			}
		}
		return nil
	}
}
