package desktop

import (
	"log/slog"
	"sort"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
)

type SecretsResponse struct {
	Environment string       `json:"environment"`
	Secrets     []SecretItem `json:"secrets"`
}

type WorkspaceResponse struct {
	WorkspaceID  string        `json:"workspace_id"`
	Environments []app.EnvInfo `json:"environments"`
	// HiddenEnvironments counts the environments this device may not read.
	HiddenEnvironments int              `json:"hidden_environments"`
	Secrets            SecretsResponse  `json:"secrets"`
	Conflicts          *app.ConflictSet `json:"conflicts"`
}

func (s *Service) GetWorkspace(repoPath string) (WorkspaceResponse, error) {
	return withRepoResult(s, func(a *app.App) (WorkspaceResponse, error) {
		if !s.matchesSelectedRepository(repoPath) || a.RepositoryDir != repoPath {
			return WorkspaceResponse{}, errRepositoryChanged()
		}
		snapshot, err := a.ReadWorkspace(s.context())
		if err != nil {
			return WorkspaceResponse{}, err
		}
		return WorkspaceResponse{
			WorkspaceID:        snapshot.WorkspaceID,
			Environments:       snapshot.Environments,
			HiddenEnvironments: snapshot.HiddenEnvironments,
			Secrets:            SecretsResponse{Environment: snapshot.Environment, Secrets: secretItems(snapshot.Secrets)},
			Conflicts:          snapshot.Conflicts,
		}, nil
	})
}

type SecretItem struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func (s *Service) ListMembers() ([]app.MemberInfo, error) {
	return withRepoResult(s, func(a *app.App) ([]app.MemberInfo, error) { return a.ListMembers(s.context()) })
}

func (s *Service) ListJoinRequests() ([]app.JoinRequestInfo, error) {
	return withRepoResult(s, func(a *app.App) ([]app.JoinRequestInfo, error) { return a.ListJoinRequests(s.context()) })
}

// ApproveMember is called after the admin has compared the device's
// fingerprint with the person who owns it.
//
// name is what the admin calls the member, "" for the name the device asked
// under.
func (s *Service) ApproveMember(deviceID, name string) error {
	return s.withRepo(func(a *app.App) error { return a.ApproveMember(s.context(), deviceID, name) })
}

func (s *Service) RemoveMember(deviceID string) error {
	return s.withRepo(func(a *app.App) error { return a.RemoveMember(s.context(), deviceID) })
}

// ChangeStorage migrates verified history before updating the shared configuration.
func (s *Service) ChangeStorage(storageURL string) error {
	return s.withRepo(func(a *app.App) error { return a.ChangeStorage(s.context(), storageURL) })
}

// SuggestStorage is the storage Initialize founds a workspace in when given
// none: GHCR beside the GitHub origin, or under the signed-in account.
func (s *Service) SuggestStorage() (string, error) {
	return withRepoResult(s, func(a *app.App) (string, error) { return a.DefaultStorageURL(s.context()) })
}

// InviteCode is the line an admin sends a new member: the workspace's
// enbu.toml, which they open with AcceptInvite.
func (s *Service) InviteCode() (string, error) {
	return withRepoResult(s, func(a *app.App) (string, error) { return a.InviteCode() })
}

// AcceptInvite writes the enbu.toml of an invite code into the selected
// folder, so Initialize then joins that workspace.
func (s *Service) AcceptInvite(code string) error {
	return s.withRepo(func(a *app.App) error { return a.AcceptInvite(s.context(), code) })
}

// SuggestDeviceName is the name Initialize gives this device when it is
// given none.
func (s *Service) SuggestDeviceName() string {
	return app.DefaultDeviceName()
}

// Initialize sets this device up in the selected repository, as `enbu init`
// does. It founds a workspace at the storage URL, or at SuggestStorage's when
// storage is empty; with an enbu.toml anchored to an existing Control it joins
// that workspace, and storage must be empty. acceptNewGenesis is
// `--accept-new-genesis`, and name is `--name`: what admins see for this
// device, SuggestDeviceName's when empty.
func (s *Service) Initialize(storage string, acceptNewGenesis bool, name string) (app.InitResult, error) {
	return withRepoResult(s, func(a *app.App) (app.InitResult, error) {
		opts := app.InitOptions{AcceptNewGenesis: acceptNewGenesis, Name: name}
		if storage != "" {
			if cfg, err := config.LoadProjectFrom(a.RepositoryDir); err == nil && cfg.ControlGenesis != "" {
				return app.InitResult{}, apperr.New(apperr.CodeInvalidArgument, "enbu.toml already names the storage", nil)
			}
			opts.Storage = &storage
		}
		result, err := a.InitializeRepository(s.context(), opts)
		if err != nil {
			return app.InitResult{}, err
		}
		for _, warning := range result.Warnings {
			slog.Warn("initialize", "warning", warning)
		}
		return *result, nil
	})
}

func (s *Service) ListEnvironments() ([]app.EnvInfo, error) {
	return withRepoResult(s, func(a *app.App) ([]app.EnvInfo, error) { return a.ListEnvironments(s.context()) })
}

func (s *Service) CreateEnvironment(name string) error {
	return s.withRepo(func(a *app.App) error { return a.CreateEnvironment(s.context(), name) })
}

func (s *Service) SwitchEnvironment(name string) error {
	return s.withRepo(func(a *app.App) error { return a.SwitchEnvironment(s.context(), name) })
}

func (s *Service) RenameEnvironment(name, newName string) error {
	return s.withRepo(func(a *app.App) error { return a.RenameEnvironment(s.context(), name, newName) })
}

// DeleteEnvironment takes an environment off the list, keeping its revisions;
// the result names the incarnation PurgeIncarnation deletes them by later.
// With purge its stored revisions are deleted instead (admin only).
func (s *Service) DeleteEnvironment(name string, purge bool) (app.EnvironmentDeletion, error) {
	return withRepoResult(s, func(a *app.App) (app.EnvironmentDeletion, error) {
		return a.DeleteEnvironment(s.context(), name, purge)
	})
}

// PurgeIncarnation deletes the stored revisions of an environment deleted
// without purging them (admin only), and returns how many it deleted.
func (s *Service) PurgeIncarnation(incarnation string) (int, error) {
	return withRepoResult(s, func(a *app.App) (int, error) {
		return a.PurgeIncarnation(s.context(), incarnation)
	})
}

func (s *Service) ListSecrets(env string) (SecretsResponse, error) {
	return withRepoResult(s, func(a *app.App) (SecretsResponse, error) {
		if env == "" {
			// Name the environment first, so a switch meanwhile cannot pair
			// its name with another environment's values.
			current, err := a.CurrentEnvironment(s.context())
			if err != nil {
				return SecretsResponse{}, err
			}
			env = current
		}
		secrets, err := a.ListSecrets(s.context(), env)
		if err != nil {
			return SecretsResponse{}, err
		}
		return SecretsResponse{Environment: env, Secrets: secretItems(secrets)}, nil
	})
}

func secretItems(secrets map[string]string) []SecretItem {
	keys := make([]string, 0, len(secrets))
	for key := range secrets {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	items := make([]SecretItem, 0, len(keys))
	for _, key := range keys {
		items = append(items, SecretItem{Key: key, Value: secrets[key]})
	}
	return items
}

// AddSecret, EditSecret and DeleteSecret change the repository and environment
// the frontend showed, named by repoPath and target. If the selected repository
// or the environment's incarnation changed since, they write nothing and fail
// with CodeConflict, so a screen left over from a switch cannot write elsewhere.
func (s *Service) AddSecret(repoPath string, target app.EnvironmentTarget, key, value string) error {
	return s.withRepo(s.onShownRepo(repoPath, func(a *app.App) error {
		if err := requireShown(target); err != nil {
			return err
		}
		return a.AddSecret(s.context(), target, key, value)
	}))
}

func (s *Service) EditSecret(repoPath string, target app.EnvironmentTarget, key, value string) error {
	return s.withRepo(s.onShownRepo(repoPath, func(a *app.App) error {
		if err := requireShown(target); err != nil {
			return err
		}
		return a.EditSecret(s.context(), target, key, value)
	}))
}

func (s *Service) DeleteSecret(repoPath string, target app.EnvironmentTarget, key string) error {
	return s.withRepo(s.onShownRepo(repoPath, func(a *app.App) error {
		if err := requireShown(target); err != nil {
			return err
		}
		return a.DeleteSecret(s.context(), target, key)
	}))
}

// PullFiles writes the environment's secrets to its output file and its
// files into the folder. With replace the file's current content is dropped,
// including a file enbu cannot read (output_unreadable), which a pull
// otherwise refuses to overwrite, and files enbu did not write are replaced.
// confirm are the new file paths (WrittenFile.Files.Pending of an earlier
// pull) the person agreed to save, and replaceFiles the files in the way
// (WrittenFile.Files.Blocked) they agreed to have replaced.
func (s *Service) PullFiles(env string, replace bool, confirm, replaceFiles []string) (app.WrittenFile, error) {
	return withRepoResult(s, func(a *app.App) (app.WrittenFile, error) {
		written, err := a.PullToFolder(s.context(), env, app.PullOptions{Replace: replace, Confirm: confirm, ReplaceFiles: replaceFiles})
		if err != nil {
			return app.WrittenFile{}, err
		}
		return *written, nil
	})
}

func (s *Service) ListConflicts(env string) (app.ConflictSet, error) {
	return withRepoResult(s, func(a *app.App) (app.ConflictSet, error) {
		set, err := a.ListConflicts(s.context(), env)
		if err != nil {
			return app.ConflictSet{}, err
		}
		return *set, nil
	})
}

// ResolveConflicts publishes a decision for every conflicted key. heads are the
// ConflictSet.Heads the person decided from; if anyone wrote since, nothing is
// published and the call fails with CodeConflict.
func (s *Service) ResolveConflicts(env string, heads []string, choices []app.ConflictChoice) error {
	return s.withRepo(func(a *app.App) error { return a.ResolveConflicts(s.context(), env, heads, choices) })
}

func (s *Service) ListHistory(env string) ([]app.HistoryEntry, error) {
	return withRepoResult(s, func(a *app.App) ([]app.HistoryEntry, error) { return a.ListHistory(s.context(), env) })
}

// ExposedValues lists the values of env, as they are now, that a device which
// lost access to env could read before.
func (s *Service) ExposedValues(env string) ([]app.ExposedValue, error) {
	return withRepoResult(s, func(a *app.App) ([]app.ExposedValue, error) {
		values, err := a.ExposedValues(s.context(), env)
		if values == nil {
			values = []app.ExposedValue{}
		}
		return values, err
	})
}

func (s *Service) DiffHistory(env string, from, to int) (app.Diff, error) {
	return withRepoResult(s, func(a *app.App) (app.Diff, error) {
		diff, err := a.DiffHistory(s.context(), env, from, to)
		if err != nil {
			return app.Diff{}, err
		}
		return *diff, nil
	})
}

func (s *Service) RestoreHistory(repoPath string, target app.EnvironmentTarget, tag string) error {
	return s.withRepo(s.onShownRepo(repoPath, func(a *app.App) error { return a.RestoreHistoryRevision(s.context(), target, tag) }))
}

func (s *Service) ReviewRemovedRevision(resource, revision, baseline string) (app.RemovalReview, error) {
	return withRepoResult(s, func(a *app.App) (app.RemovalReview, error) {
		review, err := a.ReviewRemovedRevision(s.context(), resource, revision, baseline)
		if err != nil {
			return app.RemovalReview{}, err
		}
		return *review, nil
	})
}

// ListRoles returns the roles the workspace policy declares, for the pickers.
func (s *Service) ListRoles() ([]app.RoleInfo, error) {
	return withRepoResult(s, func(a *app.App) ([]app.RoleInfo, error) { return a.ListRoles(s.context()) })
}

// SetRole gives a member a role, for one environment when env names it, or
// takes it away. The workspace policy decides who may.
func (s *Service) SetRole(deviceID, role, env string, on bool) error {
	return s.withRepo(func(a *app.App) error { return a.SetRole(s.context(), deviceID, role, env, on) })
}

// RestrictEnvironment lets only an environment's viewers and editors read
// it, making this device its editor, or opens it to every member again.
func (s *Service) RestrictEnvironment(name string, restricted bool) error {
	return s.withRepo(func(a *app.App) error { return a.RestrictEnvironment(s.context(), name, restricted) })
}
