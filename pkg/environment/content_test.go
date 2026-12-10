package environment

import (
	"maps"
	"testing"
)

func TestDecodeContentRejectsNonObject(t *testing.T) {
	t.Parallel()
	for _, data := range []string{"null", "[]", `"x"`, `{"A":1}`} {
		if _, err := Decode([]byte(data)); err == nil {
			t.Errorf("Decode(%s) succeeded", data)
		}
	}
}

func TestEncodeContentRoundTrip(t *testing.T) {
	t.Parallel()
	for _, c := range []Content{nil, {}, {"A": "1"}} {
		got, err := Decode(c.Encode())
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
	c := Content{"A": "1", FileKey("cert.pem"): "eA=="}
	c.Rename("prod")
	if c.Name() != "prod" || c.Deleted() || c.Output() != ".env.prod" {
		t.Fatalf("name %q deleted %v output %q", c.Name(), c.Deleted(), c.Output())
	}
	if body := c.Body(); len(body) != 2 || body["A"] != "1" {
		t.Fatalf("body = %v", body)
	}
	if visible := c.Visible(); len(visible) != 1 || visible["A"] != "1" {
		t.Fatalf("visible = %v", visible)
	}
	c.MarkDeleted("prod")
	if !c.Deleted() || c.Name() != "prod" {
		t.Fatalf("after markDeleted: %v", c)
	}
	if (Content{}).Output() != ".env" {
		t.Fatal("an unnamed environment is default")
	}
}
