package winbridge

import (
	"encoding/json"
	"errors"
	"io/fs"

	"filippo.io/age"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/keystore"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Protocol is the bridge protocol version. Both sides must speak the same
// one; there is no compatibility layer, so the person installs the same enbu
// in Windows and in WSL. Version 4 distinguishes an absent device record
// from missing keys for an existing record.
const Protocol = 4

// The wire format is a stream of JSON objects in each direction: one request,
// then its response. The WSL side sends "hello" first.
type request struct {
	ID     uint64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

type response struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *wireError      `json:"error,omitempty"`
}

const (
	methodHello             = "hello"
	methodCreate            = "device.create"
	methodLoad              = "device.load"
	methodInfo              = "device.info"
	methodUnwrap            = "identity.unwrap"
	methodSign              = "signer.sign"
	methodClose             = "close"
	methodDoctor            = "doctor"
	methodGitHubAuth        = "github.auth"
	errIncompatibleProtocol = "incompatible bridge protocol"
	errUnknownMethod        = "unknown bridge method"
	errUnknownHandle        = "unknown bridge handle"
)

type helloParams struct {
	Protocol int `json:"protocol"`
}

type helloResult struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}

type workspaceParams struct {
	WorkspaceID string `json:"workspace_id"`
}

type handleParams struct {
	Handle uint64 `json:"handle"`
}

// deviceResult is a device's key set: a handle to its age identity and one
// to its signing key, with their public halves.
type deviceResult struct {
	Identity  uint64              `json:"identity"`
	Recipient string              `json:"recipient"`
	Signer    uint64              `json:"signer"`
	Public    signing.PublicKey   `json:"public"`
	Info      identity.PublicInfo `json:"info"`
	Created   bool                `json:"created,omitempty"`
	Warning   string              `json:"warning,omitempty"`
}

type infoResult struct {
	Info    identity.PublicInfo `json:"info"`
	Created bool                `json:"created,omitempty"`
}

type unwrapParams struct {
	Handle  uint64        `json:"handle"`
	Stanzas []*age.Stanza `json:"stanzas"`
}

type unwrapResult struct {
	FileKey []byte `json:"file_key"`
}

type signParams struct {
	Handle uint64 `json:"handle"`
	Domain string `json:"domain"`
	Body   []byte `json:"body"`
}

type signResult struct {
	Signature []byte `json:"signature"`
}

type githubAuthParams struct {
	Operation string          `json:"operation"`
	Request   json.RawMessage `json:"request"`
}

// wireError keeps what callers test with errors.Is and errors.As: a missing
// key, an unavailable or locked keyring, an identity that does not match, and
// an AppError code. The rest is the message.
type wireError struct {
	Message           string      `json:"message"`
	NotExist          bool        `json:"not_exist,omitempty"`
	Uninitialized     bool        `json:"uninitialized,omitempty"`
	Unavailable       bool        `json:"unavailable,omitempty"`
	Reason            string      `json:"reason,omitempty"`
	Locked            bool        `json:"locked,omitempty"`
	NoKeyring         bool        `json:"no_keyring,omitempty"`
	IncorrectIdentity bool        `json:"incorrect_identity,omitempty"`
	Code              apperr.Code `json:"code,omitempty"`
}

func encodeError(err error) *wireError {
	w := &wireError{
		Message:           err.Error(),
		NotExist:          errors.Is(err, fs.ErrNotExist),
		Uninitialized:     errors.Is(err, identity.ErrUninitialized),
		Locked:            errors.Is(err, keystore.ErrLocked),
		NoKeyring:         errors.Is(err, keystore.ErrNoKeyring),
		IncorrectIdentity: errors.Is(err, age.ErrIncorrectIdentity),
	}
	if unavailable, ok := errors.AsType[*identity.UnavailableError](err); ok {
		w.Unavailable, w.Reason = true, unavailable.Reason
	}
	if appErr, ok := errors.AsType[*apperr.Error](err); ok {
		w.Code = appErr.Code()
	}
	return w
}

// remoteError is an error from the Windows side. It unwraps to the sentinels
// the Windows error wrapped, so errors.Is works the same on both sides.
type remoteError struct {
	msg    string
	causes []error
}

func (e *remoteError) Error() string   { return e.msg }
func (e *remoteError) Unwrap() []error { return e.causes }

func (w *wireError) decode() error {
	if w.IncorrectIdentity {
		return age.ErrIncorrectIdentity
	}
	base := &remoteError{msg: w.Message}
	for _, c := range []struct {
		set bool
		err error
	}{{w.NotExist, fs.ErrNotExist}, {w.Uninitialized, identity.ErrUninitialized}, {w.Locked, keystore.ErrLocked}, {w.NoKeyring, keystore.ErrNoKeyring}} {
		if c.set {
			base.causes = append(base.causes, c.err)
		}
	}
	var err error = base
	if w.Unavailable {
		err = &identity.UnavailableError{Reason: w.Reason, Err: base}
	}
	if w.Code != "" {
		err = apperr.Wrap(w.Code, w.Message, err, nil)
	}
	return err
}
