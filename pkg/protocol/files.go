package protocol

// FileState is how a file here compares with the environment.
type FileState string

const (
	FileSynced    FileState = "synced"    // the same here and in the environment
	FileChanged   FileState = "changed"   // changed here: push sends it
	FileOutdated  FileState = "outdated"  // changed in the environment: pull brings it
	FileDiverged  FileState = "diverged"  // changed here and in the environment: push merges them
	FileNew       FileState = "new"       // in the environment, not here yet: pull asks before writing it
	FileMissing   FileState = "missing"   // written here before and gone since: pull writes it again
	FileUntracked FileState = "untracked" // a file enbu did not write is in the way: pull --replace overwrites it, push sends it
	FileRemoved   FileState = "removed"   // no longer in the environment: pull removes the copy here if nobody changed it
)

// Pushable reports whether a push that names no file sends a file in state s:
// one changed here. An untracked file is sent only when a person names it.
func (s FileState) Pushable() bool { return s == FileChanged || s == FileDiverged }

// Local is what a device finds at a file's path.
type Local int

const (
	// LocalAbsent: nothing is there.
	LocalAbsent Local = iota
	// LocalBlocked: something enbu cannot read as a file is there (a
	// folder, a link, an unreadable file).
	LocalBlocked
	// LocalFile: a regular file is there; FileFacts.Here is its digest.
	LocalFile
)

// FileFacts is what the state of one file depends on. Digests are opaque.
type FileFacts struct {
	// There is the digest of the file in the environment; empty when the
	// environment does not hold it.
	There string
	// Recorded is the digest of what enbu last wrote or sent here; empty
	// when this device never did.
	Recorded string
	Local    Local
	Here     string
}

// ClassifyFile tells how a file here compares with the environment.
func ClassifyFile(f FileFacts) FileState {
	known := f.Recorded != ""
	switch {
	case f.There == "":
		return FileRemoved
	case f.Local == LocalAbsent && known:
		return FileMissing
	case f.Local == LocalAbsent:
		return FileNew
	case f.Local == LocalBlocked:
		return FileUntracked
	case f.Here == f.There:
		return FileSynced
	case !known:
		return FileUntracked
	case f.Here == f.Recorded:
		return FileOutdated
	case f.There == f.Recorded:
		return FileChanged
	}
	return FileDiverged
}
