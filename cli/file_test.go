package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func run(t *testing.T, a *app.App, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runOn(t, a, false, in, args...)
}

// runAtTerminal is run with a person at a terminal answering in.
func runAtTerminal(t *testing.T, a *app.App, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return runOn(t, a, true, in, args...)
}

func runOn(t *testing.T, a *app.App, tty bool, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := New("test", a, Process{Dir: a.RepositoryDir})
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetIn(strings.NewReader(in))
	if tty {
		cmd.SetIn(ttyReader{strings.NewReader(in)})
		cmd.SetErr(ttyWriter{&errOut})
	}
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// withTerminal makes the prompts believe stdio is a terminal and answers them.
func withTerminal(t *testing.T, answer string) func(*cobra.Command) {
	t.Helper()
	return func(c *cobra.Command) {
		c.SetIn(ttyReader{strings.NewReader(answer)})
		c.SetErr(ttyWriter{c.ErrOrStderr()})
	}
}

// ttyReader and ttyWriter stand in for a terminal's input and output.
type ttyReader struct{ io.Reader }

func (ttyReader) IsTerminal() bool { return true }

type ttyWriter struct{ io.Writer }

func (ttyWriter) IsTerminal() bool { return true }

func TestPullPromptsBeforeSavingNewFiles(t *testing.T) {
	t.Parallel()
	const body = "KEY=private-canary\n"
	a, _, _ := artifactRunProject(t, artifactRunInput(1, ".env", body))
	path := filepath.Join(a.RepositoryDir, ".env")
	for _, answer := range []string{"\n", "n\n", "yes\n"} {
		out, prompt, err := runAtTerminal(t, a, answer, "pull")
		if err != nil || !strings.Contains(prompt, ".env") || strings.Contains(out+prompt, "private-canary") {
			t.Fatal("expected a prompt naming only the pending path", err)
		}
		got, err := os.ReadFile(path)
		if answer == "yes\n" {
			if err != nil || string(got) != body {
				t.Fatal("approved file missing or changed", err)
			}
		} else if !os.IsNotExist(err) {
			t.Fatal("saved a new file without consent", err)
		}
	}
}
