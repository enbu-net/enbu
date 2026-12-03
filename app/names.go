package app

// Parameters of errors, which the localized messages name.
const (
	paramHeads   = "heads"
	paramKey     = "key"
	paramName    = "name"
	paramPath    = "path"
	paramStorage = "storage"
)

// Messages of errors raised in more than one place.
const (
	msgCannotDelete           = "this storage cannot delete stored revisions"
	msgChangedWhileCompacting = "the environment changed while compacting; run compaction again"
	msgNotMember              = "device is not a member"
	msgInvalidEnvName         = "invalid environment name: use letters, digits, dots, dashes and underscores"
)

// schemeOCI is the storage URL scheme of an OCI registry.
const schemeOCI = "oci"

// headCacheDir is the folder of the head cache in the cache directory.
const headCacheDir = "heads"
