package wininstall

import (
	"testing"
)

func TestNewLayout(t *testing.T) {
	t.Parallel()
	l := NewLayout(`C:\Users\kota\AppData\Local\Programs\`, `C:\Users\kota\AppData\Roaming\Microsoft\Windows\Start Menu\Programs`)
	want := Layout{
		Dir:        `C:\Users\kota\AppData\Local\Programs\enbu`,
		Executable: `C:\Users\kota\AppData\Local\Programs\enbu\enbu-desktop.exe`,
		Shortcut:   `C:\Users\kota\AppData\Roaming\Microsoft\Windows\Start Menu\Programs\enbu.lnk`,
	}
	if l != want {
		t.Fatalf("NewLayout = %+v, want %+v", l, want)
	}
}

func TestChosenDir(t *testing.T) {
	t.Parallel()
	for picked, want := range map[string]string{
		`D:\Apps`:      `D:\Apps\enbu`,
		`D:\Apps\`:     `D:\Apps\enbu`,
		`D:\Apps\ENBU`: `D:\Apps\ENBU`,
		`D:\`:          `D:\enbu`,
		"/tmp/x":       "/tmp/x/enbu",
	} {
		if got := ChosenDir(picked); got != want {
			t.Errorf("ChosenDir(%q) = %q, want %q", picked, got, want)
		}
	}
}

func TestMoved(t *testing.T) {
	t.Parallel()
	l := NewLayout(`C:\L`, `C:\P`).Moved(`D:\Apps\enbu`)
	want := Layout{Dir: `D:\Apps\enbu`, Executable: `D:\Apps\enbu\enbu-desktop.exe`, Shortcut: `C:\P\enbu.lnk`}
	if l != want {
		t.Fatalf("Moved = %+v, want %+v", l, want)
	}
}

func TestLayoutHolds(t *testing.T) {
	t.Parallel()
	l := NewLayout(`C:\Users\u\AppData\Local\Programs`, `C:\P`)
	for _, tc := range []struct {
		path string
		want bool
	}{
		{`C:\Users\u\AppData\Local\Programs\enbu\enbu-desktop.exe`, true},
		{`c:\users\U\appdata\local\programs\ENBU\Enbu-Desktop.EXE`, true},
		{`C:/Users/u/AppData/Local/Programs/enbu/enbu-desktop.exe`, true},
		{`C:\Users\u\Downloads\enbu-desktop.exe`, false},
		{`C:\Users\u\AppData\Local\Programs\enbu\enbu-desktop.exe.old`, false},
	} {
		if got := l.Holds(tc.path); got != tc.want {
			t.Errorf("Holds(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestLayoutContains(t *testing.T) {
	t.Parallel()
	l := NewLayout(`C:\L`, `C:\P`)
	if !l.Contains(`c:\l\enbu\x.exe`) {
		t.Error("a file in the directory is not contained")
	}
	if l.Contains(`C:\L\enbu-other\x.exe`) || l.Contains(`C:\L\enbu`) {
		t.Error("a sibling or the directory itself is contained")
	}
}

func TestEntry(t *testing.T) {
	t.Parallel()
	l := NewLayout(`C:\L`, `C:\P`)
	values := map[string]Value{}
	for _, v := range Entry(l, "v1.2.3", 1025) {
		values[v.Name] = v
	}
	checks := map[string]string{
		"DisplayName":     "enbu",
		"DisplayVersion":  "1.2.3",
		"DisplayIcon":     `C:\L\enbu\enbu-desktop.exe,0`,
		"InstallLocation": `C:\L\enbu`,
		"UninstallString": `"C:\L\enbu\enbu-desktop.exe" --uninstall`,
	}
	for name, want := range checks {
		if got := values[name]; got.IsNumber || got.Text != want {
			t.Errorf("%s = %+v, want %q", name, got, want)
		}
	}
	if size := values["EstimatedSize"]; !size.IsNumber || size.Number != 2 {
		t.Errorf("EstimatedSize = %+v, want 2 KiB", size)
	}
	if v := values["NoModify"]; !v.IsNumber || v.Number != 1 {
		t.Errorf("NoModify = %+v", v)
	}
}

func TestKibibytes(t *testing.T) {
	t.Parallel()
	for size, want := range map[int64]uint32{-1: 0, 0: 0, 1: 1, 1024: 1, 1025: 2, 1 << 50: ^uint32(0)} {
		if got := kibibytes(size); got != want {
			t.Errorf("kibibytes(%d) = %d, want %d", size, got, want)
		}
	}
}

func TestClaimsProtocol(t *testing.T) {
	t.Parallel()
	l := NewLayout(`C:\L`, `C:\P`)
	for command, want := range map[string]bool{
		`"C:\L\enbu\enbu-desktop.exe" "%1"`:    true,
		`"C:\Downloads\enbu-desktop.exe" "%1"`: false,
		`C:\L\enbu\enbu-desktop.exe "%1"`:      false,
		`"`:                                    false,
		`""`:                                   false,
		``:                                     false,
	} {
		if got := l.ClaimsProtocol(command); got != want {
			t.Errorf("ClaimsProtocol(%q) = %v, want %v", command, got, want)
		}
	}
}

func TestPlan(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		installed bool
		have      string
		want      Action
	}{
		{false, "", ActionInstall},
		{false, "9.9.9", ActionInstall},
		{true, "", ActionReinstall},
		{true, "garbage", ActionReinstall},
		{true, "1.1.0", ActionUpdate},
		{true, "v1.2.0", ActionReinstall},
		{true, "1.2.0", ActionReinstall},
		{true, "1.3.0", ActionDowngrade},
	} {
		if got := Plan(tc.installed, tc.have, "v1.2.0"); got != tc.want {
			t.Errorf("Plan(%v, %q) = %s, want %s", tc.installed, tc.have, got, tc.want)
		}
	}
	if got := Plan(true, "1.0.0", "(unset)"); got != ActionReinstall {
		t.Errorf("a development build plans %s", got)
	}
}
