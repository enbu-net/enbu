//go:build windows

package wininstall

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Registry keys below HKEY_CURRENT_USER.
const (
	// uninstallKey holds the entry under Settings > Apps.
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\net.enbu.desktop`
	// protocolCommandKey is where the app registers itself as the enbu://
	// handler (desktop/wails/protocol_windows.go).
	protocolCommandKey = `Software\Classes\enbu\shell\open\command`
	protocolKey        = `Software\Classes\enbu`
)

// Locate finds this user's installation: enbu in the per-user Programs
// folder (FOLDERID_UserProgramFiles, %LOCALAPPDATA%\Programs unless
// redirected) and the Start menu Programs folder, as the shell names them
// (not from the environment, which a launcher can change).
func Locate() (Layout, error) {
	// Only the path: the folder may not exist yet, and Install creates the
	// directory the person actually chose.
	apps, err := windows.KnownFolderPath(windows.FOLDERID_UserProgramFiles, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return Layout{}, fmt.Errorf("finding the per-user Programs folder: %w", err)
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_Programs, windows.KF_FLAG_DEFAULT)
	if err != nil {
		return Layout{}, fmt.Errorf("finding the Start menu folder: %w", err)
	}
	return NewLayout(apps, programs), nil
}

// Windows is the System of this user's Windows session.
type Windows struct {
	// prefix places every key below another key of HKEY_CURRENT_USER, so a
	// test writes to a throwaway key; empty in the app.
	prefix string
}

var _ System = Windows{}

func (w Windows) key(name string) string {
	if w.prefix == "" {
		return name
	}
	return w.prefix + `\` + name
}

func (w Windows) EntryVersion() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, w.key(uninstallKey), registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer func() { _ = k.Close() }()
	version, _, err := k.GetStringValue("DisplayVersion")
	if err != nil {
		return "", true
	}
	return version, true
}

func (w Windows) InstallLocation() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, w.key(uninstallKey), registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer func() { _ = k.Close() }()
	dir, _, err := k.GetStringValue("InstallLocation")
	return dir, err == nil
}

func (w Windows) WriteEntry(values []Value) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, w.key(uninstallKey), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()
	for _, v := range values {
		if v.IsNumber {
			err = k.SetDWordValue(v.Name, v.Number)
		} else {
			err = k.SetStringValue(v.Name, v.Text)
		}
		if err != nil {
			return fmt.Errorf("setting %s: %w", v.Name, err)
		}
	}
	return nil
}

func (w Windows) DeleteEntry() error {
	return deleteKey(w.key(uninstallKey))
}

func (w Windows) ProtocolCommand() (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, w.key(protocolCommandKey), registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer func() { _ = k.Close() }()
	command, _, err := k.GetStringValue("")
	return command, err == nil
}

// DeleteProtocol removes the handler's keys from the deepest up: the
// registry deletes only keys without subkeys.
func (w Windows) DeleteProtocol() error {
	key := protocolCommandKey
	for {
		if err := deleteKey(w.key(key)); err != nil {
			return err
		}
		if strings.EqualFold(key, protocolKey) {
			return nil
		}
		key = key[:strings.LastIndex(key, `\`)]
	}
}

func deleteKey(key string) error {
	if err := registry.DeleteKey(registry.CURRENT_USER, key); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// CreateShortcut writes a .lnk through the shell's WScript.Shell object,
// which saves the link the way Explorer does.
func (Windows) CreateShortcut(shortcut, target, dir string) error {
	// COM objects belong to the thread that created them.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		var oleErr *ole.OleError
		// S_FALSE: COM was already initialized on this thread.
		if !errors.As(err, &oleErr) || oleErr.Code() != 1 {
			return err
		}
	}
	defer ole.CoUninitialize()
	unknown, err := oleutil.CreateObject("WScript.Shell")
	if err != nil {
		return err
	}
	defer unknown.Release()
	shell, err := unknown.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		return err
	}
	defer shell.Release()
	created, err := oleutil.CallMethod(shell, "CreateShortcut", shortcut)
	if err != nil {
		return err
	}
	link := created.ToIDispatch()
	defer link.Release()
	for name, value := range map[string]string{
		"TargetPath":       target,
		"WorkingDirectory": dir,
		"IconLocation":     target + ",0",
		"Description":      displayName,
	} {
		if _, err := oleutil.PutProperty(link, name, value); err != nil {
			return fmt.Errorf("setting %s: %w", name, err)
		}
	}
	_, err = oleutil.CallMethod(link, "Save")
	return err
}

// renameNoReplace gives the file at from the name to, failing if to exists:
// MoveFileEx without MOVEFILE_REPLACE_EXISTING. Unlike a hard link it works
// on every file system, exFAT and FAT32 included. Both paths go in extended
// form, as os.Rename does, so a moved-away path past MAX_PATH still returns.
func renameNoReplace(from, to string) error {
	src, err := extendedPath(from)
	if err != nil {
		return err
	}
	dst, err := extendedPath(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, 0)
}

// extendedPath turns path into the \\?\ form, which skips the MAX_PATH
// limit and every normalization, so the path is made absolute and clean
// first.
func extendedPath(path string) (*uint16, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return windows.UTF16PtrFromString(extendedForm(abs))
}

// extendedForm gives a clean absolute path its \\?\ form: \\?\UNC\ for a
// share, nothing to add for a path already in device form.
func extendedForm(abs string) string {
	switch {
	case strings.HasPrefix(abs, `\\?\`), strings.HasPrefix(abs, `\\.\`):
		return abs
	case strings.HasPrefix(abs, `\\`):
		return `\\?\UNC\` + abs[2:]
	default:
		return `\\?\` + abs
	}
}
