package apperr

type definition struct {
	message string
	params  []string
	// detailed, when set, is the message used instead when the error carries
	// a reason: a sentence enbu wrote, never a value someone typed.
	detailed string
}

// The placeholders of the messages.
const (
	paramCommand     = "command"
	paramCount       = "count"
	paramFile        = "file"
	paramFlag        = "flag"
	paramIncarnation = "incarnation"
	paramKey         = "key"
	paramKeys        = "keys"
	paramLimit       = "limit"
	paramName        = "name"
	paramOwner       = "owner"
	paramPackage     = "package"
	paramPath        = "path"
	paramPaths       = "paths"
	paramReason      = "reason"
	paramSuggestion  = "suggestion"
	paramTargets     = "targets"
	paramTotal       = "total"
	paramUsage       = "usage"
)

var definitions = map[Code]definition{
	CodeImportConflict:           {message: "{count} variables already have different values: {keys}. Use --overwrite to replace them.", params: []string{paramCount, paramKeys}},
	CodeInternal:                 {message: "An unexpected error occurred.", params: []string{}},
	CodeInvalidArgument:          {message: "The input is invalid.", params: []string{}, detailed: "{reason}"},
	CodeNotAuthenticated:         {message: "Sign in with GitHub to continue.", params: []string{}},
	CodeAccessDenied:             {message: "Access was denied.", params: []string{}},
	CodeGHCRAccessDenied:         {message: "GitHub did not let your account use {package}, where this workspace is stored. Ask an admin to add your GitHub account with write access (GitHub → {owner} → Packages → {package} → Package settings → Manage access), then run the command again. 'enbu auth status' shows which account enbu uses.", params: []string{paramOwner, paramPackage}},
	CodeAuthExpired:              {message: "The authentication session expired. Try again.", params: []string{}},
	CodeNotInitialized:           {message: "This device has not joined the workspace in this folder yet. Run 'enbu join CODE' with the invite code an admin sent you, or 'enbu init' in an empty folder to start a new workspace.", params: []string{}},
	CodeConfigNotFound:           {message: "No enbu.toml was found in this folder or the folders above it. Run 'enbu init' to start a workspace, or 'enbu join CODE' with the invite code an admin sent you.", params: []string{}},
	CodeConfigProtected:          {message: "\"{key}\" in enbu.toml cannot be changed here: it decides which members the workspace trusts or where secrets are stored.", params: []string{paramKey}},
	CodeInviteInvalid:            {message: "This is not an enbu invite code. Copy the whole code again from the admin's message.", params: []string{}},
	CodeInviteOtherWorkspace:     {message: "This folder already belongs to another workspace. Choose another folder for this invite.", params: []string{}},
	CodeEnvironmentMissing:       {message: "Environment \"{name}\" does not exist.", params: []string{paramName}},
	CodeEnvironmentExists:        {message: "Environment \"{name}\" already exists.", params: []string{paramName}},
	CodePurgeIncomplete:          {message: "\"{name}\" was deleted, but its stored revisions remain. Run enbu switch --purge-incarnation {incarnation} to delete them.", params: []string{paramName, paramIncarnation}},
	CodeVariableMissing:          {message: "Variable \"{key}\" does not exist.", params: []string{paramKey}},
	CodeVariableExists:           {message: "Variable \"{key}\" already exists.", params: []string{paramKey}},
	CodeVariableNameInvalid:      {message: "{key} is not a variable name a key-value file can hold. Use Unicode letters, numbers, marks, and underscores, starting with a letter or underscore. For an existing variable, add its value under a valid name, then delete the old name.", params: []string{paramKey}},
	CodeArtifactNotFound:         {message: "The requested secrets were not found.", params: []string{}},
	CodeConflict:                 {message: "The environment changed remotely. Try again.", params: []string{}},
	CodeUnavailable:              {message: "The required service is unavailable.", params: []string{}},
	CodeNotMember:                {message: "This device is not a member of this workspace: an admin has not approved it yet, or removed it. Run 'enbu join' to ask to be let in.", params: []string{}},
	CodeUntrusted:                {message: "Stored data failed signature verification and was not used.", params: []string{}},
	CodeRollback:                 {message: "Storage shows less than this device already accepted. It may be a delayed listing; try again.", params: []string{}},
	CodeIncompatibleStorage:      {message: "This storage was created without a workspace control. Use an empty location.", params: []string{}},
	CodeEditConflict:             {message: "Concurrent edits changed the same variable or file differently. Nothing was lost; choose a value to continue.", params: []string{}},
	CodeControlForked:            {message: "Two admins changed the members at the same time. Nothing else can proceed until an admin of both changes opens enbu, which joins them.", params: []string{}},
	CodeControlUnjoinable:        {message: "The members were changed in ways no device may join, as when the only two admins removed each other. An admin starts a new workspace in a new storage location ('enbu init --storage NEW_LOCATION' in a folder without enbu.toml) and invites everyone again; each member joins with 'enbu join CODE'.", params: []string{}},
	CodeRemovalWriteRace:         {message: "The member was removed. For each resource and revision below, run enbu history review --env RESOURCE REVISION. Run enbu push in any other environment that could not be re-encrypted.\n{targets}", params: []string{paramTargets}},
	CodeRecoveryPreviewChanged:   {message: "The workspace changed since the recovery preview. Review the revision again.", params: []string{}},
	CodeReencryptIncomplete:      {message: "Membership changed, but some secrets are not re-encrypted yet. Run the same command again, or enbu push in each environment, to finish.", params: []string{}},
	CodeStorageMoved:             {message: "An admin moved this workspace to {storage}, and this device could not move there. Check that this device can reach that storage and has access to it, then run the command again.", params: []string{"storage"}},
	CodeKeyNotShared:             {message: "This device may read this environment now, but its key has not been shared with it yet. It is shared the next time someone who can read the environment sends changes to it.", params: []string{}},
	CodeNoReaderLeft:             {message: "This change would leave nobody able to read \"{name}\", so its secrets would be lost for good. Keep at least one member who can read it, or purge the environment first.", params: []string{paramName}},
	CodeTrustRootChanged:         {message: "enbu.toml names a different trust root (control_genesis) than this device trusts for this workspace. Do not continue unless an admin confirms out of band that they re-created the workspace; then accept the new root ('enbu init --accept-new-genesis').", params: []string{}},
	CodeIdentityUnavailable:      {message: "No usable identity backend on this device. Run 'enbu doctor' for details.", params: []string{}},
	CodeAuthTPMAccessDenied:      {message: "Cannot access the TPM for GitHub credentials. Check TPM permissions with 'enbu doctor'.", params: []string{}},
	CodeAuthTPMRecovery:          {message: "The saved GitHub credentials cannot be opened. If the original TPM and files cannot be restored, run 'enbu auth reset --yes' and sign in again.", params: []string{}},
	CodeAuthBackendConflict:      {message: "ENBU_AUTH_BACKEND conflicts with saved GitHub credentials. Run 'enbu doctor' to inspect the store.", params: []string{}},
	CodeKeyringLocked:            {message: "The OS keyring is locked. Unlock it (for example by logging in to the desktop) and try again.", params: []string{}},
	CodeUpdateUnverified:         {message: "The downloaded update failed signature verification and was not installed.", params: []string{}},
	CodeFilePathInvalid:          {message: "enbu cannot keep a file at {path}. Use a relative path inside this folder with ordinary names, outside .git, editor settings and enbu's own files.", params: []string{paramPath}},
	CodeFileTooLarge:             {message: "{path} is too large: an environment holds files of up to {limit} each, and {total} in all.", params: []string{paramPath, paramLimit, paramTotal}},
	CodeFileMissing:              {message: "File \"{path}\" is not in this environment.", params: []string{paramPath}},
	CodeFileConflict:             {message: "{paths} changed here and in the environment in ways enbu cannot merge. Nothing was sent. See what each side changed with enbu diff, keep your version where they disagree with push --force, or take the environment's with pull --replace.", params: []string{paramPaths}},
	CodeUnknownCommand:           {message: "There is no such command. Run '{command} --help' to see the commands.", params: []string{paramCommand}},
	CodeUnknownCommandSuggestion: {message: "There is no such command. Did you mean '{suggestion}'?", params: []string{paramSuggestion}},
	CodeUsageInvalid:             {message: "The arguments do not fit this command. Usage: {usage}", params: []string{paramUsage}},
	CodeFlagUnknown:              {message: "{command} has no such option. Run '{command} --help' to see its options.", params: []string{paramCommand}},
	CodeFlagInvalid:              {message: "Option {flag} needs a valid value. Run '{command} --help' for details.", params: []string{paramCommand, paramFlag}},
	CodeOutputUnreadable:         {message: "{file} is not a dotenv file enbu can read. Pull again and overwrite it to replace its content.", params: []string{paramFile}},
}
