package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/auth"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/spf13/cobra"
)

func TestJSONMetadataCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		key  string
		want string
	}{
		{name: "root", args: []string{"--json"}, key: "command", want: "enbu"},
		{name: "root help", args: []string{"--help", "--json"}, key: "command", want: "enbu"},
		{name: "auth help", args: []string{"auth", "--json"}, key: "command", want: "enbu auth"},
		{name: "history help", args: []string{"history", "--help", "--json"}, key: "command", want: "enbu history"},
		{name: "help command", args: []string{"help", "add", "--json"}, key: "command", want: "enbu add"},
		{name: "version", args: []string{"--version", "--json"}, key: "version", want: "test-version"},
		{name: "completion", args: []string{"completion", "bash", "--json"}, key: "shell", want: "bash"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			envelope := executeJSON(t, NewWithApp("test-version", &app.App{DataDir: t.TempDir()}), tt.args...)
			data := objectField(t, envelope, "data")
			if got := stringField(t, data, tt.key); got != tt.want {
				t.Fatalf("%s = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}

func TestRootWithoutSubcommandPrintsHelp(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(stdout.String(), "Usage:") || !strings.Contains(stdout.String(), "Available Commands:") {
		t.Fatalf("stdout = %q, want root help", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestJSONExecutionErrorsUseOneStdoutObject(t *testing.T) {
	t.Parallel()
	tests := [][]string{
		{"unknown", "--json"},
		{"--unknown", "--json"},
		{"--json=invalid"},
		{"add", "--json"},
		{"pull", "--json", "--stdout"},
	}

	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()

			envelope, err := executeJSONResult(t, NewWithApp("test", &app.App{DataDir: t.TempDir()}), args...)
			if err == nil {
				t.Fatal("execution unexpectedly succeeded")
			}
			if ok, _ := envelope["ok"].(bool); ok {
				t.Fatalf("response unexpectedly succeeded: %#v", envelope)
			}
			errorData := objectField(t, envelope, "error")
			if stringField(t, errorData, "message") == "" {
				t.Fatal("empty error message")
			}
			if stringField(t, errorData, "code") == "" {
				t.Fatal("empty error code")
			}
			if _, ok := errorData["params"].(map[string]any); !ok {
				t.Fatalf("params = %#v, want object", errorData["params"])
			}
		})
	}
}

func TestRenderExecutionErrorHonorsOptionTerminator(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)

	RenderExecutionError(cmd, errors.New("failed"), []string{"add", "KEY", "--", "--json"}, false)

	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if got := stderr.String(); got != "Error: An unexpected error occurred.\n" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestRenderExecutionErrorSkipsOptionValues(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)

	// --env consumes the next argument as its value; --json is that value, not a flag
	RenderExecutionError(cmd, errors.New("failed"), []string{"add", "KEY", "VALUE", "--env", "--json"}, false)

	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty (--json was a value for --env, not a flag)", stdout.String())
	}
	if got := stderr.String(); got != "Error: An unexpected error occurred.\n" {
		t.Fatalf("stderr = %q", got)
	}
}

func TestJSONUserInputErrorsAreInvalidArguments(t *testing.T) {
	t.Parallel()
	tests := []struct {
		args []string
		code apperr.Code
	}{
		{[]string{"history", "diff", "nope", "1", "--json"}, apperr.CodeInvalidArgument},
		{[]string{"history", "restore", "nope", "--json"}, apperr.CodeInvalidArgument},
		{[]string{"completion", "nope", "--json"}, apperr.CodeInvalidArgument},
		{[]string{"switch", "--delete", "--json"}, apperr.CodeInvalidArgument},
		{[]string{"switch", "--move", "old", "--json"}, apperr.CodeInvalidArgument},
		{[]string{"pull", "--stdout", "--json"}, apperr.CodeInvalidArgument},
		{[]string{"add", "--json"}, apperr.CodeUsageInvalid},
		{[]string{"rm", "--json"}, apperr.CodeUsageInvalid},
		{[]string{"auth", "login", "--device", "--json"}, apperr.CodeFlagUnknown},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()

			envelope, err := executeJSONResult(t, NewWithApp("test", &app.App{DataDir: t.TempDir()}), tt.args...)
			if !apperr.Is(err, tt.code) {
				t.Fatalf("error = %v, want %s", err, tt.code)
			}
			if got := apperr.ExitCode(err); got != 2 {
				t.Fatalf("exit code = %d, want 2", got)
			}
			errorData := objectField(t, envelope, "error")
			if got := stringField(t, errorData, "code"); got != string(tt.code) {
				t.Fatalf("code = %q, want %q", got, tt.code)
			}
		})
	}
}

// TestCommandLineMistakes checks that a mistyped command, a missing argument
// or a bad flag says what is wrong, and that no message repeats a value that
// was typed: it may be a secret given in the wrong place.
func TestCommandLineMistakes(t *testing.T) {
	t.Parallel()
	const secret = "sk-live-0123456789"
	tests := []struct {
		args []string
		want string
	}{
		{[]string{secret}, "Error: There is no such command. Run 'enbu --help' to see the commands.\n"},
		{[]string{"pul"}, "Error: There is no such command. Did you mean 'enbu pull'?\n"},
		{[]string{"member", "aprove"}, "Error: There is no such command. Did you mean 'enbu member approve'?\n"},
		{[]string{"member", secret}, "Error: There is no such command. Run 'enbu member --help' to see the commands.\n"},
		{[]string{"add"}, "Error: The arguments do not fit this command. Usage: enbu add PATH... [flags]\n"},
		{[]string{"status", secret}, "Error: The arguments do not fit this command. Usage: enbu status [flags]\n"},
		{[]string{"pull", "--" + secret + "=" + secret}, "Error: enbu pull has no such option. Run 'enbu pull --help' to see its options.\n"},
		{[]string{"pull", "-x" + secret}, "Error: enbu pull has no such option. Run 'enbu pull --help' to see its options.\n"},
		{[]string{"pull", "--env"}, "Error: Option --env needs a valid value. Run 'enbu pull --help' for details.\n"},
		{[]string{"pull", "--replace=" + secret}, "Error: Option --replace needs a valid value. Run 'enbu pull --help' for details.\n"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			t.Parallel()

			cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if err == nil {
				t.Fatal("Execute succeeded")
			}
			if got := apperr.ExitCode(err); got != 2 {
				t.Fatalf("exit code = %d, want 2", got)
			}
			RenderExecutionError(cmd, err, tt.args, false)
			if got := stderr.String(); got != tt.want {
				t.Fatalf("stderr = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCompletionNoDescriptions(t *testing.T) {
	t.Parallel()
	generate := func(t *testing.T, shell string, noDescriptions bool) string {
		t.Helper()
		cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
		var stdout, stderr bytes.Buffer
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		args := []string{"completion", shell}
		if noDescriptions {
			args = append(args, "--no-descriptions")
		}
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("completion %s: %v", shell, err)
		}
		if stderr.Len() != 0 {
			t.Fatalf("completion %s stderr = %q", shell, stderr.String())
		}
		if stdout.Len() == 0 {
			t.Fatalf("completion %s produced no output", shell)
		}
		return stdout.String()
	}

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		t.Run(shell, func(t *testing.T) {
			t.Parallel()

			withDescriptions := generate(t, shell, false)
			withoutDescriptions := generate(t, shell, true)
			if withDescriptions == withoutDescriptions {
				t.Fatalf("completion %s ignored --no-descriptions", shell)
			}
		})
	}
}

func TestJSONAuthLoginEmitsOnlyFinalResult(t *testing.T) {
	t.Parallel()
	// The device code goes to stderr; stdout holds only the JSON envelope.
	login := newAuthLoginCommandWithDeps(authLoginDeps{login: func(context.Context, auth.DevicePrompter) (*auth.StoredToken, error) {
		return &auth.StoredToken{Username: "octo"}, nil
	}})
	root := jsonTestRoot(login)
	envelope := executeJSON(t, root, "login", "--json")
	data := objectField(t, envelope, "data")
	if got := stringField(t, data, "username"); got != "octo" {
		t.Fatalf("username = %q", got)
	}
}

func TestJSONAuthLogout(t *testing.T) {
	t.Parallel()
	called := false
	logout := newAuthLogoutCommandWithDelete(func(login string) error {
		called = login == ""
		return nil
	})
	envelope := executeJSON(t, jsonTestRoot(logout), "logout", "--json")
	if !called {
		t.Fatal("token delete was not called")
	}
	data := objectField(t, envelope, "data")
	if loggedOut, _ := data["logged_out"].(bool); !loggedOut {
		t.Fatalf("logged_out = %#v", data["logged_out"])
	}
}

func TestJSONAuthStatus(t *testing.T) {
	t.Parallel()
	dir := tempRepository(t)
	keyPair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	a := &app.App{DataDir: t.TempDir(), RepoDetector: apptest.Repo("owner", "repo"), RepositoryDir: dir}
	status := newAuthStatusCommandWithDeps(a, authStatusDeps{
		loadToken: func() (*auth.StoredToken, error) {
			return &auth.StoredToken{Username: "octo"}, nil
		},
		accounts: func() ([]string, string, error) {
			return []string{"octo-work", "octo"}, "octo", nil
		},
		identityInfo: func(ctx context.Context) (identity.PublicInfo, error) {
			return (&apptest.Identities{Age: keyPair.Identity}).Info(ctx, "")
		},
	})
	envelope := executeJSON(t, jsonTestRoot(status), "status", "--json")
	data := objectField(t, envelope, "data")
	if authenticated, _ := data["authenticated"].(bool); !authenticated {
		t.Fatalf("authenticated = %#v", data["authenticated"])
	}
	if got := stringField(t, data, "username"); got != "octo" {
		t.Fatalf("username = %q", got)
	}
	if got, _ := data["accounts"].([]any); len(got) != 2 || got[0] != "octo-work" || got[1] != "octo" {
		t.Fatalf("accounts = %#v", data["accounts"])
	}
}

func TestEncodeJSONEscapesAsJSONWithoutHTMLEscaping(t *testing.T) {
	t.Parallel()
	var output bytes.Buffer
	if err := encodeJSON(&output, successEnvelope{
		OK:       true,
		Data:     map[string]string{"value": "<tag>\n\"quoted\""},
		Warnings: []string{},
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), `\u003c`) {
		t.Fatalf("HTML escaped output: %s", output.String())
	}
	assertOneJSONObject(t, output.String())
}

func jsonTestRoot(commands ...*cobra.Command) *cobra.Command {
	root := &cobra.Command{Use: "enbu", SilenceErrors: true, SilenceUsage: true}
	root.PersistentFlags().Bool("json", false, "Output one JSON response")
	root.AddCommand(commands...)
	return root
}

func executeJSON(t *testing.T, cmd *cobra.Command, args ...string) map[string]any {
	t.Helper()
	result, err := executeJSONResult(t, cmd, args...)
	if err != nil {
		t.Fatalf("unexpected execution error: %v", err)
	}
	return result
}

func executeJSONResult(t *testing.T, cmd *cobra.Command, args ...string) (map[string]any, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	if err != nil {
		RenderExecutionError(cmd, err, args, false)
	}
	if stderr.Len() != 0 {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
	result := assertOneJSONObject(t, stdout.String())
	if ok, _ := result["ok"].(bool); ok {
		warnings, valid := result["warnings"].([]any)
		if !valid || warnings == nil {
			t.Fatalf("warnings = %#v, want an array", result["warnings"])
		}
	}
	return result, err
}

func assertOneJSONObject(t *testing.T, output string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(output))
	var result map[string]any
	if err := decoder.Decode(&result); err != nil {
		t.Fatalf("invalid JSON %q: %v", output, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		t.Fatalf("output contains more than one JSON value: %q", output)
	}
	return result
}

func objectField(t *testing.T, object map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := object[key].(map[string]any)
	if !ok {
		t.Fatalf("%s is %T, want object", key, object[key])
	}
	return value
}

func stringField(t *testing.T, object map[string]any, key string) string {
	t.Helper()
	value, ok := object[key].(string)
	if !ok {
		t.Fatalf("%s is %T, want string", key, object[key])
	}
	return value
}

func TestOrdinaryJSONErrorDoesNotLog(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
	var out, stderr bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	RenderExecutionError(cmd, invalidArgument("bad input", nil), []string{"--json"}, false)
	if stderr.Len() != 0 {
		t.Fatal(stderr.String())
	}
}

func TestHelpShowsBooleanFlagsAsSwitches(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"init", "--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	help := stdout.String()
	if strings.Contains(help, "[=true|false]") {
		t.Fatalf("help still spells booleans with [=true|false]:\n%s", help)
	}
	for _, want := range []string{
		"      --accept-new-genesis   Trust",
		"  -h, --help                 help for init",
		"      --storage string       Storage URL",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("help lacks aligned line %q:\n%s", want, help)
		}
	}
}

func TestPlainBoolFlagsKeepsContinuationLines(t *testing.T) {
	t.Parallel()
	in := "  -y, --yes[=true|false]   Skip it\n      --name string       A name\n                          that goes on\n"
	want := "  -y, --yes           Skip it\n      --name string   A name\n                      that goes on\n"
	if got := plainBoolFlags(in); got != want {
		t.Fatalf("plainBoolFlags =\n%q\nwant\n%q", got, want)
	}
}

// TestStorageOverrideOnlyOnInit: other commands read storage from enbu.toml
// alone, so a mistyped or pasted --storage cannot point one run elsewhere.
func TestStorageOverrideOnlyOnInit(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"pull", "--storage", "oci://example.com/x"}, {"member", "list", "--storage", "oci://example.com/x"}} {
		_, err := executeJSONResult(t, NewWithApp("test", &app.App{DataDir: t.TempDir()}), append(args, "--json")...)
		if !apperr.Is(err, apperr.CodeFlagUnknown) {
			t.Fatalf("%v: error = %v, want flag_unknown", args, err)
		}
	}
}

func TestIdentityCreateIsHidden(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir()})
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetArgs([]string{"identity", "--help"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "create") {
		t.Fatalf("identity help lists create:\n%s", stdout.String())
	}
}
