package main

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/selfupdate"
)

func TestDevelopmentBuildsNeverUpdateThemselves(t *testing.T) {
	t.Parallel()
	here := selfupdate.Here("windows", "v1.2.3")
	if got := updateMethod(false, here); got != selfupdate.MethodDevelopment {
		t.Fatalf("development build method = %q, want %q", got, selfupdate.MethodDevelopment)
	}
	if got, want := updateMethod(true, here), selfupdate.Detect(here); got != want {
		t.Fatalf("release build method = %q, want %q", got, want)
	}
}
