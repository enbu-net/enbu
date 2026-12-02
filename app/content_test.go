package app

import (
	"maps"
	"testing"
)

func TestDecodeContentRejectsNonObject(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"null", "[]", `"x"`, `{"A":1}`} {
		if _, err := decodeContent([]byte(data)); err == nil {
			t.Errorf("decodeContent(%s) succeeded", data)
		}
	}
}

func TestEncodeContentRoundTrip(t *testing.T) {
	t.Parallel()
	for _, c := range []envContent{nil, {}, {"A": "1"}} {
		got, err := decodeContent(c.encode())
		if err != nil {
			t.Fatalf("decode(encode(%v)): %v", c, err)
		}
		if got == nil || !maps.Equal(got, c) {
			t.Fatalf("decode(encode(%v)) = %#v", c, got)
		}
	}
}

func TestContentKeepsItsOwnKeysApart(t *testing.T) {
	t.Parallel()
	c := envContent{"A": "1", fileKey("cert.pem"): "eA=="}
	c.rename("prod")
	if c.name() != "prod" || c.deleted() || c.output() != ".env.prod" {
		t.Fatalf("name %q deleted %v output %q", c.name(), c.deleted(), c.output())
	}
	if body := c.body(); len(body) != 2 || body["A"] != "1" {
		t.Fatalf("body = %v", body)
	}
	if visible := c.visible(); len(visible) != 1 || visible["A"] != "1" {
		t.Fatalf("visible = %v", visible)
	}
	c.markDeleted("prod")
	if !c.deleted() || c.name() != "prod" {
		t.Fatalf("after markDeleted: %v", c)
	}
	if (envContent{}).output() != ".env" {
		t.Fatal("an unnamed environment is default")
	}
}
