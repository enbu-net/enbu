package auth

// Credential backends, as ENBU_AUTH_BACKEND and the diagnosis name them.
const (
	backendAuto     = "auto"
	backendHardware = "hardware"
	backendKeyring  = "keyring"
	backendTPM      = "tpm"
)

// States of a credential backend in a diagnosis.
const (
	stateAvailable      = "available"
	stateUnavailable    = "unavailable"
	stateTPMAbsent      = "tpm_absent"
	stateTPMUnsupported = "tpm_unsupported"
)

// Operations on the account store, also sent across the Windows bridge.
const (
	opSave    = "save"
	opLoad    = "load"
	opList    = "list"
	opSwitch  = "switch"
	opDelete  = "delete"
	opMigrate = "migrate"
	opReset   = "reset"
)

const msgDeviceCodeExpired = "device code expired, please try again"
