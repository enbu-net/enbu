// Package environment is what one environment is, apart from where it is
// stored: its name and the files and variables a revision holds
// (Content), the paths a file may have, the limits an environment keeps,
// and how concurrent contents merge file by file and variable by variable.
// It decides only: it reads no file and talks to no storage.
package environment

import "strings"

// DefaultName is the environment a workspace starts with. Until anyone
// writes to it, it has no revision in storage, and it is stored under its own
// name.
const DefaultName = "default"

// ResourcePrefix starts the storage resource of every environment.
const ResourcePrefix = "secrets/"

// paramPath is the parameter of errors that names a file.
const paramPath = "path"

// OutputFile is the file a pull of the environment called name writes.
func OutputFile(name string) string {
	if name == "" || name == DefaultName {
		return ".env"
	}
	return ".env." + name
}

// ValidName reports whether name may name an environment: letters, digits,
// dots, dashes and underscores, not ending with a dot.
func ValidName(name string) bool {
	if name == "" || len(name) > 100 || strings.HasSuffix(name, ".") {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}
