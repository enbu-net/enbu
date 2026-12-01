package app

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/dotenv"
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

func checkTarget(target EnvironmentTarget) error {
	if target.WorkspaceID == "" || target.Environment == "" {
		return apperr.New(apperr.CodeInvalidArgument, "the workspace and environment on screen are required", nil)
	}
	return nil
}

// ImportDotenv adds every variable of a dotenv file to the captured target.
func (a *App) ImportDotenv(ctx context.Context, target EnvironmentTarget, content []byte, overwrite bool) (result *ImportResult, err error) {
	defer apperr.NormalizeInto(&err)
	if err := checkTarget(target); err != nil {
		return nil, err
	}
	secrets, err := dotenv.Parse(content)
	if err != nil {
		return nil, apperr.Wrap(apperr.CodeInvalidArgument, "not a valid dotenv file (save it as UTF-8)", err, nil)
	}
	return a.importSecrets(ctx, target.Environment, secrets, overwrite, &target)
}

// ImportSecrets adds every key of secrets to env in one signed state. A key
// that already exists with the same value is left alone; one with another
// value is refused unless overwrite is set, so an import never changes a
// secret nobody meant to change.
func (a *App) ImportSecrets(ctx context.Context, env string, secrets map[string]string, overwrite bool) (result *ImportResult, err error) {
	defer apperr.NormalizeInto(&err)
	return a.importSecrets(ctx, env, secrets, overwrite, nil)
}

func (a *App) importSecrets(ctx context.Context, env string, secrets map[string]string, overwrite bool, expected *EnvironmentTarget) (*ImportResult, error) {
	if len(secrets) == 0 {
		return nil, apperr.New(apperr.CodeInvalidArgument, "nothing to import", nil)
	}
	for _, key := range slices.Sorted(maps.Keys(secrets)) {
		if err := validateSecretName(key); err != nil {
			return nil, err
		}
	}
	s, resolved, reopen, err := a.openTarget(ctx, env, expected)
	if err != nil {
		return nil, err
	}
	result := &ImportResult{Environment: resolved.Name, Added: []string{}, Updated: []string{}, Unchanged: []string{}}
	path := resolved.Output
	err = a.changeResource(ctx, s, reopen, s.resource(resolved.Name), opImport, nil, nil, nil, func(content map[string]string) error {
		return editVariables(content, path, func(doc *dotenv.Document) error {
			return importInto(doc, secrets, overwrite, result)
		})
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(result.Added)
	sort.Strings(result.Updated)
	sort.Strings(result.Unchanged)
	return result, nil
}

// importInto sets secrets in doc, refusing to change a variable to another
// value unless overwrite is set.
func importInto(doc *dotenv.Document, secrets map[string]string, overwrite bool, result *ImportResult) error {
	current := doc.Values()
	{
		result.Added, result.Updated, result.Unchanged = result.Added[:0], result.Updated[:0], result.Unchanged[:0]
		var conflicts []string
		for key, value := range secrets {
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
				return apperr.New(apperr.CodeImportConflict, "import conflicts", apperr.Params{"count": fmt.Sprint(len(conflicts)), "keys": strings.Join(conflicts, ", ")})
			}
			return apperr.New(apperr.CodeSecretExists,
				fmt.Sprintf("%d secret(s) already exist with another value (use --overwrite to replace them): %s", len(conflicts), strings.Join(conflicts, ", ")),
				apperr.Params{"key": strings.Join(conflicts, ", ")})
		}
		if len(result.Added)+len(result.Updated) == 0 {
			return errNoChange
		}
		for _, key := range slices.Sorted(maps.Keys(secrets)) {
			if err := doc.Set(key, secrets[key]); err != nil {
				return err
			}
		}
		return nil
	}
}
