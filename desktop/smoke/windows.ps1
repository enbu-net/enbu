# Windows PowerShell 5.1: UI Automation uses the Windows .NET Framework APIs.
# Run only on a disposable runner. No account, test-side registry changes,
# browser debug port, remote storage, or test mode in the application. The
# WebView pointer is confined to an app-owned UIA target and native hit test.
param(
    [switch]$Probe,
    [string]$App,
    [string]$Diagnostics,
    [string]$UnsavedCloseFixture,
    [string]$UnsavedCloseCLI,
    # -App is a release-versioned download: install it with its own setup
    # screen, open the installed app, then uninstall it the way Settings >
    # Apps does.
    [switch]$Install
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, WindowsBase
$references = [System.Windows.Automation.AutomationElement].Assembly.Location, `
    [System.Windows.Automation.ControlType].Assembly.Location, [Windows.Rect].Assembly.Location, `
    [Microsoft.Win32.SafeHandles.SafeProcessHandle].Assembly.Location
Add-Type -ReferencedAssemblies $references -TypeDefinition @'
using System;
using Microsoft.Win32.SafeHandles;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
using System.Windows;
using System.Windows.Automation;

public static class EnbuDesktopSmoke {
    [DllImport("advapi32.dll", EntryPoint = "CredDeleteW", CharSet = CharSet.Unicode, ExactSpelling = true, SetLastError = true)]
    static extern bool CredDelete(string target, uint type, uint flags);

    // Only this fixture's validated saved reference is ever passed here.
    // CredDelete addresses one generic record without reading its blob.
    public static void RetireFixtureCredential(string reference) {
        if (reference == null || reference.Length != 48)
            throw new InvalidOperationException("Invalid native fixture keyring reference");
        foreach (char ch in reference) {
            if (!(ch >= '0' && ch <= '9') && !(ch >= 'a' && ch <= 'f'))
                throw new InvalidOperationException("Invalid native fixture keyring reference");
        }
        string target = "enbu-identity-v1:" + reference;
        const uint genericCredential = 1;
        const int notFound = 1168;
        if (!CredDelete(target, genericCredential, 0)) {
            int error = Marshal.GetLastWin32Error();
            if (error != notFound)
                throw new InvalidOperationException("Fixture credential retirement failed, Windows code " + error);
            return; // Already absent, confirmed for this exact target.
        }
        if (CredDelete(target, genericCredential, 0))
            throw new InvalidOperationException("Fixture credential reappeared during absence verification");
        int verification = Marshal.GetLastWin32Error();
        if (verification != notFound)
            throw new InvalidOperationException("Fixture credential absence was not confirmed, Windows code " + verification);
    }

    [DllImport("user32.dll", SetLastError = true)]
    static extern IntPtr OpenInputDesktop(uint flags, bool inherit, uint access);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    static extern bool GetUserObjectInformation(IntPtr handle, int index, StringBuilder value, int length, out int needed);
    [DllImport("user32.dll")]
    static extern bool CloseDesktop(IntPtr handle);
    [DllImport("user32.dll")]
    public static extern bool PrintWindow(IntPtr window, IntPtr destination, uint flags);
    delegate bool EnumWindow(IntPtr hwnd, IntPtr parameter);
    [DllImport("user32.dll")]
    static extern bool EnumWindows(EnumWindow callback, IntPtr parameter);
    [DllImport("user32.dll")]
    static extern uint GetWindowThreadProcessId(IntPtr hwnd, out uint process);
    [DllImport("user32.dll")]
    static extern bool IsWindowVisible(IntPtr hwnd);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    static extern int GetWindowText(IntPtr hwnd, StringBuilder value, int length);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    static extern int GetClassName(IntPtr hwnd, StringBuilder value, int length);

    public sealed class OwnedWindow {
        public IntPtr Handle;
        public bool Visible;
        public string Title;
        public string ClassName;
    }

    public static OwnedWindow[] WindowsFor(int pid) {
        var owned = new List<OwnedWindow>();
        EnumWindows((handle, unused) => {
            uint process;
            GetWindowThreadProcessId(handle, out process);
            if (process == (uint)pid) {
                var title = new StringBuilder(256);
                var type = new StringBuilder(256);
                GetWindowText(handle, title, title.Capacity);
                GetClassName(handle, type, type.Capacity);
                owned.Add(new OwnedWindow {
                    Handle = handle, Visible = IsWindowVisible(handle),
                    Title = title.ToString(), ClassName = type.ToString(),
                });
            }
            return true;
        }, IntPtr.Zero);
        return owned.ToArray();
    }

    [StructLayout(LayoutKind.Sequential)]
    struct NativePoint { public int X, Y; }
    [StructLayout(LayoutKind.Sequential)]
    struct MouseInput {
        public int X, Y;
        public uint Data, Flags, Time;
        public UIntPtr ExtraInfo;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct MouseEvent {
        public uint Type;
        public MouseInput Mouse;
    }

    [DllImport("user32.dll")]
    static extern IntPtr SetThreadDpiAwarenessContext(IntPtr context);
    [DllImport("user32.dll")]
    static extern IntPtr WindowFromPoint(NativePoint point);
    [DllImport("user32.dll")]
    static extern IntPtr GetAncestor(IntPtr window, uint relation);
    [DllImport("user32.dll")]
    static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")]
    public static extern bool IsIconic(IntPtr window);
    [DllImport("user32.dll")]
    static extern bool ShowWindowAsync(IntPtr window, int command);

    public static void MinimiseOwnedWindow(IntPtr window, int pid) {
        uint owner;
        GetWindowThreadProcessId(window, out owner);
        if (window == IntPtr.Zero || owner != (uint)pid || !IsWindowVisible(window) ||
            GetForegroundWindow() != window)
            throw new InvalidOperationException("Refusing to minimise an inactive or unowned window");
        if (!ShowWindowAsync(window, 6)) // SW_MINIMIZE
            throw new InvalidOperationException("Windows rejected the minimise request");
    }

    public static bool IsForegroundWindow(IntPtr window) {
        return window != IntPtr.Zero && GetForegroundWindow() == window;
    }

    public static void RestoreOwnedWindowForPicker(IntPtr window, int pid) {
        uint owner;
        GetWindowThreadProcessId(window, out owner);
        if (window == IntPtr.Zero || owner != (uint)pid || !IsWindowVisible(window))
            throw new InvalidOperationException("Refusing picker recovery on an unowned window");
        if (IsIconic(window) && !ShowWindowAsync(window, 9)) // SW_RESTORE
            throw new InvalidOperationException("Windows rejected picker recovery");
    }
    [DllImport("user32.dll")]
    static extern bool SetForegroundWindow(IntPtr window);
    [DllImport("user32.dll")]
    static extern bool SetCursorPos(int x, int y);
    [DllImport("user32.dll")]
    static extern bool GetCursorPos(out NativePoint point);
    [DllImport("user32.dll", SetLastError = true)]
    static extern uint SendInput(uint count, MouseEvent[] events, int itemSize);

    [StructLayout(LayoutKind.Sequential)]
    struct ScreenRect { public int Left, Top, Right, Bottom; }

    [StructLayout(LayoutKind.Sequential)]
    struct GuiThreadInfo {
        public uint Size, Flags;
        public IntPtr Active, Focus, Capture, MenuOwner, MoveSize, Caret;
        public ScreenRect CaretRect;
    }

    [DllImport("user32.dll")]
    static extern bool GetGUIThreadInfo(uint thread, ref GuiThreadInfo info);
    [DllImport("user32.dll")]
    static extern IntPtr GetWindow(IntPtr window, uint relation);
    [DllImport("user32.dll")]
    static extern bool IsChild(IntPtr parent, IntPtr child);
    [DllImport("user32.dll")]
    static extern bool IsWindowEnabled(IntPtr window);
    [DllImport("user32.dll")]
    static extern bool GetWindowRect(IntPtr window, out ScreenRect rect);
    [DllImport("user32.dll", EntryPoint = "GetWindowLongW")]
    static extern int GetWindowLong(IntPtr window, int index);
    [DllImport("user32.dll")]
    static extern IntPtr GetDlgItem(IntPtr parent, int id);
    [DllImport("user32.dll")]
    static extern bool PostMessage(IntPtr window, uint message, IntPtr wParam, IntPtr lParam);

    // PressDialogButton clicks the message box button with this control ID
    // (IDOK 1, IDCANCEL 2, IDYES 6) the way the button reports a click.
    public static bool PressDialogButton(IntPtr dialog, int id) {
        IntPtr button = GetDlgItem(dialog, id);
        if (button == IntPtr.Zero || !IsWindowVisible(button))
            return false;
        const uint command = 0x0111; // WM_COMMAND, BN_CLICKED in the high word
        return PostMessage(dialog, command, (IntPtr)id, button);
    }
    [DllImport("user32.dll", CharSet = CharSet.Unicode, ExactSpelling = true, EntryPoint = "SendMessageTimeoutW")]
    static extern IntPtr WriteWindowText(IntPtr window, uint message, UIntPtr max, string text,
        uint flags, uint timeout, out UIntPtr result);
    [DllImport("user32.dll", CharSet = CharSet.Unicode, ExactSpelling = true, EntryPoint = "SendMessageTimeoutW")]
    static extern IntPtr ReadWindowText(IntPtr window, uint message, UIntPtr max, StringBuilder text,
        uint flags, uint timeout, out UIntPtr result);

    static bool OwnedNativeChild(IntPtr dialog, IntPtr window, int pid, uint thread) {
        if (window == IntPtr.Zero || !IsChild(dialog, window) || !IsWindowVisible(window))
            return false;
        uint owner;
        return GetWindowThreadProcessId(window, out owner) == thread && owner == (uint)pid;
    }

    static string NativeClass(IntPtr window) {
        var name = new StringBuilder(128);
        return GetClassName(window, name, name.Capacity) > 0 ? name.ToString() : "(not available)";
    }

    static bool FolderEditAboveConfirm(ScreenRect edit, ScreenRect confirm) {
        int height = confirm.Bottom - confirm.Top;
        int gap = confirm.Top - edit.Bottom;
        return height > 0 && confirm.Right > confirm.Left && edit.Bottom > edit.Top &&
            edit.Left <= confirm.Left && edit.Right >= confirm.Right && gap >= 0 && gap <= height;
    }

    static uint ActiveOwnedDialogThread(IntPtr main, IntPtr dialog, int pid) {
        const uint ownedWindow = 4; // GW_OWNER
        uint mainPid, dialogPid;
        GetWindowThreadProcessId(main, out mainPid);
        uint dialogThread = GetWindowThreadProcessId(dialog, out dialogPid);
        if (dialogThread == 0 || dialogPid != (uint)pid || mainPid != (uint)pid ||
            GetWindow(dialog, ownedWindow) != main || GetForegroundWindow() != dialog)
            throw new InvalidOperationException("The staged enbu dialog is not the active owned modal");
        return dialogThread;
    }

    [DllImport("user32.dll", EntryPoint = "PostMessageW", ExactSpelling = true, SetLastError = true)]
    static extern bool PostMessage(IntPtr window, uint message, UIntPtr wParam, IntPtr lParam);

    [DllImport("user32.dll", EntryPoint = "SendMessageTimeoutW", ExactSpelling = true)]
    static extern IntPtr DispatchMainClose(IntPtr window, uint message, UIntPtr wParam, IntPtr lParam,
        uint flags, uint timeout, out UIntPtr result);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern uint GetProcessId(SafeProcessHandle process);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern uint WaitForSingleObject(SafeProcessHandle process, uint milliseconds);
    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetExitCodeProcess(SafeProcessHandle process, out uint exitCode);

    public static uint CloseOwnedWindowAndReadExit(IntPtr window, int pid, SafeProcessHandle process) {
        uint owner;
        GetWindowThreadProcessId(window, out owner);
        if (window == IntPtr.Zero || owner != (uint)pid || !IsWindowVisible(window) ||
            GetAncestor(window, 2) != window || process == null || process.IsInvalid || process.IsClosed ||
            GetProcessId(process) != (uint)pid) // GA_ROOT, original retained process
            throw new InvalidOperationException("The close target is no longer the original staged enbu window and process");
        if (!PostMessage(window, 0x0010, UIntPtr.Zero, IntPtr.Zero)) // WM_CLOSE
            throw new InvalidOperationException("Windows rejected close on the original staged enbu window");
        uint wait = WaitForSingleObject(process, 5000);
        if (wait == 0x102) // WAIT_TIMEOUT
            throw new TimeoutException("Original enbu process did not exit after native close");
        uint exit;
        if (wait != 0 || !GetExitCodeProcess(process, out exit)) // WAIT_OBJECT_0
            throw new InvalidOperationException("Could not read an explicit exit status from the original process");
        return exit;
    }

    public static uint StagedProcessExitCode(SafeProcessHandle process, int pid) {
        uint code;
        if (process == null || process.IsInvalid || process.IsClosed ||
            GetProcessId(process) != (uint)pid || WaitForSingleObject(process, 0) != 0 ||
            !GetExitCodeProcess(process, out code))
            throw new InvalidOperationException("No explicit exit status from the original staged process handle");
        return code;
    }

    public static bool CloseOwnedMainWindow(IntPtr window, int pid) {
        uint owner;
        GetWindowThreadProcessId(window, out owner);
        if (window == IntPtr.Zero || owner != (uint)pid || !IsWindowVisible(window) ||
            GetAncestor(window, 2) != window || GetForegroundWindow() != window) // GA_ROOT
            throw new InvalidOperationException("Native close target is not the staged app's foreground main window");
        UIntPtr ignored;
        // Same synchronous WM_CLOSE both times. The second may destroy its
        // recipient while it is returning; the caller requires actual exit.
        return DispatchMainClose(window, 0x0010, UIntPtr.Zero, IntPtr.Zero, 3, 1500, out ignored) != IntPtr.Zero;
    }

    static string VisibleButtonCaption(string caption) {
        var text = new StringBuilder(caption.Length);
        for (int i = 0; i < caption.Length; ++i) {
            if (caption[i] == '&' && i + 1 < caption.Length) {
                if (caption[i + 1] != '&') continue; // mnemonic, not part of the caption
                ++i; // doubled ampersand is a literal
            }
            text.Append(caption[i]);
        }
        return text.ToString().Trim();
    }

    static IntPtr VerifiedPickerCommand(IntPtr main, IntPtr dialog, int pid, int command, bool requireEnabled) {
        if (command != 1 && command != 2) throw new InvalidOperationException("Unsupported native picker command");
        uint thread = ActiveOwnedDialogThread(main, dialog, pid);
        IntPtr button = GetDlgItem(dialog, command); // IDOK or IDCANCEL, never an edit-control guess
        if (!OwnedNativeChild(dialog, button, pid, thread) ||
            !String.Equals(NativeClass(button), "Button", StringComparison.OrdinalIgnoreCase))
            throw new InvalidOperationException("The standard native picker command has no owned visible Button HWND");
        var caption = new StringBuilder(128);
        UIntPtr copied;
        const uint flags = 0x23; // SMTO_BLOCK | SMTO_ABORTIFHUNG | SMTO_ERRORONEXIT
        if (ReadWindowText(button, 0x000D, new UIntPtr((uint)caption.Capacity), caption, flags, 1000, out copied) == IntPtr.Zero ||
            copied.ToUInt64() != (ulong)caption.Length || caption.Length >= caption.Capacity - 1)
            throw new InvalidOperationException("Cannot read the native picker button caption");
        string expected = command == 1 ? "Select Folder" : "Cancel";
        if (!String.Equals(VisibleButtonCaption(caption.ToString()), expected, StringComparison.OrdinalIgnoreCase))
            throw new InvalidOperationException("The native picker command did not read back the expected caption");
        if (requireEnabled && !IsWindowEnabled(button))
            throw new InvalidOperationException("The exact owned native picker command is not enabled");
        return button;
    }

    public static IntPtr ObservePickerCommand(IntPtr main, IntPtr dialog, int pid, int command, bool requireEnabled, out string reason) {
        try {
            IntPtr button = VerifiedPickerCommand(main, dialog, pid, command, requireEnabled);
            reason = "";
            return button;
        } catch (InvalidOperationException e) {
            reason = e.Message;
            return IntPtr.Zero;
        }
    }

    public static void PressOwnedPickerCommand(IntPtr main, IntPtr dialog, int pid, int command, IntPtr expected) {
        IntPtr button = VerifiedPickerCommand(main, dialog, pid, command, true);
        if (button != expected || GetDlgItem(dialog, command) != button ||
            GetForegroundWindow() != dialog || !IsWindowEnabled(button))
            throw new InvalidOperationException("The active owned native picker command changed before activation");
        // BM_CLICK is the standard Button click. Queue it only to the verified
        // HWND; the driver independently waits for the modal to close.
        if (!PostMessage(button, 0x00F5, UIntPtr.Zero, IntPtr.Zero))
            throw new InvalidOperationException("Windows rejected the owned native picker button click");
    }

    static IntPtr VerifiedFolderEdit(IntPtr main, IntPtr dialog, IntPtr confirm, int pid) {
        uint dialogThread = ActiveOwnedDialogThread(main, dialog, pid);
        if (VerifiedPickerCommand(main, dialog, pid, 1, false) != confirm)
            throw new InvalidOperationException("The checked Select Folder button is not the native modal's IDOK");

        // The UIA provider calls focus a Pane and exposes no Folder label.
        // Use the documented native keyboard focus and caret HWNDs instead.
        var info = new GuiThreadInfo { Size = (uint)Marshal.SizeOf(typeof(GuiThreadInfo)) };
        if (!GetGUIThreadInfo(dialogThread, ref info) || info.Active != dialog ||
            (info.Flags & 0x1e) != 0)
            throw new InvalidOperationException("Cannot observe ordinary active native focus in the owned picker");
        if (!OwnedNativeChild(dialog, info.Focus, pid, dialogThread) ||
            !OwnedNativeChild(dialog, info.Caret, pid, dialogThread))
            throw new InvalidOperationException("The owned native picker did not expose both a focus HWND and a caret HWND");

        string focusClass = NativeClass(info.Focus), caretClass = NativeClass(info.Caret);
        IntPtr edit;
        if (String.Equals(focusClass, "Edit", StringComparison.OrdinalIgnoreCase) &&
            (info.Focus == info.Caret || IsChild(info.Focus, info.Caret)))
            edit = info.Focus;
        else if (String.Equals(caretClass, "Edit", StringComparison.OrdinalIgnoreCase) &&
                 IsChild(info.Focus, info.Caret))
            edit = info.Caret;
        else
            throw new InvalidOperationException("No standard Edit on the owned focus/caret chain: focus=" +
                focusClass + "; caret=" + caretClass);

        ScreenRect editRect, confirmRect;
        int style = GetWindowLong(edit, -16); // GWL_STYLE
        const int visibleChild = 0x50000000; // WS_VISIBLE | WS_CHILD
        if (!IsWindowEnabled(edit) || (style & visibleChild) != visibleChild || (style & 0x0800) != 0 || // ES_READONLY
            !GetWindowRect(edit, out editRect) || !GetWindowRect(confirm, out confirmRect) ||
            !FolderEditAboveConfirm(editRect, confirmRect))
            throw new InvalidOperationException("The focused writable Edit does not match the chooser footer above Select Folder");
        return edit;
    }

    public static bool ObserveOwnedPickerFolder(IntPtr main, IntPtr dialog, IntPtr confirm, int pid, out string reason) {
        try {
            VerifiedFolderEdit(main, dialog, confirm, pid);
            reason = "";
            return true;
        } catch (InvalidOperationException e) {
            reason = e.Message;
            return false;
        }
    }

    public static void SetOwnedPickerFolder(IntPtr main, IntPtr dialog, IntPtr confirm, int pid, string path) {
        // Do not send physical keys or clipboard input. Limit the two standard
        // system messages to the distinct, validated Edit HWND.
        const uint flags = 0x23; // SMTO_BLOCK | SMTO_ABORTIFHUNG | SMTO_ERRORONEXIT
        IntPtr edit = VerifiedFolderEdit(main, dialog, confirm, pid);
        if (VerifiedFolderEdit(main, dialog, confirm, pid) != edit)
            throw new InvalidOperationException("Native picker edit changed before writing the fixture path");
        UIntPtr wrote;
        if (WriteWindowText(edit, 0x000C, UIntPtr.Zero, path, flags, 1000, out wrote) == IntPtr.Zero ||
            wrote == UIntPtr.Zero) // WM_SETTEXT
            throw new InvalidOperationException("The native edit did not accept the fixture path");
        if (VerifiedFolderEdit(main, dialog, confirm, pid) != edit)
            throw new InvalidOperationException("Native picker edit changed before reading the fixture path");
        var actual = new StringBuilder(path.Length + 2);
        UIntPtr copied;
        if (ReadWindowText(edit, 0x000D, new UIntPtr((uint)actual.Capacity), actual, flags, 1000, out copied) == IntPtr.Zero ||
            copied.ToUInt64() != (ulong)path.Length || !String.Equals(actual.ToString(), path, StringComparison.Ordinal)) // WM_GETTEXT
            throw new InvalidOperationException("Native edit did not read back the exact fixture path");
    }

    static bool HitIsInside(AutomationElement button, Point location) {
        var item = AutomationElement.FromPoint(location);
        for (int i = 0; i < 16 && item != null; ++i) {
            if (Automation.Compare(item, button)) return true;
            item = TreeWalker.RawViewWalker.GetParent(item);
        }
        return false;
    }

    public static void ClickOwnedControl(AutomationElement button, IntPtr window, int pid) {
        uint owner;
        GetWindowThreadProcessId(window, out owner);
        if (window == IntPtr.Zero || owner != (uint)pid || !IsWindowVisible(window))
            throw new InvalidOperationException("The target is not an owned enbu window");
        if (!button.Current.IsEnabled) throw new InvalidOperationException("The enbu control is disabled");
        var previousDpi = SetThreadDpiAwarenessContext(new IntPtr(-4)); // Per monitor aware V2
        if (previousDpi == IntPtr.Zero) throw new InvalidOperationException("Cannot align Win32 and UIA screen coordinates");
        try {
            // Activate only the already-validated fixture window. Do not send
            // input if Windows denies foreground activation.
            if (GetForegroundWindow() != window) SetForegroundWindow(window);
            if (GetForegroundWindow() != window)
                throw new InvalidOperationException("The staged enbu window is not foreground");

            Point point;
            if (!button.TryGetClickablePoint(out point))
                throw new InvalidOperationException("No UIA clickable point for the enbu control");
            var native = new NativePoint { X = checked((int)Math.Round(point.X)), Y = checked((int)Math.Round(point.Y)) };
            var pixel = new Point(native.X, native.Y);
            const uint rootWindow = 2; // GA_ROOT
            if (!button.Current.BoundingRectangle.Contains(pixel) ||
                GetAncestor(WindowFromPoint(native), rootWindow) != window ||
                !HitIsInside(button, pixel)) {
                throw new InvalidOperationException("The clickable point does not hit the requested enbu control");
            }
            NativePoint observed;
            if (!SetCursorPos(native.X, native.Y) || !GetCursorPos(out observed) ||
                observed.X != native.X || observed.Y != native.Y ||
                GetForegroundWindow() != window ||
                GetAncestor(WindowFromPoint(observed), rootWindow) != window ||
                !HitIsInside(button, pixel)) {
                throw new InvalidOperationException("The pointer or foreground changed before the enbu click");
            }
            var input = new[] {
                new MouseEvent { Mouse = new MouseInput { Flags = 2 } }, // left down
                new MouseEvent { Mouse = new MouseInput { Flags = 4 } }, // left up
            };
            // The accessibility hit check is a provider call. Recheck the
            // native destination immediately before submitting the click.
            if (!GetCursorPos(out observed) || observed.X != native.X || observed.Y != native.Y ||
                GetForegroundWindow() != window ||
                GetAncestor(WindowFromPoint(observed), rootWindow) != window) {
                throw new InvalidOperationException("The native enbu click destination changed");
            }
            if (SendInput(2, input, Marshal.SizeOf(typeof(MouseEvent))) != 2)
                throw new InvalidOperationException("Windows did not deliver the full enbu pointer click");
        } finally {
            SetThreadDpiAwarenessContext(previousDpi);
        }
    }

    [DllImport("shell32.dll")]
    static extern int SHGetKnownFolderPath(ref Guid folder, uint flags, IntPtr token, out IntPtr path);

    public static string DownloadsDirectory() {
        // Read the logged-in runner's standard Downloads location; never
        // create or change a Windows known-folder location.
        var folder = new Guid("374DE290-123F-4565-9164-39C4925E467B");
        IntPtr path;
        int result = SHGetKnownFolderPath(ref folder, 0, IntPtr.Zero, out path);
        try {
            if (result != 0 || path == IntPtr.Zero)
                throw new InvalidOperationException("The runner Downloads location is unavailable");
            return Marshal.PtrToStringUni(path);
        } finally {
            if (path != IntPtr.Zero) Marshal.FreeCoTaskMem(path);
        }
    }

    public static bool HasInteractiveDesktop() {
        IntPtr desktop = OpenInputDesktop(0, false, 1);
        if (desktop == IntPtr.Zero) return false;
        try {
            var name = new StringBuilder(256);
            int needed;
            return GetUserObjectInformation(desktop, 2, name, name.Capacity * 2, out needed)
                && name.ToString() == "Default";
        } finally {
            CloseDesktop(desktop);
        }
    }


}
'@

if ($Probe) {
    if (-not [Environment]::UserInteractive -or -not [EnbuDesktopSmoke]::HasInteractiveDesktop()) {
        Write-Output 'NOT RUN: Windows runner has no unlocked interactive desktop'
        exit 77
    }
    Write-Output 'Windows interactive desktop available (native scenario has not been run)'
    exit 0
}

if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
    throw 'The WebView pointer smoke requires a disposable GitHub-hosted runner'
}
if (-not [EnbuDesktopSmoke]::HasInteractiveDesktop()) {
    throw 'Windows interactive desktop was lost after preflight'
}
if (-not $App -or -not $Diagnostics) {
    throw 'Specify -App and a fresh runner-local -Diagnostics directory'
}
if ($Install -and $UnsavedCloseFixture) {
    throw 'Run the install proof and the native close fixture separately'
}
if ([bool]$UnsavedCloseFixture -ne [bool]$UnsavedCloseCLI) {
    throw 'Specify both native close fixture binaries or neither'
}
if ($UnsavedCloseFixture) {
    # Keep storage, per-user state, WebView2 and child temp files in a fresh
    # direct child of the hosted runner's temporary root.
    if (-not $env:RUNNER_TEMP) { throw 'The native close fixture needs the hosted runner temporary root' }
    $runnerTemp = (Get-Item -LiteralPath $env:RUNNER_TEMP).FullName
    $diagnosticsParent = (Get-Item -LiteralPath (Split-Path -Parent ([IO.Path]::GetFullPath($Diagnostics)))).FullName
    if (-not [string]::Equals($diagnosticsParent, $runnerTemp, [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Use a fresh direct child of RUNNER_TEMP for the native close fixture'
    }
}

Add-Type -AssemblyName System.Drawing
# Windows PowerShell 5.1 otherwise reads non-BOM UTF-8 as the ANSI code page.
$messages = Get-Content -LiteralPath (Join-Path $PSScriptRoot '..\..\web\messages\en.json') -Encoding UTF8 -Raw | ConvertFrom-Json
$exe = (Resolve-Path -LiteralPath $App).Path
$root = (New-Item -ItemType Directory -Path $Diagnostics).FullName
$env:XDG_DATA_HOME = Join-Path $root profile
# Wails clears WEBVIEW2_USER_DATA_FOLDER. Its default WebView2 profile is
# APPDATA/<exe basename>, so set APPDATA on only the launched process.
$env:APPDATA = (New-Item -ItemType Directory -Path (Join-Path $root roaming)).FullName
$env:LOCALAPPDATA = (New-Item -ItemType Directory -Path (Join-Path $root local)).FullName
$settings = Join-Path $env:XDG_DATA_HOME 'enbu\gui.toml'
$display = Join-Path $env:XDG_DATA_HOME 'enbu\display.json'
if (-not $UnsavedCloseFixture -and -not $Install) {
    $downloads = [EnbuDesktopSmoke]::DownloadsDirectory()
    if (-not (Test-Path -LiteralPath $downloads -PathType Container)) {
        throw 'The hosted runner Downloads folder does not exist'
    }
    $prefix = 'Enbu smoke ' + [Guid]::NewGuid().ToString('N')
    $a = Join-Path $downloads "$prefix A"
    # Construct the Japanese fixture leaf without relying on the BOM-less
    # script's encoding in Windows PowerShell 5.1.
    $bSuffix = -join [char[]]@(0x8a66, 0x9a13, 0x7528, 0x0020, 0x65e5, 0x672c, 0x8a9e)
    $b = Join-Path $downloads "$prefix B $bSuffix"
    $bad = Join-Path $downloads "$prefix Bad"
    $descriptor = Join-Path $bad 'enbu.artifact.json'
}
$createdFolders = @()

$uia = [System.Windows.Automation.AutomationElement]
$scope = [System.Windows.Automation.TreeScope]
$script:process = $null
$script:launchProcessHandle = $null
$script:launchWindow = [IntPtr]::Zero
$script:launchNumber = 0
$script:step = 'launch'
$clock = [Diagnostics.Stopwatch]::StartNew()

function Wait-For($description, [scriptblock]$read, $seconds = 10) {
    $wait = [Diagnostics.Stopwatch]::StartNew()
    do {
        if ($null -ne $script:process -and $script:process.HasExited) {
            throw "enbu exited while waiting for ${description}: $($script:process.ExitCode)"
        }
        try {
            $value = & $read
            if ($value) { return $value }
        } catch [System.Windows.Automation.ElementNotAvailableException] {
            # UIA elements can disappear between two polls as the UI rerenders.
        }
        Start-Sleep -Milliseconds 125
    } while ($wait.Elapsed.TotalSeconds -lt $seconds)
    throw "enbu UI timed out waiting for $description"
}

function Condition($property, $value) {
    [System.Windows.Automation.PropertyCondition]::new($property, $value)
}

function Find-Control($parent, $property, $value, $kind) {
    $filter = [System.Windows.Automation.AndCondition]::new(
        (Condition $property $value), (Condition $uia::ControlTypeProperty $kind)
    )
    $node = $parent.FindFirst($scope::Descendants, $filter)
    if ($null -ne $node -and -not $node.Current.IsOffscreen) { return $node }
}

function Window($name) {
    # Resolve the actual window handle first, rather than assuming its provider
    # exposes the same window title as a direct child of the UIA desktop root.
    foreach ($window in [EnbuDesktopSmoke]::WindowsFor($script:process.Id)) {
        if ($window.Visible -and $window.Title -ceq $name) {
            $element = $uia::FromHandle($window.Handle)
            if ($null -ne $element -and $element.Current.ProcessId -eq $script:process.Id) {
                return $element
            }
        }
    }
}

function Button($name) {
    $window = Window 'enbu'
    if ($null -ne $window) {
        Find-Control $window $uia::NameProperty $name ([System.Windows.Automation.ControlType]::Button)
    }
}

function Text-Visible($name) {
    $window = Window 'enbu'
    $null -ne $window -and $null -ne (Find-Control $window $uia::NameProperty $name ([System.Windows.Automation.ControlType]::Text))
}

function Settings-ErrorClose {
    $window = Window 'enbu'
    if ($null -eq $window) { return }
    $label = Find-Control $window $uia::NameProperty $messages.error_invalid_argument ([System.Windows.Automation.ControlType]::Text)
    if ($null -eq $label) { return }
    $walk = [System.Windows.Automation.TreeWalker]::RawViewWalker
    $parent = $walk.GetParent($label)
    $filter = [System.Windows.Automation.AndCondition]::new(
        (Condition $uia::NameProperty $messages.common_close),
        (Condition $uia::ControlTypeProperty ([System.Windows.Automation.ControlType]::Button))
    )
    $bounds = $label.Current.BoundingRectangle
    while ($null -ne $parent -and -not [System.Windows.Automation.Automation]::Compare($parent, $window) -and
        $parent.Current.ControlType -ne [System.Windows.Automation.ControlType]::Window) {
        $closeCandidates = @($parent.FindAll($scope::Descendants, $filter) | Where-Object {
            $r = $_.Current.BoundingRectangle
            -not $_.Current.IsOffscreen -and $_.Current.IsEnabled -and -not $r.IsEmpty -and
                $r.Top -lt $bounds.Bottom -and $r.Bottom -gt $bounds.Top
        })
        if ($closeCandidates.Count -gt 1) { throw 'Multiple visible Close controls in the Settings error row' }
        if ($closeCandidates.Count -eq 1) { return $closeCandidates[0] }
        $parent = $walk.GetParent($parent)
    }
}

function Welcome-PathField {
    $window = Window 'enbu'
    if ($null -ne $window) {
        Find-Control $window $uia::NameProperty $messages.repo_pathLabel ([System.Windows.Automation.ControlType]::Edit)
    }
}

function Check-Welcome-Activation {
    # This is another real button in the same WebView. Toggle its labelled
    # form rather than submitting a path; it is not a native-picker fallback.
    $label = $messages.welcome_enterPath
    Click-WebView (Wait-For $label { Button $label })
    Wait-For 'visible welcome path field' { Welcome-PathField } | Out-Null
    Click-WebView (Wait-For $label { Button $label })
    Wait-For 'welcome path field dismissed' { $null -eq (Welcome-PathField) } | Out-Null
    Write-Output 'Windows pointer activated and dismissed the welcome path form'
}

function Edit-Settings {
    Click-WebView (Wait-For 'Settings JSON action' { $button = Button $messages.settings_openJson; if ($null -ne $button -and $button.Current.IsEnabled) { $button } })
    Wait-For 'Settings JSON editor' {
        $window = Window 'enbu'
        if ($null -ne $window) {
            Find-Control $window $uia::NameProperty 'settings.json' ([System.Windows.Automation.ControlType]::Edit)
        }
    }
}

function Settings-Values($editor) {
    $editor.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern)
}

function Click-WebView($button) {
    $window = Wait-For 'staged enbu window' { Window 'enbu' }
    [EnbuDesktopSmoke]::ClickOwnedControl($button, [IntPtr]$window.Current.NativeWindowHandle, $script:process.Id)
}

function Wait-PickerCommand([IntPtr]$mainHandle, [IntPtr]$dialogHandle, [int]$command, [bool]$enabled) {
    $script:nativeCommandObservation = 'native command not yet observed'
    try {
        Wait-For "verified app-owned native picker command $command (enabled required: $enabled)" {
            $reason = ''
            $button = [EnbuDesktopSmoke]::ObservePickerCommand(
                $mainHandle, $dialogHandle, $script:process.Id, $command, $enabled, [ref]$reason)
            $script:nativeCommandObservation = $reason
            if ($button -ne [IntPtr]::Zero) { $button }
        }
    } catch {
        Write-Warning "Owned native picker footer: $script:nativeCommandObservation"
        throw
    }
}

function Pick($label, $path) {
    $main = Wait-For 'staged enbu owner window' { Window 'enbu' }
    Click-WebView (Wait-For $label { Button $label })
    try {
        $dialog = Wait-For 'owned Select folder dialog' { Window 'Select folder' }
    } catch {
        $current = Button $label
        $enabled = if ($null -eq $current) { 'not present' } else { $current.Current.IsEnabled }
        Write-Warning "WebView pointer completed; originating button enabled=$enabled"
        throw
    }

    $command = if ($path) { 1 } else { 2 } # IDOK or IDCANCEL
    $mainHandle = [IntPtr]$main.Current.NativeWindowHandle
    $dialogHandle = [IntPtr]$dialog.Current.NativeWindowHandle
    $confirmHandle = Wait-PickerCommand $mainHandle $dialogHandle $command $false
    Write-Output "The owned native picker footer command $command was verified"
    if ($path) {
        $script:nativePickerReason = 'focus not yet observed'
        try {
            Wait-For 'verified Win32 picker focus and caret' {
                $reason = ''
                $ready = [EnbuDesktopSmoke]::ObserveOwnedPickerFolder(
                    $mainHandle, $dialogHandle, $confirmHandle, $script:process.Id, [ref]$reason)
                $script:nativePickerReason = $reason
                $ready
            } 3 | Out-Null
        } catch {
            Write-Warning "Owned native picker evidence: $script:nativePickerReason"
            throw
        }
        [EnbuDesktopSmoke]::SetOwnedPickerFolder(
            $mainHandle, $dialogHandle, $confirmHandle, $script:process.Id, $path)
        Write-Output 'The native focus/caret edit acknowledged the exact fixture path'
    }
    $action = Wait-PickerCommand $mainHandle $dialogHandle $command $true
    if ($action -ne $confirmHandle) { throw 'Native picker footer command changed before activation' }
    [EnbuDesktopSmoke]::PressOwnedPickerCommand(
        $mainHandle, $dialogHandle, $script:process.Id, $command, $confirmHandle)
    Wait-For 'picker to close' { $null -eq (Window 'Select folder') } | Out-Null
}

function Quote-FixtureTOMLPath([string]$path) {
    # The production TOML encoder leaves these Unicode letters literal and
    # escapes only the path separators here. Reject paths needing other escapes.
    if ($path -match '[\p{Cc}"]') { throw 'Unsupported control or quote in fixture path' }
    return '"' + $path.Replace('\', '\\') + '"'
}

function Assert-Selection($path, [string[]]$history, [string]$sidebarLabel) {
    $quoted = Quote-FixtureTOMLPath $path
    Wait-For "persisted selected folder $(Split-Path -Leaf $path)" {
        if (-not (Test-Path -LiteralPath $settings -PathType Leaf)) { return }
        $selected = Get-Content -LiteralPath $settings -Encoding UTF8 |
            Where-Object { $_.StartsWith('selected_repo = ', [StringComparison]::Ordinal) }
        [string]::Equals($selected, "selected_repo = $quoted", [StringComparison]::Ordinal)
    } | Out-Null
    $line = Get-Content -LiteralPath $settings -Encoding UTF8 |
        Where-Object { $_.StartsWith('repo_history = ', [StringComparison]::Ordinal) }
    if (-not $line) { throw 'Repository history was not written' }
    $expected = ($history | ForEach-Object { Quote-FixtureTOMLPath $_ }) -join ', '
    if (-not [string]::Equals($line, "repo_history = [$expected]", [StringComparison]::Ordinal)) {
        throw 'Unexpected repository history'
    }
    # A local folder with no GitHub remote is named by its full path in the sidebar.
    if (-not $sidebarLabel) { $sidebarLabel = $path }
    Wait-For "visible folder $(Split-Path -Leaf $path)" { Button $sidebarLabel } | Out-Null
}

function Launch {
    $script:launchNumber++
    $script:process = Start-Process -FilePath $exe -WorkingDirectory $root -PassThru `
        -RedirectStandardError (Join-Path $root "launch-$script:launchNumber.stderr.txt")
    # Hold the handle from the original process before it can terminate.
    $script:launchProcessHandle = $script:process.SafeHandle
    $window = Wait-For 'enbu native window' { Window 'enbu' } 15
    $script:launchWindow = [IntPtr]$window.Current.NativeWindowHandle
}

function Settings-Snapshot {
    try {
        return [Convert]::ToBase64String([IO.File]::ReadAllBytes($settings))
    } catch [IO.FileNotFoundException], [IO.DirectoryNotFoundException] {
        return $null
    }
}

function Check-NativeRelaunch([IntPtr]$hwnd) {
    $relaunchTime = [Diagnostics.Stopwatch]::StartNew()
    $pid1 = $script:process.Id
    $expected = Settings-Snapshot
    [EnbuDesktopSmoke]::MinimiseOwnedWindow($hwnd, $pid1)
    Wait-For 'original enbu window natively minimised' { [EnbuDesktopSmoke]::IsIconic($hwnd) } | Out-Null

    $marker = 'enbu-smoke-relaunch-' + [Guid]::NewGuid().ToString('N')
    $second = Start-Process -FilePath $exe -ArgumentList $marker -WorkingDirectory $root -PassThru
    try {
        Wait-For 'second enbu process exits without a duplicate window' {
            if ($second.HasExited) { return $true }
            if (@([EnbuDesktopSmoke]::WindowsFor($second.Id) | Where-Object Visible).Count -gt 0) {
                throw 'second launch opened a duplicate native window'
            }
        } | Out-Null
        if ($second.ExitCode -ne 0) { throw "second launch exited with $($second.ExitCode)" }
        Write-Output 'Native relaunch: duplicate child exited 0 without an observed window'

        $logs = Join-Path $env:LOCALAPPDATA 'enbu\logs'
        Wait-For 'original app receives second-launch event' {
            $own = Get-ChildItem -LiteralPath $logs -Filter "enbu-*-$pid1.log" -File -ErrorAction SilentlyContinue |
                Select-Object -First 1
            if ($null -ne $own) {
                Get-Content -LiteralPath $own.FullName -Encoding UTF8 | Where-Object {
                    $_.Contains($marker) -and $_.Contains('second instance launch')
                } | Select-Object -First 1
            }
        } | Out-Null
        Write-Output 'Native relaunch: original process received the correlated callback'
        Wait-For 'original enbu HWND natively restored' {
            $window = Window 'enbu'
            $null -ne $window -and [IntPtr]$window.Current.NativeWindowHandle -eq $hwnd -and
                -not [EnbuDesktopSmoke]::IsIconic($hwnd)
        } | Out-Null
        Wait-For 'Windows returns foreground to the restored enbu HWND' {
            [EnbuDesktopSmoke]::IsForegroundWindow($hwnd)
        } | Out-Null
        $owned = @([EnbuDesktopSmoke]::WindowsFor($pid1) | Where-Object {
            $_.Visible -and $_.Title -ceq 'enbu'
        })
        if ($owned.Count -ne 1 -or $owned[0].Handle -ne $hwnd) {
            throw 'relaunch did not preserve exactly one original enbu window'
        }
        if ((Settings-Snapshot) -cne $expected) {
            throw 'native relaunch changed workspace selection'
        }
        Write-Output "PASS native relaunch ($($relaunchTime.ElapsedMilliseconds) ms): same minimised HWND restored and focused; second process exited"
    } finally {
        if (-not $second.HasExited) { Stop-Process -Id $second.Id -Force }
    }
}

function Close-App {
    $window = Window 'enbu'
    if ($null -eq $window -or [IntPtr]$window.Current.NativeWindowHandle -ne $script:launchWindow) {
        throw 'The original staged enbu window is not available for native close'
    }
    $exit = [EnbuDesktopSmoke]::CloseOwnedWindowAndReadExit(
        $script:launchWindow, $script:process.Id, $script:launchProcessHandle)
    if ($exit -ne 0) { throw "enbu exited with explicit code $exit" }
    Write-Output 'Native close of the original enbu window observed explicit exit status 0'
}

function Close-ProofEdit($name) {
    $window = Window 'enbu'
    if ($null -ne $window) {
        # Read TextBox presence even if it is outside the scroll viewport.
        $query = [System.Windows.Automation.AndCondition]::new(
            (Condition $uia::NameProperty $name),
            (Condition $uia::ControlTypeProperty ([System.Windows.Automation.ControlType]::Edit)))
        $window.FindFirst($scope::Descendants, $query)
    }
}

function Submit-CloseProof($label, $seconds = 10) {
    Click-WebView (Wait-For "enabled application action $label" {
        $button = Button $label
        if ($null -ne $button -and $button.Current.IsEnabled) { $button }
    } $seconds)
}

function Close-ProofDirectoryNames($workspace) {
    return ((Get-ChildItem -LiteralPath $workspace -Force | ForEach-Object Name | Sort-Object) -join "`n")
}

function Assert-CloseProofFiles($file, $expected, $expectedNames) {
    if ([Convert]::ToBase64String([IO.File]::ReadAllBytes($file)) -cne $expected) {
        throw 'The native close proof changed the original fixture file'
    }
    $directory = Split-Path -Parent $file
    if ((Close-ProofDirectoryNames $directory) -cne $expectedNames -or
        @(Get-ChildItem -LiteralPath $directory -Force -Filter '.enbu-dotenv-*').Count -ne 0) {
        throw 'The native close proof created an unexpected workspace file or local copy'
    }
}

function Start-CloseProofProcess($binary, $directory, [hashtable]$fixtureEnvironment,
    [string]$Arguments = '', [switch]$ReadEndpoint, [switch]$Quiet) {
    # A hosted task can have a real checkout/tool token in its ambient env.
    # Allow only ordinary OS/runtime values and production fixture settings.
    $child = [Diagnostics.ProcessStartInfo]::new($binary)
    $child.UseShellExecute = $false
    $child.WorkingDirectory = $directory
    $child.Arguments = $Arguments
    $child.CreateNoWindow = $ReadEndpoint -or $Quiet
    $child.RedirectStandardOutput = $ReadEndpoint -or $Quiet
    $child.RedirectStandardError = $ReadEndpoint -or $Quiet
    $child.EnvironmentVariables.Clear()
    foreach ($name in @(
        'SystemRoot', 'WINDIR', 'SystemDrive', 'ComSpec', 'PATH', 'PATHEXT',
        'ProgramFiles', 'ProgramFiles(x86)', 'ProgramW6432', 'ProgramData',
        'NUMBER_OF_PROCESSORS', 'PROCESSOR_ARCHITECTURE',
        'APPDATA', 'LOCALAPPDATA', 'XDG_DATA_HOME'
    )) {
        $value = [Environment]::GetEnvironmentVariable($name, 'Process')
        if (-not [string]::IsNullOrEmpty($value)) { $child.EnvironmentVariables[$name] = $value }
    }
    foreach ($entry in $fixtureEnvironment.GetEnumerator()) {
        $child.EnvironmentVariables[$entry.Key] = $entry.Value
    }
    return [Diagnostics.Process]::Start($child)
}

function Read-CloseProofEndpoint($registry) {
    $reader = $registry.StandardOutput
    $buffer = [char[]]::new(129)
    $lease = @{ Used = 0; Read = $reader.ReadAsync($buffer, 0, $buffer.Length) }
    $url = Wait-For 'bounded anonymous loopback OCI fixture endpoint' {
        if ($registry.HasExited -or $lease.Read.IsCanceled -or $lease.Read.IsFaulted) {
            throw 'Loopback OCI helper did not provide a readiness line'
        }
        if (-not $lease.Read.IsCompleted) { return }
        $count = $lease.Read.Result
        if ($count -eq 0) { throw 'Loopback OCI helper closed its readiness stream' }
        $lease.Used += $count
        $value = [string]::new($buffer, 0, $lease.Used)
        if ($value.EndsWith("`n")) { return $value.TrimEnd([char[]]"`r`n") }
        if ($lease.Used -eq $buffer.Length) { throw 'Unexpected fixture readiness bytes' }
        $lease.Read = $reader.ReadAsync($buffer, $lease.Used, $buffer.Length - $lease.Used)
    } 6
    $address = [regex]::Match($url, '^oci://127\.0\.0\.1:([1-9][0-9]{0,4})/native-smoke/close\?plain_http=true$')
    if (-not $address.Success -or [int]$address.Groups[1].Value -gt 65535) {
        throw 'Refusing to connect the admitted test workflow to anything but the staged loopback OCI helper'
    }
    return $url
}

function Invoke-CloseSeedCommand($binary, $directory, [hashtable]$fixtureEnvironment,
    [ValidateSet('init', 'add')][string]$stage, [string]$url) {
    if ($stage -ceq 'init') {
        # ProcessStartInfo launches the binary directly; only pass the exact
        # bounded lease already accepted from the test-owned loopback helper.
        $address = [regex]::Match($url, '^oci://127\.0\.0\.1:([1-9][0-9]{0,4})/native-smoke/close\?plain_http=true$')
        if (-not $address.Success -or [int]$address.Groups[1].Value -gt 65535) {
            throw 'Refusing to seed outside the exact loopback registry'
        }
        $arguments = "init $url"
        $limit = 8000
    } else {
        $arguments = 'add .env --merge-mode dotenv'
        $limit = 5000
    }
    Invoke-CloseFixtureChild $binary $directory $fixtureEnvironment $arguments "stock CLI $stage" $limit
}

function Invoke-CloseFixtureChild($binary, $directory, [hashtable]$fixtureEnvironment,
    [string]$arguments, [string]$stage, [int]$limit) {
    $child = Start-CloseProofProcess $binary $directory $fixtureEnvironment -Arguments $arguments -Quiet
    try {
        $handle = $child.SafeHandle
        $childId = $child.Id
        $null = $child.StandardOutput.BaseStream.CopyToAsync([IO.Stream]::Null)
        $null = $child.StandardError.BaseStream.CopyToAsync([IO.Stream]::Null)
        if (-not $child.WaitForExit($limit)) { throw "Timed out during native fixture $stage" }
        $status = [EnbuDesktopSmoke]::StagedProcessExitCode($handle, $childId)
        if ($status -ne 0) { throw "Native fixture ${stage} exited with explicit status $status" }
    } finally {
        if (-not $child.HasExited) { $child.Kill(); $null = $child.WaitForExit(2000) }
        $child.Dispose()
    }
}

function Get-CloseFixtureEntry([string]$path, [switch]$Directory) {
    $item = Get-Item -LiteralPath $path -Force
    if ($item.PSIsContainer -ne [bool]$Directory -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Unexpected kind of entry in the isolated fixture'
    }
    return $item
}

function Get-CloseFixtureCredential([string]$testRoot, [string]$runnerRoot, [string]$workspace, [string]$fixtureProfile, [string]$url) {
    $testRoot = [IO.Path]::GetFullPath($testRoot)
    $ordinal = [StringComparison]::OrdinalIgnoreCase
    if (-not [string]::Equals((Split-Path -Parent $testRoot), [IO.Path]::GetFullPath($runnerRoot), $ordinal) -or
        (Split-Path -Leaf $testRoot) -cnotmatch '\Aenbu-close-bin\.[A-Za-z0-9]{6}-diagnostics\z' -or
        -not [string]::Equals([IO.Path]::GetFullPath($workspace), (Join-Path $testRoot close-workspace), $ordinal) -or
        -not [string]::Equals([IO.Path]::GetFullPath($fixtureProfile), (Join-Path $testRoot profile), $ordinal)) {
        throw 'Fixture credential scope does not match the owned scratch paths'
    }
    $loopback = [regex]::Match($url, '\Aoci://127\.0\.0\.1:([1-9][0-9]{0,4})/native-smoke/close\?plain_http=true\z')
    if (-not $loopback.Success -or [int]$loopback.Groups[1].Value -gt 65535) {
        throw 'Fixture credential scope lacks an exact loopback endpoint'
    }
    $enbuData = Join-Path $fixtureProfile enbu
    $identities = Join-Path $enbuData identities
    foreach ($directory in @($testRoot, $workspace, $fixtureProfile, $enbuData, $identities)) {
        $null = Get-CloseFixtureEntry $directory -Directory
    }
    $descriptor = Get-CloseFixtureEntry (Join-Path $workspace enbu.artifact.json)
    if ($descriptor.Length -eq 0 -or $descriptor.Length -gt 4096) { throw 'Invalid fixture descriptor size' }
    $location = Get-Content -LiteralPath $descriptor.FullName -Encoding UTF8 -Raw | ConvertFrom-Json
    if (-not [string]::Equals($location.storage, $url, [StringComparison]::Ordinal) -or
        $location.workspace -isnot [string] -or $location.workspace -cnotmatch '\A[0-9a-f]{32}\z') {
        throw 'Fixture descriptor does not match the exact seeded workspace'
    }
    # Match identity.Manager.Path for the persisted workspace ID. The target
    # is taken from that file's saved reference, never from a credential scan.
    $digest = [Security.Cryptography.SHA256]::Create()
    try {
        $hex = [BitConverter]::ToString($digest.ComputeHash([Text.Encoding]::UTF8.GetBytes($location.workspace)))
        $metadataName = $hex.Replace('-', '').ToLowerInvariant() + '.json'
    } finally { $digest.Dispose() }
    $records = @(Get-ChildItem -LiteralPath $identities -Force -Filter '*.json')
    if ($records.Count -ne 1 -or $records[0].Name -cne $metadataName) {
        throw 'Fixture identity metadata is missing or not uniquely tied to the seeded workspace'
    }
    $record = Get-CloseFixtureEntry (Join-Path $identities $metadataName)
    if ($record.Length -eq 0 -or $record.Length -gt 16384) { throw 'Invalid fixture identity metadata size' }
    $identity = Get-Content -LiteralPath $record.FullName -Encoding UTF8 -Raw | ConvertFrom-Json
    if ($identity.backend -cne 'keyring' -or $identity.algorithm -cne 'MLKEM768-X25519' -or
        $identity.reference -isnot [string] -or $identity.reference -cnotmatch '\A[0-9a-f]{48}\z') {
        throw 'Fixture identity is not the expected saved keyring entry'
    }
    return @{ Workspace = $location.workspace; Reference = $identity.reference }
}

function Remove-CloseFixtureCredential($testRoot, $runnerRoot, $workspace, $fixtureProfile, $url, $recorded) {
    $identity = Get-CloseFixtureCredential $testRoot $runnerRoot $workspace $fixtureProfile $url
    if ($null -ne $recorded -and
        ($identity.Workspace -cne $recorded.Workspace -or $identity.Reference -cne $recorded.Reference)) {
        throw 'The fixture identity changed after seeding'
    }
    [EnbuDesktopSmoke]::RetireFixtureCredential($identity.Reference)
}

function Invoke-UnsavedCloseProof {
    $start = [Diagnostics.Stopwatch]::StartNew()
    $script:step = 'prepare isolated OCI and native keyring profile'
    $store = Get-Item -LiteralPath $UnsavedCloseFixture
    $cli = Get-Item -LiteralPath $UnsavedCloseCLI
    if ($store -isnot [IO.FileInfo] -or $cli -isnot [IO.FileInfo] -or
        $store.Name -cne 'loopbackoci.exe' -or $cli.Name -cne 'enbu.exe' -or
        -not [string]::Equals($store.DirectoryName, $cli.DirectoryName, [StringComparison]::OrdinalIgnoreCase) -or
        -not [string]::Equals($store.Directory.Parent.FullName, $runnerTemp, [StringComparison]::OrdinalIgnoreCase)) {
        throw 'Expected both fixture executables in the same runner-temporary build directory'
    }
    $workspace = (New-Item -ItemType Directory -Path (Join-Path $root close-workspace)).FullName
    $fixtureHome = (New-Item -ItemType Directory -Path (Join-Path $root home)).FullName
    $scratch = (New-Item -ItemType Directory -Path (Join-Path $root scratch)).FullName
    $fixtureEnvironment = @{
        HOME = $fixtureHome
        USERPROFILE = $fixtureHome
        TMP = $scratch
        TEMP = $scratch
        DOCKER_CONFIG = (New-Item -ItemType Directory -Path (Join-Path $root empty-docker)).FullName
        ENBU_IDENTITY_BACKEND = 'keyring'
    }
    $path = Join-Path $workspace '.env'
    $keepName = 'NATIVE_CLOSE_KEEP_' + [Guid]::NewGuid().ToString('N')
    $removeName = 'NATIVE_CLOSE_REMOVE_' + [Guid]::NewGuid().ToString('N')
    $source = [Text.Encoding]::UTF8.GetBytes("$keepName=1`r`n$removeName=2`r`n")
    $expected = [Convert]::ToBase64String($source)
    [IO.File]::WriteAllBytes($path, $source)

    $registry = Start-CloseProofProcess $store.FullName $scratch $fixtureEnvironment -ReadEndpoint
    $seedAttempted = $false
    $proofFailed = $false
    $recorded = $null
    $fixtureProfile = $env:XDG_DATA_HOME
    $pending = Join-Path $root credential-cleanup-pending
    try {
        $url = Read-CloseProofEndpoint $registry
        $seedTime = [Diagnostics.Stopwatch]::StartNew()
        $script:step = 'stock CLI seeds disposable workspace (init, add only)'
        # Leave a local marker until the one confirmed credential is absent.
        # A killed init can write a key before there is metadata to identify it.
        $null = New-Item -ItemType File -Path $pending
        $seedAttempted = $true
        Invoke-CloseSeedCommand $cli.FullName $workspace $fixtureEnvironment init $url
        $recorded = Get-CloseFixtureCredential $root $runnerTemp $workspace $fixtureProfile $url
        Invoke-CloseSeedCommand $cli.FullName $workspace $fixtureEnvironment add
        $expectedNames = ".env`nenbu.artifact.json"
        Assert-CloseProofFiles $path $expected $expectedNames
        Write-Output "Windows stock CLI fixture seeded without push ($($seedTime.ElapsedMilliseconds) ms)"

        $script:step = 'preselect the seeded workspace in the fresh Desktop profile'
        $preselect = 'preselect "' + $fixtureProfile + '"'
        Invoke-CloseFixtureChild $store.FullName $workspace $fixtureEnvironment $preselect 'preselect' 3000
        $script:step = 'staged Desktop restores the exact CLI-seeded workspace'
        $script:process = Start-CloseProofProcess $exe $scratch $fixtureEnvironment
        Wait-For 'enbu native window' { Window 'enbu' } 15 | Out-Null
        Assert-Selection $workspace @($workspace)
        Assert-CloseProofFiles $path $expected $expectedNames

        $script:step = 'ordinary .env editor uses the CLI-seeded tracked file'
        Submit-CloseProof $messages.dotenv_edit
        $keepLabel = $messages.dotenv_key.Replace('{number}', '1')
        $removeLabel = $messages.dotenv_key.Replace('{number}', '2')
        $cleanRows = {
            $firstField = Close-ProofEdit $keepLabel
            $secondField = Close-ProofEdit $removeLabel
            $null -ne $firstField -and $null -ne $secondField -and
                [string]::Equals((Settings-Values $firstField).Current.Value, $keepName, [StringComparison]::Ordinal) -and
                [string]::Equals((Settings-Values $secondField).Current.Value, $removeName, [StringComparison]::Ordinal) -and
                -not (Text-Visible $messages.dotenv_unsaved)
        }
        $removedDraft = {
            $firstField = Close-ProofEdit $keepLabel
            $null -ne $firstField -and
                [string]::Equals((Settings-Values $firstField).Current.Value, $keepName, [StringComparison]::Ordinal) -and
                $null -eq (Close-ProofEdit $removeLabel) -and (Text-Visible $messages.dotenv_unsaved)
        }
        Wait-For 'both exact original variables in the owned editor' $cleanRows | Out-Null
        Write-Output 'PASS Windows staged Desktop opened the CLI-seeded dotenv in the real editor'

        $script:step = 'native Save a local copy writes the edited proposal without changing the original'
        $saveTime = [Diagnostics.Stopwatch]::StartNew()
        $descriptor = Join-Path $workspace 'enbu.artifact.json'
        $descriptorHash = (Get-FileHash -LiteralPath $descriptor -Algorithm SHA256).Hash
        Submit-CloseProof ($messages.dotenv_remove.Replace('{number}', '2'))
        Wait-For 'the second variable is absent before saving' $removedDraft | Out-Null
        Submit-CloseProof $messages.dotenv_save
        Wait-For 'the saved-state Done button' {
            $button = Button $messages.dotenv_done
            if ($null -ne $button -and $button.Current.IsEnabled) { $button }
        } | Out-Null
        $copies = @(Get-ChildItem -LiteralPath $workspace -Force -Filter '.enbu-dotenv-*')
        if ($copies.Count -ne 1 -or $copies[0] -isnot [IO.FileInfo] -or
            $copies[0].Name -cnotmatch '^\.enbu-dotenv-[0-9a-f]{16}$' -or
            ($copies[0].Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Native Save did not create exactly one regular proposal in the owned fixture'
        }
        $copy = $copies[0]
        $receipt = $messages.dotenv_copyWritten.Replace('{path}', $copy.Name)
        Wait-For 'the saved receipt names that exact proposal' { Text-Visible $receipt } | Out-Null
        $expectedAfterSave = (($expectedNames -split '\n') + @($copy.Name) | Sort-Object) -join [char]10
        if ((Close-ProofDirectoryNames $workspace) -cne $expectedAfterSave -or
            [Convert]::ToBase64String([IO.File]::ReadAllBytes($path)) -cne $expected) {
            throw 'Native Save touched the source or left extra workspace files'
        }
        $proposalBytes = [Convert]::ToBase64String([IO.File]::ReadAllBytes($copy.FullName))
        $wantedBytes = [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes("$keepName=1`r`n"))
        if ($proposalBytes -cne $wantedBytes) {
            throw 'Saved proposal did not preserve the first variable and omit the second'
        }
        Submit-CloseProof $messages.dotenv_done
        Wait-For 'Done returns to the file view' {
            $button = Button $messages.dotenv_edit
            $null -ne $button -and $button.Current.IsEnabled -and
                $null -eq (Close-ProofEdit $keepLabel) -and $null -eq (Button $messages.dotenv_done)
        } | Out-Null
        if ((Close-ProofDirectoryNames $workspace) -cne $expectedAfterSave -or
            (Get-FileHash -LiteralPath $descriptor -Algorithm SHA256).Hash -cne $descriptorHash -or
            [Convert]::ToBase64String([IO.File]::ReadAllBytes($copy.FullName)) -cne $wantedBytes) {
            throw 'Done did not leave exactly the one expected local proposal'
        }
        [IO.File]::Delete($copy.FullName)
        Assert-CloseProofFiles $path $expected $expectedNames
        Submit-CloseProof $messages.dotenv_edit
        Wait-For 'reopening the tracked file still shows both original variables' $cleanRows | Out-Null
        Write-Output "PASS Windows native dotenv save: saved receipt names exact copy, original untouched, Done closes, reopen restores original ($($saveTime.ElapsedMilliseconds) ms)"
        $script:step = 'real editor pointer removes exactly the second variable'
        Submit-CloseProof ($messages.dotenv_remove.Replace('{number}', '2'))
        Wait-For 'exact removed-row draft and unsaved status' $removedDraft | Out-Null
        Assert-CloseProofFiles $path $expected $expectedNames
        $first = Wait-For 'same staged app window containing the dirty editor' { Window 'enbu' }
        $hwnd = [IntPtr]$first.Current.NativeWindowHandle
        $pid1 = $script:process.Id
        $processHandle = $script:process.SafeHandle # keep the original native handle throughout both close attempts

        $script:step = 'real Windows close must leave the same dirty editor open'
        if (-not [EnbuDesktopSmoke]::CloseOwnedMainWindow($hwnd, $pid1)) {
            throw 'Windows did not acknowledge the first native WM_CLOSE dispatch'
        }
        if ($script:process.WaitForExit(700)) { throw 'The app exited despite the dirty editor' }
        Wait-For 'original HWND and exact removed-row draft after WM_CLOSE' {
            $window = Window 'enbu'
            $null -ne $window -and [IntPtr]$window.Current.NativeWindowHandle -eq $hwnd -and (& $removedDraft)
        } | Out-Null
        Assert-CloseProofFiles $path $expected $expectedNames

        $script:step = 'native cancel then keep editing preserves the close guard'
        $keepTime = [Diagnostics.Stopwatch]::StartNew()
        Submit-CloseProof $messages.artifact_cancel
        Wait-For 'discard confirmation leaves both actions available' {
            $keep = Button $messages.dotenv_keepEditing
            $discard = Button $messages.dotenv_discard
            $null -ne $keep -and $keep.Current.IsEnabled -and
                $null -ne $discard -and $discard.Current.IsEnabled
        } | Out-Null
        Submit-CloseProof $messages.dotenv_keepEditing
        Wait-For 'Keep editing restores the exact dirty editor and Save action' {
            $window = Window 'enbu'
            $save = Button $messages.dotenv_save
            $null -ne $window -and [IntPtr]$window.Current.NativeWindowHandle -eq $hwnd -and
                $null -ne $save -and $save.Current.IsEnabled -and
                $null -eq (Button $messages.dotenv_discard) -and (& $removedDraft)
        } | Out-Null
        Assert-CloseProofFiles $path $expected $expectedNames
        if ((Get-FileHash -LiteralPath $descriptor -Algorithm SHA256).Hash -cne $descriptorHash) {
            throw 'Keep editing changed the original workspace descriptor'
        }
        if (-not [EnbuDesktopSmoke]::CloseOwnedMainWindow($hwnd, $pid1)) {
            throw 'Windows did not acknowledge WM_CLOSE after Keep editing'
        }
        if ($script:process.WaitForExit(700)) { throw 'Keep editing released the native close guard' }
        # The native ShouldQuit callback only vetoes closing; it does not open
        # the web discard confirmation. The editor must remain directly usable.
        Wait-For 'same native HWND and editable dirty draft after Keep editing and WM_CLOSE' {
            $window = Window 'enbu'
            $save = Button $messages.dotenv_save
            $null -ne $window -and [IntPtr]$window.Current.NativeWindowHandle -eq $hwnd -and
                $null -ne $save -and $save.Current.IsEnabled -and
                $null -eq (Button $messages.dotenv_discard) -and (& $removedDraft)
        } | Out-Null
        Assert-CloseProofFiles $path $expected $expectedNames
        Write-Output "PASS Windows native Keep editing: same dirty editor, original file untouched, WM_CLOSE still vetoed ($($keepTime.ElapsedMilliseconds) ms)"

        $script:step = 'discard draft and repeat identical Windows close'
        Submit-CloseProof $messages.artifact_cancel
        Submit-CloseProof $messages.dotenv_discard
        $fileViewReady = {
            $button = Button $messages.dotenv_edit
            $null -ne $button -and $button.Current.IsEnabled -and $null -eq (Close-ProofEdit $keepLabel) -and
                $null -eq (Close-ProofEdit $removeLabel) -and -not (Text-Visible $messages.dotenv_unsaved)
        }
        Wait-For 'editor dismissed and ordinary file view ready' $fileViewReady | Out-Null
        Assert-CloseProofFiles $path $expected $expectedNames
        Submit-CloseProof $messages.dotenv_edit
        Wait-For 'discard restored both original variables without a dirty draft' $cleanRows | Out-Null
        Submit-CloseProof $messages.artifact_cancel
        Wait-For 'clean editor dismissed without a second discard prompt' $fileViewReady | Out-Null
        Assert-CloseProofFiles $path $expected $expectedNames
        $sameWindow = Window 'enbu'
        if ($null -eq $sameWindow -or [IntPtr]$sameWindow.Current.NativeWindowHandle -ne $hwnd -or
            $script:process.Id -ne $pid1) {
            throw 'Discard and clean editor reopen did not preserve the original native enbu window'
        }
        $null = [EnbuDesktopSmoke]::CloseOwnedMainWindow($hwnd, $pid1)
        if (-not $script:process.WaitForExit(5000)) {
            throw 'The same native WM_CLOSE did not exit after explicit discard'
        }
        $exit = [EnbuDesktopSmoke]::StagedProcessExitCode($processHandle, $pid1)
        if ($exit -ne 0) { throw "The owned native close exited with explicit code $exit" }
        Assert-CloseProofFiles $path $expected $expectedNames
        Write-Output "PASS Windows native unsaved close: first WM_CLOSE vetoed, removed-row draft retained, discard restored both rows, same close exited ($($start.ElapsedMilliseconds) ms)"
    } catch {
        $proofFailed = $true
        throw
    } finally {
        $cleanupFailed = $false
        try {
            if ($null -ne $script:process -and -not $script:process.HasExited) {
                $script:process.Kill()
                if (-not $script:process.WaitForExit(2000)) { throw 'Owned staged app did not stop for teardown' }
            }
            if ($seedAttempted) {
                Remove-CloseFixtureCredential $root $runnerTemp $workspace $fixtureProfile $url $recorded
                Remove-Item -LiteralPath $pending
                Write-Output 'Verified the exact Windows fixture keyring entry is absent'
            }
        } catch {
            $cleanupFailed = $true
            Write-Warning 'Exact fixture credential retirement was not confirmed; retaining test-owned metadata on the disposable runner'
        }
        # The workflow owns and removes the whole scratch directory, but can
        # keep metadata if credential retirement failed. Do not keep a proposal
        # in that case. Touch only exact regular entries in this owned workspace.
        try {
            if ($null -ne $script:process -and -not $script:process.HasExited) {
                throw 'Cannot clean proposals while the owned application is running'
            }
            $ownedWorkspace = Get-CloseFixtureEntry $workspace -Directory
            foreach ($candidate in @(Get-ChildItem -LiteralPath $ownedWorkspace.FullName -Force -Filter '.enbu-dotenv-*')) {
                if ($candidate.Name -cnotmatch '\A\.enbu-dotenv-[0-9a-f]{16}\z' -or
                    $candidate -isnot [IO.FileInfo] -or ($candidate.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
                    throw 'Unexpected proposal entry in the owned native fixture'
                }
                [IO.File]::Delete($candidate.FullName)
            }
        } catch {
            $cleanupFailed = $true
            Write-Warning 'Local proposal cleanup did not complete in the owned native fixture'
        }
        try {
            if (-not $registry.HasExited) {
                $registry.Kill()
                if (-not $registry.WaitForExit(2000)) { throw 'Owned fixture registry did not stop for teardown' }
            }
        } catch {
            $cleanupFailed = $true
            Write-Warning 'The owned fixture registry did not stop during teardown'
        }
        if ($cleanupFailed -and -not $proofFailed) {
            $script:step = 'secure native fixture teardown'
            throw 'Native fixture teardown did not complete'
        }
    }
}

# The installer writes where Windows keeps per-user apps, as the shell names
# those folders: this disposable runner's real profile and HKEY_CURRENT_USER,
# not the redirected LOCALAPPDATA above, which still holds the app's own data.
$installRoot = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Programs\enbu'
$installedExe = Join-Path $installRoot 'enbu-desktop.exe'
$startShortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'enbu.lnk'
$uninstallEntry = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\net.enbu.desktop'
$protocolCommand = 'HKCU:\Software\Classes\enbu\shell\open\command'
# The English dialog title in desktop/wails/setup_text.go.
$uninstallTitle = 'Uninstall enbu'

function Press-DialogButton($title, $name, [int[]]$ids) {
    # Message box buttons are found by control ID, not by their localized
    # caption, and clicked with the WM_COMMAND they send; UIA did not find
    # them on the runner. A lone OK button carries IDCANCEL (2), so Esc
    # closes the box, rather than IDOK (1).
    Wait-For "$name in the $title dialog" {
        foreach ($window in [EnbuDesktopSmoke]::WindowsFor($script:process.Id)) {
            if (-not $window.Visible -or $window.Title -cne $title) { continue }
            foreach ($id in $ids) {
                if ([EnbuDesktopSmoke]::PressDialogButton($window.Handle, $id)) { return $true }
            }
        }
    } | Out-Null
}

function Wait-Exit($process, $description, $seconds = 30) {
    # Wait-For fails when the watched process exits, so watch none.
    $script:process = $null
    Wait-For $description { $process.HasExited } $seconds | Out-Null
    $process.WaitForExit()
    if ($process.ExitCode -ne 0) { throw "$description exited with $($process.ExitCode)" }
}

function Assert-Uninstalled {
    foreach ($path in @($installRoot, $startShortcut, $uninstallEntry)) {
        if (Test-Path -LiteralPath $path) { throw "Left behind: $path" }
    }
}

function Invoke-InstallProof {
    $script:step = 'check for an earlier installation'
    Assert-Uninstalled
    $sourceHash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash

    $script:step = 'open the downloaded release'
    Launch
    $script:step = 'install'
    $setup = $script:process
    Click-WebView (Wait-For 'Install button' { Button $messages.setup_install } 15)
    Wait-Exit $setup 'setup program after installing'

    $script:step = 'installed app opens'
    $script:process = Wait-For 'installed enbu process' {
        Get-Process -Name 'enbu-desktop' -ErrorAction SilentlyContinue | Where-Object {
            $null -ne $_.Path -and [string]::Equals($_.Path, $installedExe, [StringComparison]::OrdinalIgnoreCase)
        } | Select-Object -First 1
    } 15
    $script:launchProcessHandle = $script:process.SafeHandle
    $window = Wait-For 'installed enbu window' { Window 'enbu' } 15
    $script:launchWindow = [IntPtr]$window.Current.NativeWindowHandle
    Wait-For 'the app, not the setup screen' { Button $messages.welcome_openFolder } 15 | Out-Null

    $script:step = 'check the installation'
    if ((Get-FileHash -LiteralPath $installedExe -Algorithm SHA256).Hash -cne $sourceHash) {
        throw 'The installed app differs from the download'
    }
    if (-not (Test-Path -LiteralPath $startShortcut -PathType Leaf)) { throw 'No Start menu shortcut' }
    $entry = Get-ItemProperty -LiteralPath $uninstallEntry
    if ($entry.DisplayVersion -cne '9.9.9' -or
        -not [string]::Equals($entry.InstallLocation, $installRoot, [StringComparison]::OrdinalIgnoreCase) -or
        $entry.UninstallString -cne ('"' + $entry.InstallLocation + '\enbu-desktop.exe" --uninstall')) {
        throw "Unexpected uninstall entry: $($entry | Out-String)"
    }
    $handler = Wait-For 'enbu:// handler of the installed app' {
        (Get-ItemProperty -LiteralPath $protocolCommand -ErrorAction SilentlyContinue).'(default)'
    }
    if (-not $handler.StartsWith('"' + $entry.InstallLocation + '\', [StringComparison]::OrdinalIgnoreCase)) {
        throw "The enbu:// handler runs another copy: $handler"
    }
    Close-App

    $script:step = 'uninstall'
    $uninstaller = Start-Process -FilePath $installedExe -ArgumentList '--uninstall' -WorkingDirectory $root -PassThru
    $script:process = $uninstaller
    Press-DialogButton $uninstallTitle 'Yes' 6
    Press-DialogButton $uninstallTitle 'OK' 1, 2
    Wait-Exit $uninstaller 'uninstaller'
    Assert-Uninstalled
    if (Test-Path -LiteralPath $protocolCommand) { throw 'The enbu:// handler remains' }
    Write-Output "PASS Windows install, first launch and uninstall ($([int]$clock.Elapsed.TotalSeconds) sec)"
}

function Show-StartupDiagnostics {
    if ($null -ne $script:process) {
        $script:process.Refresh()
        $windows = @([EnbuDesktopSmoke]::WindowsFor($script:process.Id))
        Write-Warning "enbu process $($script:process.Id): exited=$($script:process.HasExited), owned windows=$($windows.Count)"
        if (-not $script:process.HasExited) {
            Write-Warning "enbu session $($script:process.SessionId); driver session $([Diagnostics.Process]::GetCurrentProcess().SessionId); main HWND $($script:process.MainWindowHandle)"
        }
        foreach ($window in ($windows | Sort-Object Visible -Descending | Select-Object -First 8)) {
            Write-Warning "enbu HWND $($window.Handle): visible=$($window.Visible), class=$($window.ClassName), title=$($window.Title)"
        }
    }
    # The process uses this run's LOCALAPPDATA. Never read another user
    # profile, and keep the bounded output to the synthetic app's own files.
    $appLogs = Join-Path $env:LOCALAPPDATA 'enbu\logs'
    $latest = Get-ChildItem -LiteralPath $appLogs -Filter 'enbu-*.log' -File -ErrorAction SilentlyContinue |
        Sort-Object LastWriteTime -Descending | Select-Object -First 1
    $stderr = Join-Path $root "launch-$script:launchNumber.stderr.txt"
    foreach ($log in @($latest, (Get-Item -LiteralPath $stderr -ErrorAction SilentlyContinue))) {
        if ($null -ne $log) {
            Write-Output "enbu startup diagnostic: $($log.Name)"
            Get-Content -LiteralPath $log.FullName -Encoding UTF8 -Tail 16 -ErrorAction SilentlyContinue
        }
    }
}

function Save-Diagnostics {
    # Print the owned native chooser when open, otherwise the enbu window.
    # Never capture the entire desktop or a window from another process.
    if ($null -eq $script:process -or $script:process.HasExited) { return }
    $window = Window 'Select folder'
    if ($null -eq $window) { $window = Window 'enbu' }
    if ($null -eq $window) { return }
    $r = $window.Current.BoundingRectangle
    if ($r.IsEmpty -or $r.Width -lt 1 -or $r.Height -lt 1) { return }
    $bitmap = [Drawing.Bitmap]::new([int]$r.Width, [int]$r.Height)
    try {
        $graphics = [Drawing.Graphics]::FromImage($bitmap)
        try {
            $dc = $graphics.GetHdc()
            try {
                $painted = [EnbuDesktopSmoke]::PrintWindow([IntPtr]$window.Current.NativeWindowHandle, $dc, 2)
            } finally { $graphics.ReleaseHdc($dc) }
            if ($painted) {
                $bitmap.Save((Join-Path $root failure.png), [Drawing.Imaging.ImageFormat]::Png)
            }
        } finally { $graphics.Dispose() }
    } finally { $bitmap.Dispose() }
}

try {
    if ($UnsavedCloseFixture) {
        Invoke-UnsavedCloseProof
        return
    }
    if ($Install) {
        Invoke-InstallProof
        return
    }
    $script:step = 'create isolated Downloads fixture folders'
    foreach ($folder in @($a, $b, $bad)) {
        New-Item -ItemType Directory -Path $folder | Out-Null
        $createdFolders += $folder
    }
    [IO.File]::WriteAllText($descriptor, '{')
    $script:step = 'launch'
    Launch
    $script:step = 'welcome path form diagnostic'
    Check-Welcome-Activation

    # Prove relaunch before relying on the native chooser. Recovery can let
    # the independent picker still run, but it cannot turn a relaunch red green.
    $relaunchFailure = $null
    $script:step = 'same-profile native relaunch'
    $first = Wait-For 'staged enbu window' { Window 'enbu' }
    $firstHandle = [IntPtr]$first.Current.NativeWindowHandle
    try {
        Check-NativeRelaunch $firstHandle
    } catch {
        $relaunchFailure = $_.Exception.Message
        Write-Warning "FAIL Windows native relaunch: $relaunchFailure"
        $script:step = 'recover original window for independent picker'
        if ($script:process.HasExited) { throw 'Original process exited; picker not run' }
        [EnbuDesktopSmoke]::RestoreOwnedWindowForPicker($firstHandle, $script:process.Id)
        Wait-For 'original unminimised enbu window for picker' {
            $window = Window 'enbu'
            $null -ne $window -and [IntPtr]$window.Current.NativeWindowHandle -eq $firstHandle -and
                -not [EnbuDesktopSmoke]::IsIconic($firstHandle)
        } | Out-Null
    }

    $script:step = 'first folder'
    Pick $messages.welcome_openFolder $a
    Assert-Selection $a @($a)

    $script:step = 'cancel second picker'
    $saved = (Get-FileHash -LiteralPath $settings).Hash
    Pick $messages.sidebar_addRepository ''
    Wait-For 'ready Add folder after cancel' { $el = Button $messages.sidebar_addRepository; $el -and $el.Current.IsEnabled } | Out-Null
    if ((Get-FileHash -LiteralPath $settings).Hash -ne $saved) { throw 'Cancel rewrote selection' }
    Assert-Selection $a @($a)

    $script:step = 'refuse malformed folder'
    Pick $messages.sidebar_addRepository $bad
    Wait-For 'visible descriptor error with dismiss action' { Button $messages.common_close } | Out-Null
    if ((Get-FileHash -LiteralPath $settings).Hash -ne $saved -or [IO.File]::ReadAllText($descriptor) -ne '{') {
        throw 'Invalid selection changed the profile or malformed descriptor'
    }
    Assert-Selection $a @($a)

    $script:step = 'switch folder from settings'
    Click-WebView (Wait-For 'Settings button' { Button $messages.settings_title })
    $editor = Edit-Settings
    $document = (Settings-Values $editor).Current.Value | ConvertFrom-Json
    if ($document.fontSize -ne 14) { throw 'Expected the default font size in a fresh WebView profile' }

    # A malformed edit must remain editable, show the real error, and permit
    # correction without leaving Settings or restarting the desktop.
    (Settings-Values $editor).SetValue('{')
    Click-WebView (Wait-For 'Apply malformed Settings JSON' { Button $messages.settings_openForm })
    Wait-For 'visible invalid Settings input error' { Text-Visible $messages.error_invalid_argument } | Out-Null
    $editor = Wait-For 'invalid JSON draft retained in real editor' {
        $window = Window 'enbu'
        if ($null -eq $window) { return }
        $edit = Find-Control $window $uia::NameProperty 'settings.json' ([System.Windows.Automation.ControlType]::Edit)
        if ($null -ne $edit -and (Settings-Values $edit).Current.Value -eq '{') { $edit }
    }
    Click-WebView (Wait-For 'dismiss the Settings alert-owned Close control' { Settings-ErrorClose })
    Wait-For 'Settings error dismissed without leaving JSON editor' {
        -not (Text-Visible $messages.error_invalid_argument) -and $null -ne (Button $messages.settings_openForm)
    } | Out-Null
    $editor = Wait-For 'malformed draft still retained after dismissing the error' {
        $window = Window 'enbu'
        if ($null -eq $window) { return }
        $edit = Find-Control $window $uia::NameProperty 'settings.json' ([System.Windows.Automation.ControlType]::Edit)
        if ($null -ne $edit -and (Settings-Values $edit).Current.Value -eq '{') { $edit }
    }
    Write-Output 'PASS Windows native Settings: malformed JSON retained, visible error dismissed, editor ready for correction'

    $document.fontSize = 18
    (Settings-Values $editor).SetValue((ConvertTo-Json -Compress -InputObject $document))
    Click-WebView (Wait-For 'Apply and return to Settings form' { Button $messages.settings_openForm })
    Wait-For 'Settings form after applying edit' { $button = Button $messages.settings_openJson; $null -ne $button -and $button.Current.IsEnabled } | Out-Null
    $storedPreferences = [IO.File]::ReadAllText($display) | ConvertFrom-Json
    if ($storedPreferences.fontSize -ne 18) { throw 'Native preference file did not acknowledge the Settings edit' }
    Pick $messages.sidebar_addRepository $b
    Wait-For 'workspace setup screen after switching' { Text-Visible $messages.init_title } | Out-Null
    Assert-Selection $b @($a, $b)

    $script:step = 'restart and switch back'
    Close-App
    # Distinguish the active workspace from a history row. Only B's ordinary
    # local Git origin produces this exact suggestion; the app does not fetch it.
    $git = (Get-Command git.exe -CommandType Application -TotalCount 1).Source
    # Underscores are valid in an OCI path, not in a GitHub account name.
    $bRepository = 'enbu_native_smoke/fixture-' + [Guid]::NewGuid().ToString('N')
    & $git -C $b --git-dir=.git --work-tree=. init --quiet --template=
    if ($LASTEXITCODE -ne 0) { throw 'Could not initialize the disposable B Git repository' }
    & $git config --file (Join-Path $b '.git\config') remote.origin.url "https://github.com/${bRepository}.git"
    if ($LASTEXITCODE -ne 0) { throw 'Could not set the disposable B origin' }
    $bStorage = "oci://ghcr.io/${bRepository}-enbu"

    Launch
    Wait-For 'restored workspace setup screen' { Text-Visible $messages.init_title } | Out-Null
    Assert-Selection $b @($a, $b) $bRepository
    Wait-For 'workspace-specific Storage suggestion from restored B' {
        $window = Window 'enbu'
        if ($null -eq $window) { return }
        $storage = Find-Control $window $uia::NameProperty $messages.init_storage ([System.Windows.Automation.ControlType]::Edit)
        $pattern = $null
        if ($null -ne $storage -and $storage.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$pattern)) {
            [string]::Equals($pattern.Current.Value, $bStorage, [StringComparison]::Ordinal)
        }
    } | Out-Null
    Click-WebView (Wait-For 'Settings button after restart' { Button $messages.settings_title })
    $editor = Edit-Settings
    $document = (Settings-Values $editor).Current.Value | ConvertFrom-Json
    if ($document.fontSize -ne 18) { throw 'The Settings edit did not persist through restart' }
    $storedPreferences = [IO.File]::ReadAllText($display) | ConvertFrom-Json
    if ($storedPreferences.fontSize -ne 18) { throw 'Native preference file changed across restart' }
    Click-WebView (Wait-For 'first folder history action' { Button $a })
    Assert-Selection $a @($a, $b)
    Close-App
    Write-Output "PASS Windows native picker: accept/cancel/error, Settings, workspace switch, restart ($([int]$clock.Elapsed.TotalSeconds) sec)"
    if ($null -ne $relaunchFailure) {
        $script:step = 'independent relaunch verdict (picker passed)'
        throw "Windows native relaunch failed: $relaunchFailure"
    }
} catch {
    Write-Warning "Native scenario failed at: $script:step"
    if (-not $UnsavedCloseFixture) {
        try { Show-StartupDiagnostics } catch { Write-Warning "Could not read synthetic app startup details: $_" }
        try { Save-Diagnostics } catch { Write-Warning "Could not capture app window: $_" }
    }
    throw
} finally {
    if ($null -ne $script:process -and -not $script:process.HasExited) {
        Stop-Process -Id $script:process.Id -Force
    }
    foreach ($folder in $createdFolders) {
        Remove-Item -LiteralPath $folder -Recurse -Force -ErrorAction SilentlyContinue
    }
}
