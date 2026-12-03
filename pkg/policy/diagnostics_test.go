package policy

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Diagnostics names the line and the error code, and never the source text.
func TestDiagnosticsNeverQuotesTheSource(t *testing.T) {
	t.Parallel()
	_, err := Compile(context.Background(), []byte("package enbu\nimport rego.v1\nAWS_SECRET_ACCESS_KEY=wJalrXUtnFEMI/K7MDENG\n"))
	if err == nil {
		t.Fatal("a .env file compiled as a policy")
	}
	got := Diagnostics(err)
	if !strings.Contains(got, "line 3: rego_") || strings.Contains(got, "wJalrXUtnFEMI") || strings.Contains(got, "AWS_SECRET") {
		t.Fatalf("Diagnostics = %q (from %v)", got, err)
	}
	if got := Diagnostics(errors.New("other")); got != "" {
		t.Fatalf("Diagnostics of an unrelated error = %q", got)
	}
}
