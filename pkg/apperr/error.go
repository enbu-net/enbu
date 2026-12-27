package apperr

import (
	"errors"
	"fmt"
	"maps"
	"strings"
)

type Code string

const (
	CodeInternal              Code = "internal"
	CodeInvalidArgument       Code = "invalid_argument"
	CodeNotAuthenticated      Code = "not_authenticated"
	CodeAccessDenied          Code = "access_denied"
	CodeGHCRAccessDenied      Code = "ghcr_access_denied" // ghcr.io refused this GitHub account; an admin must grant it the package
	CodeAuthExpired           Code = "authentication_expired"
	CodeEnrollmentExpired     Code = "enrollment_expired"
	CodeEnrollmentNotYetValid Code = "enrollment_not_yet_valid" // the request's signed issue time is ahead of this device's clock
	CodeNotInitialized        Code = "not_initialized"
	CodeConflict              Code = "conflict"
	CodeUnavailable           Code = "unavailable"

	// Storage.
	CodeStorageURLInvalid  Code = "storage_url_invalid" // the storage URL names no registry repository
	CodeNetworkUnreachable Code = "network_unreachable" // the storage or GitHub could not be reached

	// Workspace security protocol.
	CodeUntrusted Code = "untrusted_state" // signature, author or encoding failed verification

	CodeControlForked      Code = "control_forked"
	CodeEnrollmentRequired Code = "enrollment_required"

	// Local device.
	CodeIdentityUnavailable Code = "identity_unavailable" // no hardware or keyring backend can hold a key here
	CodeOutputUnreadable    Code = "output_unreadable"    // enbu run requires dotenv input
	CodeAuthTPMAccessDenied Code = "auth_tpm_access_denied"
	CodeAuthTPMRecovery     Code = "auth_tpm_recovery"
	CodeAuthBackendConflict Code = "auth_backend_conflict"
	CodeAuthPruneAccount    Code = "auth_prune_account"    // a history prune was approved by another GitHub account
	CodeAuthExtraScopes     Code = "auth_extra_scopes"     // GitHub granted more permissions than enbu asked for
	CodeKeyringLocked       Code = "keyring_locked"        // the OS keyring exists but is locked; the person must unlock it
	CodeUpdateUnverified    Code = "update_unverified"     // a downloaded update failed its signature or checksum and was not installed
	CodeInstallFolderDenied Code = "install_folder_denied" // the Windows setup cannot write to the folder chosen for the app
	CodeInstallBusy         Code = "install_busy"          // another enbu is installing, updating or running the installation
	CodeFilePathInvalid     Code = "file_path_invalid"     // an environment file's path is outside the folder or a place enbu never writes
	CodeFileTooLarge        Code = "file_too_large"        // the dotenv input exceeds the run limit
	CodeDotenvUnreadable    Code = "dotenv_unreadable"     // the local file could not be read
	CodeDotenvInvalid       Code = "dotenv_invalid"        // the working document or edit has invalid dotenv syntax
	CodeDotenvChanged       Code = "dotenv_changed"        // the working file no longer matches the editor revision
	CodeDotenvTooLarge      Code = "dotenv_too_large"      // the document exceeds the interactive editor limit

	CodeArtifactTrackingUnsaved Code = "artifact_tracking_unsaved" // the file was installed but its tracking state was not saved
	CodeHistoryFull             Code = "history_full"              // the scope's accepted updates leave no room for another key change
	CodeLocalChanges            Code = "local_changes"             // a file to be written has edits on this device that were not sent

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
		pairs = append(pairs, "{"+key+"}", value)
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
	case CodeInvalidArgument, CodeOutputUnreadable, CodeFilePathInvalid, CodeFileTooLarge, CodeUnknownCommand, CodeUnknownCommandSuggestion, CodeUsageInvalid, CodeFlagUnknown, CodeFlagInvalid, CodeStorageURLInvalid:
		return 2
	case CodeNotAuthenticated, CodeAccessDenied, CodeGHCRAccessDenied, CodeEnrollmentRequired, CodeAuthPruneAccount, CodeAuthExtraScopes:
		return 3
	case CodeConflict, CodeControlForked, CodeLocalChanges:
		return 4
	case CodeUntrusted:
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
