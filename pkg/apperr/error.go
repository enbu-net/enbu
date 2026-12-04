package apperr

import (
	"errors"
	"fmt"
	"maps"
	"strings"
)

type Code string

const (
	CodeInternal             Code = "internal"
	CodeInvalidArgument      Code = "invalid_argument"
	CodeNotAuthenticated     Code = "not_authenticated"
	CodeAccessDenied         Code = "access_denied"
	CodeGHCRAccessDenied     Code = "ghcr_access_denied" // ghcr.io refused this GitHub account; an admin must grant it the package
	CodeAuthExpired          Code = "authentication_expired"
	CodeNotInitialized       Code = "not_initialized"
	CodeConfigNotFound       Code = "config_not_found"
	CodeConfigProtected      Code = "config_protected"       // an edit would change the trust root or where secrets are stored
	CodeInviteInvalid        Code = "invite_invalid"         // the text pasted as an invite code is not one
	CodeInviteOtherWorkspace Code = "invite_other_workspace" // the folder already belongs to another workspace
	CodeEnvironmentMissing   Code = "environment_not_found"
	CodeEnvironmentExists    Code = "environment_already_exists"
	CodePurgeIncomplete      Code = "purge_incomplete" // an environment was deleted but its stored revisions were not
	CodeVariableMissing      Code = "variable_not_found"
	CodeVariableExists       Code = "variable_already_exists"
	CodeVariableNameInvalid  Code = "variable_name_invalid"
	CodeImportConflict       Code = "import_conflict"
	CodeArtifactNotFound     Code = "artifact_not_found"
	CodeConflict             Code = "conflict"
	CodeUnavailable          Code = "unavailable"

	// Workspace security protocol.
	CodeNotMember              Code = "not_member"           // device is not (yet) in the verified Control
	CodeUntrusted              Code = "untrusted_state"      // signature, author or encoding failed verification
	CodeRollback               Code = "rollback_detected"    // storage returned something older than accepted
	CodeIncompatibleStorage    Code = "incompatible_storage" // storage lacks a workspace control
	CodeEditConflict           Code = "edit_conflict"        // concurrent edits changed a variable or file differently; a person must choose
	CodeControlForked          Code = "control_forked"       // two admins changed the members at once; an admin's next operation resolves it
	CodeControlUnjoinable      Code = "control_unjoinable"   // the members forked and no device may join the heads; the workspace is founded again
	CodeRemovalWriteRace       Code = "removal_write_race"
	CodeRecoveryPreviewChanged Code = "recovery_preview_changed"
	CodeReencryptIncomplete    Code = "reencrypt_incomplete" // access changed but some environment keys are not replaced yet
	CodeKeyNotShared           Code = "key_not_shared"       // this device may read an environment, but no reader has wrapped its key for it yet
	CodeNoReaderLeft           Code = "no_reader_left"       // a member change would leave an environment nobody can read
	CodeStorageMoved           Code = "storage_moved"        // an admin moved the workspace to storage this device cannot use yet
	CodeTrustRootChanged       Code = "trust_root_changed"   // enbu.toml names a genesis other than the one this device pinned

	// Local device.
	CodeIdentityUnavailable Code = "identity_unavailable" // no hardware or keyring backend can hold a key here
	CodeOutputUnreadable    Code = "output_unreadable"    // the output file is not dotenv; pulling again with replace overwrites it
	CodeAuthTPMAccessDenied Code = "auth_tpm_access_denied"
	CodeAuthTPMRecovery     Code = "auth_tpm_recovery"
	CodeAuthBackendConflict Code = "auth_backend_conflict"
	CodeKeyringLocked       Code = "keyring_locked"    // the OS keyring exists but is locked; the person must unlock it
	CodeUpdateUnverified    Code = "update_unverified" // a downloaded update failed its signature or checksum and was not installed
	CodeFilePathInvalid     Code = "file_path_invalid" // an environment file's path is outside the folder or a place enbu never writes
	CodeFileTooLarge        Code = "file_too_large"    // an environment file, or all of them together, exceed what an environment holds
	CodeFileMissing         Code = "file_not_found"
	CodeFileConflict        Code = "file_conflict" // a file changed here and in the environment in ways that do not merge

	// Command line mistakes. Their parameters are command names, flag names
	// and usage lines enbu itself defines, never what was typed as a value,
	// so a secret given in the wrong place does not reach a terminal log.
	CodeUnknownCommand           Code = "unknown_command"
	CodeUnknownCommandSuggestion Code = "unknown_command_suggestion"
	CodeUsageInvalid             Code = "usage_invalid"
	CodeFlagUnknown              Code = "flag_unknown"
	CodeFlagInvalid              Code = "flag_invalid"
)

// Params are the values an error's localized message names.
type Params map[string]string

// ListSeparator separates the items of a list param. No item may contain it:
// file paths refuse control characters and keys are names.
const ListSeparator = "\n"

// List encodes items as one list param, which a frontend splits on
// ListSeparator and shows as a list.
func List(items []string) string { return strings.Join(items, ListSeparator) }

type Payload struct {
	Code    Code   `json:"code"`
	Message string `json:"message"`
	Params  Params `json:"params"`
}

type Error struct {
	code   Code
	detail error
	params Params
}

// New returns an error of code. For an error whose definition has a detailed
// message (invalid_argument), message becomes its reason, which a person
// reads: write it as a sentence about the mistake, and never put a value
// someone typed in it, since a secret given in the wrong place would then
// reach a terminal log.
func New(code Code, message string, params Params) *Error {
	return &Error{code: code, detail: newTraced(message, 1), params: withReason(code, message, params)}
}

func Wrap(code Code, message string, cause error, params Params) *Error {
	if cause == nil {
		return New(code, message, params)
	}
	return &Error{code: code, detail: wrapTraced(cause, message, 1), params: withReason(code, message, params)}
}

// withReason copies params, adding message as the reason of an error whose
// definition has a detailed message.
func withReason(code Code, message string, params Params) Params {
	out := cloneParams(params)
	if definitions[code].detailed != "" && message != "" && out[paramReason] == "" {
		out[paramReason] = message
	}
	return out
}

func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	return e.detail.Error()
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.detail
}

func (e *Error) Code() Code {
	if e == nil {
		return CodeInternal
	}
	return e.code
}

func (e *Error) Params() Params {
	if e == nil {
		return Params{}
	}
	return cloneParams(e.params)
}

func Is(err error, code Code) bool {
	var appErr *Error
	return errors.As(err, &appErr) && appErr != nil && appErr.code == code
}

func CodeOf(err error) Code {
	var appErr *Error
	if errors.As(err, &appErr) && appErr != nil {
		return appErr.code
	}
	return CodeInternal
}

func Normalize(err error) error {
	if err == nil {
		return nil
	}
	if direct, ok := err.(*Error); ok {
		return direct
	}

	var appErr *Error
	if errors.As(err, &appErr) && appErr != nil {
		return Wrap(appErr.code, "", err, appErr.params)
	}
	return Wrap(CodeInternal, "unexpected error", err, nil)
}

func NormalizeInto(err *error) {
	if err == nil || *err == nil {
		return
	}
	*err = Normalize(*err)
}

func PayloadOf(err error) Payload {
	normalized := Normalize(err)
	appErr, ok := normalized.(*Error)
	if !ok || !IsKnownCode(appErr.code) {
		return Payload{Code: CodeInternal, Message: "An unexpected error occurred.", Params: Params{}}
	}
	definition := definitions[appErr.code]
	params := make(Params)
	// Only declared display parameters cross the process boundary. Error details
	// and arbitrary diagnostic attributes must never become user-facing messages.
	for _, name := range definition.params {
		value, ok := appErr.params[name]
		if !ok || value == "" {
			return Payload{Code: CodeInternal, Message: definitions[CodeInternal].message, Params: Params{}}
		}
		params[name] = value
	}
	message := definition.message
	if reason := appErr.params[paramReason]; definition.detailed != "" && reason != "" {
		message = definition.detailed
		reason = capitalize(reason)
		if !strings.HasSuffix(reason, ".") {
			reason += "."
		}
		params[paramReason] = reason
	}
	pairs := make([]string, 0, len(params)*2)
	for key, value := range params {
		// A list param reads as a comma-separated list in the message.
		pairs = append(pairs, "{"+key+"}", strings.ReplaceAll(value, ListSeparator, ", "))
	}
	return Payload{Code: appErr.code, Message: strings.NewReplacer(pairs...).Replace(message), Params: params}
}

// capitalize upper-cases the first letter of s, so a reason written as a
// clause reads as a sentence.
func capitalize(s string) string {
	for i, r := range s {
		return strings.ToUpper(string(r)) + s[i+len(string(r)):]
	}
	return s
}

func IsKnownCode(code Code) bool {
	_, ok := definitions[code]
	return ok
}

// ExitError carries the exit status of a command enbu ran on the user's
// behalf (enbu run). It is not an application error: the command already
// reported whatever went wrong, enbu only passes its status on.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return fmt.Sprintf("command exited with status %d", e.Code) }

func ExitCode(err error) int {
	if exit, ok := errors.AsType[*ExitError](err); ok {
		return exit.Code
	}
	switch CodeOf(err) {
	case CodeInvalidArgument, CodeVariableNameInvalid, CodeOutputUnreadable, CodeFilePathInvalid, CodeFileTooLarge, CodeUnknownCommand, CodeUnknownCommandSuggestion, CodeUsageInvalid, CodeFlagUnknown, CodeFlagInvalid:
		return 2
	case CodeNotAuthenticated, CodeAccessDenied, CodeGHCRAccessDenied:
		return 3
	case CodeConflict, CodeRecoveryPreviewChanged:
		return 4
	case CodeNotMember:
		return 3
	case CodeUntrusted, CodeRollback:
		return 5
	default:
		return 1
	}
}

func cloneParams(params Params) Params {
	cloned := make(Params, len(params))
	maps.Copy(cloned, params)
	return cloned
}
