package winbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	"filippo.io/age"
	enbuage "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestIdentityRoundTrip(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))

	device, info, _, err := c.Create(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	id := device.Identity
	if !info.Created || info.Backend != "keyring" || info.Recipient != id.Recipient().String() || info.DeviceID != string(device.Signer.Public().DeviceID()) {
		t.Fatalf("info = %+v, recipient %s", info, id.Recipient())
	}
	ct, err := enbuage.EncryptForPublicKeys([]byte("secret"), []string{info.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	pt, err := enbuage.Decrypt(ct, id)
	if err != nil || string(pt) != "secret" {
		t.Fatalf("decrypt = %q, %v", pt, err)
	}
	if err := device.Close(); err != nil {
		t.Fatal(err)
	}

	again, _, _, err := c.Create(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	if again.Identity.Recipient().String() != info.Recipient {
		t.Fatal("Create made a second identity for the same workspace")
	}
	loaded, err := c.Load(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := enbuage.Decrypt(ct, loaded.Identity); err != nil || string(pt) != "secret" {
		t.Fatalf("decrypt with loaded = %q, %v", pt, err)
	}
	shown, err := c.Info(context.Background(), "ws")
	if err != nil || shown.Recipient != info.Recipient || shown.Created {
		t.Fatalf("Info = %+v, %v", shown, err)
	}
}

func TestAnotherRecipientIsNotAnError(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	device, _, _, err := c.Create(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	id := device.Identity
	other, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	ct, err := enbuage.EncryptForPublicKeys([]byte("x"), []string{other.Recipient().String()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = enbuage.Decrypt(ct, id)
	if _, ok := errors.AsType[*age.NoIdentityMatchError](err); !ok {
		t.Fatalf("err = %v, want NoIdentityMatchError", err)
	}
	// The stream is still usable after a stanza that is not ours.
	if _, err := c.Info(context.Background(), "ws"); err != nil {
		t.Fatal(err)
	}
}

func TestSignerRoundTrip(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	device, _, _, err := c.Create(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	s := device.Signer
	sig, err := s.Sign(signing.DomainState, []byte("body"))
	if err != nil {
		t.Fatal(err)
	}
	if err := signing.Verify(s.Public(), signing.DomainState, []byte("body"), sig); err != nil {
		t.Fatal(err)
	}
	loaded, err := c.Load(context.Background(), "ws")
	if err != nil {
		t.Fatal(err)
	}
	if string(loaded.Signer.Public().Bytes) != string(s.Public().Bytes) {
		t.Fatal("Load returned another signing key")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Sign(signing.DomainState, []byte("body")); err == nil {
		t.Fatal("a closed signer still signs")
	}
}

func TestMissingIdentityIsNotExist(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	if _, err := c.Load(context.Background(), "nope"); !errors.Is(err, identity.ErrUninitialized) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Load = %v, want a missing device record", err)
	}
	if _, err := c.Info(context.Background(), "nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Info = %v, want fs.ErrNotExist", err)
	}
}

func TestGitHubAuthDoesNotExposeOldKeyringRPC(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	for _, method := range []string{"keyring.load", "keyring.store", "keyring.delete"} {
		err := c.call(context.Background(), method, map[string]string{"service": "enbu", "key": "github-oauth"}, nil)
		if err == nil || !strings.Contains(err.Error(), errUnknownMethod) {
			t.Fatalf("%s = %v, want unknown method", method, err)
		}
	}
}

func TestDoctorNamesTheWindowsSide(t *testing.T) {
	t.Parallel()
	c := pipeClient(t, newServer(t.TempDir()))
	d := c.Doctor(context.Background())
	if d.WSL == nil || d.WSL.Version != "v1.2.3" || d.WSL.Error != "" {
		t.Fatalf("WSL = %+v", d.WSL)
	}
	if d.Mode != "keyring" || !d.FallbackAvailable {
		t.Fatalf("diagnosis = %+v, want the server's", d)
	}
}

func TestNoBridgeIsUnavailable(t *testing.T) {
	t.Parallel()
	c := &Client{Dial: func(context.Context) (*Conn, error) {
		return nil, errors.New("the Windows enbu.exe was not found on PATH")
	}}
	_, err := c.Load(context.Background(), "ws")
	var unavailable *identity.UnavailableError
	if !errors.As(err, &unavailable) || !strings.Contains(unavailable.Reason, "not found on PATH") {
		t.Fatalf("Load = %v, want unavailable with the reason", err)
	}
	if err := c.GitHubAuth(context.Background(), "load", struct{}{}, nil); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("credential load = %v, want ErrUnavailable", err)
	}
	d := c.Doctor(context.Background())
	if d.WSL == nil || !strings.Contains(d.WSL.Error, "not found on PATH") || d.Available {
		t.Fatalf("Doctor = %+v", d)
	}
}

func TestOtherProtocolIsRefused(t *testing.T) {
	t.Parallel()
	s := newServer(t.TempDir())
	in := strings.NewReader(`{"id":1,"method":"device.load","params":{"workspace_id":"ws"}}` + "\n" +
		`{"id":2,"method":"hello","params":{"protocol":3}}` + "\n")
	var out strings.Builder
	if err := s.Serve(context.Background(), in, &out); err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(strings.NewReader(out.String()))
	for _, want := range []string{"hello first", errIncompatibleProtocol} {
		var resp response
		if err := dec.Decode(&resp); err != nil {
			t.Fatal(err)
		}
		if resp.Error == nil || !strings.Contains(resp.Error.Message, want) {
			t.Fatalf("response = %+v, want an error with %q", resp, want)
		}
	}
}

func TestVersion3BridgeCannotBeMistakenForMissingDevice(t *testing.T) {
	t.Parallel()
	c := &Client{Dial: func(context.Context) (*Conn, error) {
		hello := strings.NewReader(`{"id":1,"result":{"protocol":3,"version":"old"}}` + "\n")
		return &Conn{R: io.NopCloser(hello), W: nopWriteCloser{io.Discard}, Close: func() error { return nil }}, nil
	}}
	if _, err := c.Load(t.Context(), "workspace"); !errors.Is(err, identity.ErrUnavailable) ||
		errors.Is(err, identity.ErrUninitialized) || !strings.Contains(err.Error(), "install the same enbu version") {
		t.Fatalf("Load = %v, want a bridge upgrade diagnostic, not a new device", err)
	}
}

func TestErrorsKeepTheirKind(t *testing.T) {
	t.Parallel()
	missingKey := encodeError(fs.ErrNotExist).decode()
	if !errors.Is(missingKey, fs.ErrNotExist) || errors.Is(missingKey, identity.ErrUninitialized) {
		t.Fatalf("lost key decoded as a missing device record: %v", missingKey)
	}
	locked := &identity.UnavailableError{Reason: "unlock it", Err: keystore.ErrLocked}
	err := encodeError(locked).decode()
	var unavailable *identity.UnavailableError
	if !errors.As(err, &unavailable) || unavailable.Reason != "unlock it" || !errors.Is(err, keystore.ErrLocked) {
		t.Fatalf("decoded %v", err)
	}
	coded := encodeError(apperr.New(apperr.CodeKeyringLocked, "locked", nil)).decode()
	if !apperr.Is(coded, apperr.CodeKeyringLocked) {
		t.Fatalf("decoded %v, want keyring_locked", coded)
	}
}
