package runenv

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
)

func maskAll(t *testing.T, secrets map[string]string, chunks ...string) string {
	t.Helper()
	var out bytes.Buffer
	m := NewMasker(&out, MaskedValues(secrets))
	for _, c := range chunks {
		if n, err := m.Write([]byte(c)); err != nil || n != len(c) {
			t.Fatalf("Write(%q) = %d, %v", c, n, err)
		}
	}
	if err := m.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestMaskerConcealsValues(t *testing.T) {
	t.Parallel()
	secrets := map[string]string{"TOKEN": "s3cr3t-token", "SHORT": "abc", "PREFIX": "s3cr3t"}
	tests := []struct {
		name   string
		chunks []string
		want   string
	}{
		{"whole", []string{"token=s3cr3t-token\n"}, "token=<concealed by enbu>\n"},
		// The longer value wins where both start, so nothing of it is left.
		{"longest first", []string{"a s3cr3t b s3cr3t-token c"}, "a <concealed by enbu> b <concealed by enbu> c"},
		{"split across writes", []string{"x s3cr", "3t-to", "ken y"}, "x <concealed by enbu> y"},
		{"one byte at a time", strings.Split("[s3cr3t-token]", ""), "[<concealed by enbu>]"},
		{"too short to mask", []string{"abc"}, "abc"},
		// A held-back start of a value that never completes is written at the end.
		{"unfinished prefix", []string{"ends with s3cr"}, "ends with s3cr"},
		{"no secrets", []string{"plain output"}, "plain output"},
		// The shorter value at the end is concealed even though it was held
		// back in case the longer one followed.
		{"shorter value at the end", []string{"end s3cr3t-to"}, "end <concealed by enbu>-to"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := maskAll(t, secrets, tt.chunks...); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMaskerWritesThroughWithoutWaiting(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	m := NewMasker(&out, MaskedValues(map[string]string{"K": "s3cr3t-token"}))
	_, _ = m.Write([]byte("progress 10%\r"))
	if out.String() != "progress 10%\r" {
		t.Fatalf("output %q was held back", out.String())
	}
}

func TestMaskedValuesSplitsLines(t *testing.T) {
	t.Parallel()
	pem := "-----BEGIN KEY-----\nMIIBVgIBADANBgkq\r\n-----END KEY-----"
	got := maskAll(t, map[string]string{"PEM": pem}, "key line: MIIBVgIBADANBgkq\n")
	if got != "key line: <concealed by enbu>\n" {
		t.Fatalf("got %q", got)
	}
}

func TestMergeEnvKeepsHiddenDriveVariables(t *testing.T) {
	t.Parallel()
	base := []string{`=C:=C:\work`, `=D:=D:\data`, "=ExitCode=00000000", "HOME=/h"}
	got := MergeEnv(base, map[string]string{"KEY": "v"}, false, true)
	want := []string{`=C:=C:\work`, `=D:=D:\data`, "=ExitCode=00000000", "HOME=/h", "KEY=v"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeEnv = %q, want %q", got, want)
	}
}

func TestMergeEnvFoldsCaseWhenAsked(t *testing.T) {
	t.Parallel()
	base := []string{`Path=C:\Windows`, "keep=shell"}
	secrets := map[string]string{"PATH": `C:\tools`, "KEEP": "secret"}
	if got, want := MergeEnv(base, secrets, false, true), []string{`KEEP=secret`, `PATH=C:\tools`}; !reflect.DeepEqual(got, want) {
		t.Fatalf("secrets win: got %q, want %q", got, want)
	}
	if got, want := MergeEnv(base, secrets, true, true), []string{`Path=C:\Windows`, "keep=shell"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("preserve: got %q, want %q", got, want)
	}
	if got := MergeEnv(base, secrets, false, false); len(got) != 4 {
		t.Fatalf("case-sensitive merge = %q, want 4 variables", got)
	}
}

func TestCutEnv(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		kv, name, value string
		ok              bool
	}{
		{"A=b", "A", "b", true},
		{"A=b=c", "A", "b=c", true},
		{"A=", "A", "", true},
		{`=C:=C:\x`, "=C:", `C:\x`, true},
		{"noequals", "", "", false},
		{"=", "", "", false},
		{"", "", "", false},
	} {
		name, value, ok := CutEnv(tt.kv)
		if name != tt.name || value != tt.value || ok != tt.ok {
			t.Errorf("CutEnv(%q) = %q, %q, %v; want %q, %q, %v", tt.kv, name, value, ok, tt.name, tt.value, tt.ok)
		}
	}
}

func TestMergeEnvFoldedSecretsAreDeterministic(t *testing.T) {
	t.Parallel()
	secrets := map[string]string{"Foo": "a", "FOO": "b", "foo": "c"}
	first := MergeEnv(nil, secrets, false, true)
	for range 50 {
		if got := MergeEnv(nil, secrets, false, true); !reflect.DeepEqual(got, first) {
			t.Fatalf("mergeEnv = %q, then %q", first, got)
		}
	}
	if want := []string{"foo=c"}; !reflect.DeepEqual(first, want) {
		t.Fatalf("mergeEnv = %q, want %q (the last name in sorted order wins)", first, want)
	}
}

// The prefixes and exact names catch their families and nothing that only
// starts alike.
func TestIsLoaderVariable(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"LD_PRELOAD": true, "ld_library_path": true, "PIP_INDEX_URL": true, "PYTHONWARNINGS": true,
		"CARGO_BUILD_RUSTC_WRAPPER": true, "BUNDLE_GEMFILE": true, "RUBYGEMS_HOST": true,
		"SSH_ASKPASS": true, "GOFLAGS": true, "Https_Proxy": true, "NODE_EXTRA_CA_CERTS": true, "HOME": true,
		"GIT_EXTERNAL_DIFF": true, "git_proxy_command": true, "LUA_INIT": true, "Lua_Init_5_4": true,
		"ENBU_CLIENT_ID": true, "enbu_mode": true, "GitHub_Token": true,
		"LUA_PATH": true, "lua_cpath": true, "LUA_PATH_5_4": true, "LUA_CPATH_5_4": true,
		"GIT_SEQUENCE_EDITOR": true, "GIT_TEMPLATE_DIR": true,
		"ENBU": false, "ENBUILD": false, "GITHUB_TOKEN_LABEL": false, "LUA_INITIAL": false, "LUA_PATHS": false,
		"PIPELINE_ID": false, "LDAP_URL": false, "PATHS": false, "HOMEPAGE_URL": false, "CARGO": false,
		"BUNDLER": false, "SHELLY": false, "API_KEY": false, "CCACHE": false,
	} {
		if got := IsLoaderVariable(name); got != want {
			t.Errorf("IsLoaderVariable(%q) = %v, want %v", name, got, want)
		}
	}
}
