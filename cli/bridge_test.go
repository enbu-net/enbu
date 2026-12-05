package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/winbridge"
)

// The hidden bridge command answers the WSL side on stdout and nothing else:
// any other output would break the stream.
func TestIdentityBridgeServesOnStdio(t *testing.T) {
	t.Parallel()
	a := &app.App{DataDir: t.TempDir(), Identities: &identity.Manager{Dir: t.TempDir(), Mode: "keyring", Vault: identityMemVault{}}}
	cmd := NewWithApp("v9.9.9", a)
	var out, errOut bytes.Buffer
	cmd.SetIn(strings.NewReader(fmt.Sprintf(`{"id":1,"method":"hello","params":{"protocol":%d}}`, winbridge.Protocol) + "\n" +
		`{"id":2,"method":"device.create","params":{"workspace_id":"ws"}}` + "\n"))
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"identity", "bridge", "--stdio"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err, errOut.String())
	}
	dec := json.NewDecoder(&out)
	var hello struct {
		Result struct {
			Version string `json:"version"`
		} `json:"result"`
	}
	if err := dec.Decode(&hello); err != nil || hello.Result.Version != "v9.9.9" {
		t.Fatalf("hello = %+v, %v", hello, err)
	}
	var created struct {
		Result struct {
			Recipient string `json:"recipient"`
		} `json:"result"`
		Error any `json:"error"`
	}
	if err := dec.Decode(&created); err != nil || created.Error != nil || !strings.HasPrefix(created.Result.Recipient, "age1") {
		t.Fatalf("create = %+v, %v", created, err)
	}
	if dec.More() {
		t.Fatal("the bridge wrote more than its responses")
	}
}

// Inside WSL the keys live in Windows: the bridge there would serve itself.
func TestIdentityBridgeRefusesInsideWSL(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir(), Identities: &winbridge.Client{}})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"identity", "bridge", "--stdio"})
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("bridge inside WSL: %v", err)
	}
}

func TestIdentityBridgeNeedsStdio(t *testing.T) {
	t.Parallel()
	cmd := NewWithApp("test", &app.App{DataDir: t.TempDir(), Identities: &apptest.Identities{}})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs([]string{"identity", "bridge"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("bridge without --stdio ran")
	}
}

type wslDoctorKeyStore struct {
	apptest.Identities
	status identity.WSLStatus
	noKeys bool // Windows has neither hardware nor Credential Manager
}

func (s *wslDoctorKeyStore) Doctor(context.Context) identity.Diagnosis {
	d := identity.Diagnosis{Mode: "auto", Backend: "tpm", Available: s.status.Error == "" && !s.noKeys, WSL: &s.status}
	if s.noKeys {
		d.KeyringReason = "Credential Manager is disabled"
	}
	if s.status.Error != "" {
		d.Backend, d.Reason = "windows", s.status.Error
	}
	return d
}

func TestDoctorShowsTheWindowsEnbuInsideWSL(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		status identity.WSLStatus
		noKeys bool
		want   []string
	}{
		{identity.WSLStatus{Exe: "/mnt/c/enbu/enbu.exe", Version: "v1.0.0"}, false,
			[]string{"Windows enbu: /mnt/c/enbu/enbu.exe (v1.0.0)", "identity_backend: ok — New identities use the hardware (tpm) of Windows"}},
		{identity.WSLStatus{Error: "the Windows enbu.exe was not found on PATH"}, false,
			[]string{"Windows enbu: (not found)", "Windows enbu error: the Windows enbu.exe was not found on PATH", "identity_backend: warn", "Something needs attention"}},
		// The Linux Secret Service would not help: WSL never uses it.
		{identity.WSLStatus{Exe: "/mnt/c/enbu/enbu.exe", Version: "v1.0.0"}, true,
			[]string{"Credential Manager is disabled. Run enbu.exe doctor in Windows.", "Something needs attention"}},
	} {
		a := &app.App{DataDir: t.TempDir(), Identities: &wslDoctorKeyStore{status: tc.status, noKeys: tc.noKeys}, RepositoryDir: t.TempDir()}
		cmd := NewWithApp("test", a)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs([]string{"doctor"})
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		for _, w := range tc.want {
			if !strings.Contains(out.String(), w) {
				t.Fatalf("doctor output lacks %q:\n%s", w, out.String())
			}
		}
	}
}

type identityMemVault map[string][]byte

func (v identityMemVault) Store(_, key string, value []byte) error {
	v[key] = append([]byte(nil), value...)
	return nil
}

func (v identityMemVault) Load(_, key string) ([]byte, error) {
	b, ok := v[key]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return append([]byte(nil), b...), nil
}

func (v identityMemVault) Delete(_, key string) error { delete(v, key); return nil }

func (identityMemVault) Probe(context.Context) error { return nil }
