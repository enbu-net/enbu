package cli

// Flag names several commands share.
const (
	flagCreate   = "create"
	flagDelete   = "delete"
	flagDevice   = "device"
	flagEnv      = "env"
	flagName     = "name"
	flagRemove   = "remove"
	flagRestrict = "restrict"
	flagStorage  = "storage"
	flagYes      = "yes"
)

// Usage text of flags several commands share.
const (
	usageEnv    = "Environment to use (overrides current)"
	usageYes    = "Skip the confirmation"
	usageDevice = "Device id or fingerprint (skips the list)"
)

// Keys of --json output and error parameters.
const (
	keyAction        = "action"
	keyAuthenticated = "authenticated"
	keyCommand       = "command"
	keyDevice        = "device"
	keyDeviceID      = "device_id"
	keyEnvironment   = "environment"
	keyFiles         = "files"
	keyFingerprint   = "fingerprint"
	keyRemoved       = "removed"
	keyUsername      = "username"
	keyVersion       = "version"
)

// Values of the action key that name a member change.
const (
	actionApprove = "approve"
	actionRemove  = "remove"
)

// wordList names a flag, the subcommands that list and the action they report.
const wordList = "list"
