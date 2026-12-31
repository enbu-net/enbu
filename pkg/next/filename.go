package next

import "strings"

// Hierarchy is part of the authenticated logical name. It is never a local path.
func ValidFileName(name string) bool { return validFile(name) }
func validFile(name string) bool {
	if len(name) > 512 || strings.Contains(name, ":") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !validName(part) {
			return false
		}
	}
	return true
}
