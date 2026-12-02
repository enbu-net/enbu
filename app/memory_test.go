package app

import (
	"bytes"
	"context"
	"testing"
)

func TestReadsRememberTheKeysTheyUnwrapped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice := newAlice(t)
	alice.Memory = NewMemory().KeepKeys()
	if err := alice.AddVariable(ctx, Env("default"), "", "FIRST", "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ListVariables(ctx, "default", ""); err != nil {
		t.Fatal(err)
	}
	memory := alice.Memory.keyMemory()
	if len(memory.keys) == 0 {
		t.Fatal("no unwrapped key was remembered")
	}
	// A remembered key is handed out as a copy: a caller clearing it must
	// not clear the memory.
	for k := range memory.keys {
		want := memory.get(k.bundle, k.device)
		clear(memory.get(k.bundle, k.device))
		if !bytes.Equal(memory.get(k.bundle, k.device), want) {
			t.Fatal("the remembered key changed with its copy")
		}
	}
	got, err := alice.ListVariables(ctx, "default", "")
	if err != nil || got["FIRST"] != "one" {
		t.Fatalf("read with remembered keys = %v, %v", got, err)
	}
}

func TestMemoryKeepsNoKeysUnlessAsked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	alice := newAlice(t)
	alice.Memory = NewMemory()
	if err := alice.AddVariable(ctx, Env("default"), "", "FIRST", "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.ListVariables(ctx, "default", ""); err != nil {
		t.Fatal(err)
	}
	if memory := alice.Memory.keyMemory(); memory != nil {
		t.Fatalf("a Memory nobody asked to keep keys keeps %d", len(memory.keys))
	}
}

func TestKeyMemoryKeepsABoundedNumber(t *testing.T) {
	t.Parallel()
	var m keyMemory
	for i := range keyMemorySize + 5 {
		m.put(string(rune(i)), "device", []byte{1})
	}
	if len(m.keys) > keyMemorySize {
		t.Fatalf("keeps %d keys", len(m.keys))
	}
	var none *keyMemory
	none.put("b", "d", []byte{1})
	if none.get("b", "d") != nil {
		t.Fatal("a nil memory remembered a key")
	}
}
