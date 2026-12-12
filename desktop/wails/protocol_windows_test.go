package main

import "testing"

func TestProtocolCommandQuotesTheLiteralWindowsPath(t *testing.T) {
	t.Parallel()
	got := protocolCommand(`C:\Program Files\日本語\enbu.exe`)
	if got != `"C:\Program Files\日本語\enbu.exe" "%1"` {
		t.Fatalf("protocol command = %q", got)
	}
}
