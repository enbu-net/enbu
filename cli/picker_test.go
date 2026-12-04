package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestPickReadsANumber(t *testing.T) {
	t.Parallel()
	items := []pickerItem{{Label: "alpha", Detail: "first"}, {Label: "beta"}}
	for name, tc := range map[string]struct {
		answer string
		want   int
		err    error
	}{
		"first":          {answer: "1\n", want: 0},
		"second":         {answer: " 2 \n", want: 1},
		"retry":          {answer: "9\nx\n2\n", want: 1},
		"empty cancels":  {answer: "\n", want: -1, err: errPickerCancelled},
		"end of input":   {answer: "", want: -1, err: errPickerCancelled},
		"no final break": {answer: "2", want: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetIn(strings.NewReader(tc.answer))
			cmd.SetErr(&out)
			got, err := pick(cmd, "Choose", items)
			if got != tc.want || !errors.Is(err, tc.err) {
				t.Fatalf("pick = %d, %v", got, err)
			}
			if !strings.Contains(out.String(), "  1) alpha  first\n  2) beta\n") {
				t.Fatalf("list = %q", out.String())
			}
		})
	}
	if _, err := pick(&cobra.Command{}, "Choose", nil); err == nil {
		t.Fatal("picked from nothing")
	}
}

func TestPickLeavesTheNextAnswerForTheNextPrompt(t *testing.T) {
	t.Parallel()
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader("2\ny\n"))
	cmd.SetErr(&bytes.Buffer{})
	if got, err := pick(cmd, "Choose", []pickerItem{{Label: "a"}, {Label: "b"}}); got != 1 || err != nil {
		t.Fatalf("pick = %d, %v", got, err)
	}
	if ok, err := confirm(cmd, "Sure?"); !ok || err != nil {
		t.Fatalf("confirm lost its answer: %v, %v", ok, err)
	}
}

func TestPickEndsOnInterrupt(t *testing.T) {
	t.Parallel()
	in, _ := io.Pipe() // a terminal with nobody typing
	ctx, cancel := context.WithCancel(t.Context())
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	cmd.SetIn(in)
	cmd.SetErr(&bytes.Buffer{})
	done := make(chan error, 1)
	go func() {
		_, err := pick(cmd, "Choose", []pickerItem{{Label: "a"}, {Label: "b"}})
		done <- err
	}()
	cancel()
	if err := <-done; !errors.Is(err, errPickerCancelled) {
		t.Fatalf("pick after interrupt = %v", err)
	}
	if ok, err := confirm(cmd, "Sure?"); ok || err != nil {
		t.Fatalf("confirm after interrupt = %v, %v", ok, err)
	}
}
