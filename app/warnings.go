package app

import "fmt"

// WarningCode names something that went wrong without failing an operation.
type WarningCode string

const (
	// WarningGitignore: .gitignore could not be updated, so Git may pick up
	// the files enbu wrote.
	WarningGitignore WarningCode = "gitignore"
	// WarningRemove: a file the environment no longer has could not be
	// removed here; the next pull tries again.
	WarningRemove WarningCode = "remove"
	// WarningWriteBack: the merged content of a pushed file could not be
	// written over the copy here; a pull brings it.
	WarningWriteBack WarningCode = "write_back"
	// WarningSoftwareIdentity: the device keys were created in software
	// because the hardware could not be used.
	WarningSoftwareIdentity WarningCode = "software_identity"
)

// Warning is something that went wrong without failing an operation. The GUI
// shows its own text for Code; Message says it in English for the CLI and
// the logs.
type Warning struct {
	Code    WarningCode `json:"code"`
	Path    string      `json:"path,omitempty"`
	Message string      `json:"message"`
}

func gitignoreWarning(err error) Warning {
	return Warning{Code: WarningGitignore, Message: fmt.Sprintf("failed to update .gitignore: %v", err)}
}

func pathWarning(code WarningCode, verb, path string, err error) Warning {
	return Warning{Code: code, Path: path, Message: fmt.Sprintf("failed to %s %s: %v", verb, path, err)}
}

// WarningMessages are the Messages of warnings, for the CLI.
func WarningMessages(warnings []Warning) []string {
	out := make([]string, len(warnings))
	for i, w := range warnings {
		out[i] = w.Message
	}
	return out
}
