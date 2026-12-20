package wininstall

import (
	"strings"

	"golang.org/x/mod/semver"
)

// Action is what running the installer would do, so its screen can say so.
type Action string

const (
	// ActionInstall: no installed app.
	ActionInstall Action = "install"
	// ActionUpdate: the installer carries a newer release.
	ActionUpdate Action = "update"
	// ActionReinstall: the same release, or one whose version is unknown.
	ActionReinstall Action = "reinstall"
	// ActionDowngrade: the installed app is newer than the installer.
	ActionDowngrade Action = "downgrade"
)

// Plan decides the action from whether the app is installed, the version
// its uninstall entry records, and the installer's own version.
func Plan(installed bool, installedVersion, version string) Action {
	if !installed {
		return ActionInstall
	}
	have, want := canonical(installedVersion), canonical(version)
	if have == "" || want == "" {
		return ActionReinstall
	}
	switch semver.Compare(want, have) {
	case 1:
		return ActionUpdate
	case -1:
		return ActionDowngrade
	default:
		return ActionReinstall
	}
}

// canonical is version with its leading v (the uninstall entry drops it),
// or "" when it is no release version.
func canonical(version string) string {
	if version == "" {
		return ""
	}
	v := "v" + strings.TrimPrefix(version, "v")
	if !semver.IsValid(v) {
		return ""
	}
	return v
}
