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
	paramAccount    = "account"
	paramCommand    = "command"
	paramFile       = "file"
	paramFlag       = "flag"
	paramOwner      = "owner"
	paramPackage    = "package"
	paramPath       = "path"
	paramReason     = "reason"
	paramSuggestion = "suggestion"
	paramUsage      = "usage"
)

var definitions = map[Code]definition{
	CodeInternal:                 {message: "An unexpected error occurred.", params: []string{}},
	CodeInvalidArgument:          {message: "The input is invalid.", params: []string{}, detailed: "{reason}"},
	CodeNotAuthenticated:         {message: "Sign in with GitHub to continue.", params: []string{}},
	CodeAccessDenied:             {message: "Access was denied.", params: []string{}},
	CodeGHCRAccessDenied:         {message: "GitHub did not let your account use {package}, where this workspace is stored. Ask an admin to add your GitHub account with write access (GitHub → {owner} → Packages → {package} → Package settings → Manage access), then run the command again. 'enbu auth status' shows which account enbu uses.", params: []string{paramOwner, paramPackage}},
	CodeEnrollmentExpired:        {message: "This join request has expired. Ask the device owner to create a new one.", params: []string{}},
	CodeEnrollmentNotYetValid:    {message: "This join request was created more than five minutes ahead of this device's clock. Check the date and time on both devices, then ask for a new request.", params: []string{}},
	CodeAuthExpired:              {message: "The authentication session expired. Try again.", params: []string{}},
	CodeNotInitialized:           {message: "Set up enbu for this folder first.", params: []string{}},
	CodeConflict:                 {message: "Review the conflicting changes before continuing.", params: []string{}},
	CodeUnavailable:              {message: "The required service is unavailable.", params: []string{}},
	CodeStorageURLInvalid:        {message: "The storage URL does not name a place enbu can use. Write it as oci://REGISTRY/OWNER/NAME in lower case, for example oci://ghcr.io/owner/name, or as s3://BUCKET/PREFIX.", params: []string{}},
	CodeNetworkUnreachable:       {message: "enbu could not reach the storage or GitHub. Check your network connection and the storage URL, then try again.", params: []string{}},
	CodeUntrusted:                {message: "Stored data failed verification.", params: []string{}},
	CodeEnrollmentRequired:       {message: "This device has not been approved for this workspace.", params: []string{}},
	CodeControlForked:            {message: "Review the concurrent membership or policy changes and choose a Control branch.", params: []string{}},
	CodeIdentityUnavailable:      {message: "No usable identity backend on this device. Run 'enbu doctor' for details.", params: []string{}},
	CodeAuthTPMAccessDenied:      {message: "Cannot access the TPM for GitHub credentials. Check TPM permissions with 'enbu doctor'.", params: []string{}},
	CodeAuthTPMRecovery:          {message: "The saved GitHub credentials cannot be opened. If the original TPM and files cannot be restored, run 'enbu auth reset --yes' and sign in again.", params: []string{}},
	CodeAuthBackendConflict:      {message: "ENBU_AUTH_BACKEND conflicts with saved GitHub credentials. Run 'enbu doctor' to inspect the store.", params: []string{}},
	CodeAuthPruneAccount:         {message: "The history cleanup was approved as {account}, not the GitHub account enbu is signed in with. Approve it again while GitHub in your browser is signed in to that same account.", params: []string{paramAccount}},
	CodeAuthExtraScopes:          {message: "GitHub granted enbu more permissions than it asked for, usually left over from an earlier approval. In GitHub, open Settings, Applications, Authorized OAuth Apps, revoke enbu, then sign in again.", params: []string{}},
	CodeKeyringLocked:            {message: "The OS keyring is locked. Unlock it (for example by logging in to the desktop) and try again.", params: []string{}},
	CodeUpdateUnverified:         {message: "The downloaded update failed signature verification and was not installed.", params: []string{}},
	CodeInstallFolderDenied:      {message: "enbu cannot write to {path}. Choose another folder, such as one inside your user folder, and install again.", params: []string{paramPath}},
	CodeInstallBusy:              {message: "Another enbu is installing, updating or running from this folder. Close every enbu window, start enbu once more if it has just updated, then install again.", params: []string{}},
	CodeFilePathInvalid:          {message: "enbu cannot keep a file at {path}. Use a relative path inside this folder with ordinary names, outside .git, editor settings and enbu's own files.", params: []string{paramPath}},
	CodeDotenvUnreadable:         {message: "enbu could not read the working file. Check that it exists and can be read, then try again.", params: []string{}},
	CodeDotenvInvalid:            {message: "Check the dotenv file, variable names, and duplicate keys.", params: []string{}},
	CodeDotenvChanged:            {message: "The working file changed. Close and reopen it before saving.", params: []string{}},
	CodeDotenvTooLarge:           {message: "The dotenv editor accepts files up to 64 KiB.", params: []string{}},
	CodeArtifactTrackingUnsaved:  {message: "The file was saved locally, but enbu could not save its tracking state. Fix the local write issue, then retry the same operation before pushing changes.", params: []string{}},
	CodeHistoryFull:              {message: "This workspace has recorded nearly as many file updates as one key change can carry. To keep room for an admin to remove devices, enbu stops new saves here, and a key change that no longer fits is refused. Create a new workspace and add the files there.", params: []string{}},
	CodeLocalChanges:             {message: "{path} has edits on this device that have not been sent. Send them, or move the file somewhere else, then try again.", params: []string{paramPath}},
	CodeFileTooLarge:             {message: "{path} exceeds the 64 KiB limit for enbu run.", params: []string{paramPath}},
	CodeUnknownCommand:           {message: "There is no such command. Run '{command} --help' to see the commands.", params: []string{paramCommand}},
	CodeUnknownCommandSuggestion: {message: "There is no such command. Did you mean '{suggestion}'?", params: []string{paramSuggestion}},
	CodeUsageInvalid:             {message: "The arguments do not fit this command. Usage: {usage}", params: []string{paramUsage}},
	CodeFlagUnknown:              {message: "{command} has no such option. Run '{command} --help' to see its options.", params: []string{paramCommand}},
	CodeFlagInvalid:              {message: "Option {flag} needs a valid value. Run '{command} --help' for details.", params: []string{paramCommand, paramFlag}},
	CodeOutputUnreadable:         {message: "{file} is not a dotenv file enbu can read.", params: []string{paramFile}},
}
