package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/app"
	"github.com/spf13/cobra"
)

func TestPrintSetAsideNamesTheRevisionAndHowToReviewIt(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	printSetAside(cmd, []app.SetAsideRevision{{
		Revision:  "sha384:abc",
		Timestamp: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		Author:    "bob-laptop",
		By:        "alice-desktop",
	}})
	got := out.String()
	for _, want := range []string{"bob-laptop wrote on 2026-12-01 10:00:00", "when alice-desktop took away", "enbu history review sha384:abc"} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q:\n%s", want, got)
		}
	}
	out.Reset()
	printSetAside(cmd, nil)
	if out.Len() != 0 {
		t.Errorf("nothing set aside printed %q", out.String())
	}
}
