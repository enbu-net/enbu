package cli

import "context"

type deleteTestTokenProvider struct{}

func (*deleteTestTokenProvider) LoadToken() (string, string, error) { return "token", "alice", nil }

type deleteTestRepoDetector struct{}

func (*deleteTestRepoDetector) LoadRepo(context.Context, string) (string, string, error) {
	return "owner", "repo", nil
}
