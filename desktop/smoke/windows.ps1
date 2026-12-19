# Windows PowerShell 5.1: UI Automation uses the Windows .NET Framework APIs.
# Run only on a disposable runner. No account, test-side registry changes,
# browser debug port, remote storage, or test mode in the application. The
# WebView pointer is confined to an app-owned UIA target and native hit test.
param(
    [switch]$Probe,
    [string]$App,
    [string]$Diagnostics
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, WindowsBase
$references = [System.Windows.Automation.AutomationElement].Assembly.Location, `
    [System.Windows.Automation.ControlType].Assembly.Location, [Windows.Rect].Assembly.Location
Add-Type -ReferencedAssemblies $references -TypeDefinition @'
using System;
using System.Collections.Generic;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Windows;
using System.Windows.Automation;

public static class EnbuDesktopSmoke {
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
    static extern bool SetForegroundWindow(IntPtr window);
    [DllImport("user32.dll")]
    static extern bool SetCursorPos(int x, int y);
    [DllImport("user32.dll")]
    static extern bool GetCursorPos(out NativePoint point);
    [DllImport("user32.dll", SetLastError = true)]
    static extern uint SendInput(uint count, MouseEvent[] events, int itemSize);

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

    // A UIA provider can block in Invoke until its modal dialog closes.
    // Drive the dialog from the main thread and propagate invocation failures.
    public sealed class Press {
        readonly Thread thread;
        Exception failure;
        public Press(AutomationElement button) {
            thread = new Thread(() => {
                try { ((InvokePattern)button.GetCurrentPattern(InvokePattern.Pattern)).Invoke(); }
                catch (Exception e) { failure = e; }
            });
            thread.IsBackground = true;
            thread.SetApartmentState(ApartmentState.MTA);
            thread.Start();
        }
        public bool Completed { get { return thread.Join(0); } }
        public void Check() {
            if (Completed && failure != null) {
                throw new InvalidOperationException("UI Automation invocation failed", failure);
            }
        }
        public void Finish() {
            if (!thread.Join(4000)) throw new TimeoutException("UI Automation invocation did not complete");
            Check();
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
$downloads = [EnbuDesktopSmoke]::DownloadsDirectory()
if (-not (Test-Path -LiteralPath $downloads -PathType Container)) {
    throw 'The hosted runner Downloads folder does not exist'
}
$prefix = 'Enbu smoke ' + [Guid]::NewGuid().ToString('N')
$a = Join-Path $downloads "$prefix A"
$b = Join-Path $downloads "$prefix B"
$bad = Join-Path $downloads "$prefix Bad"
$descriptor = Join-Path $bad 'enbu.artifact.json'
$createdFolders = @()

$uia = [System.Windows.Automation.AutomationElement]
$scope = [System.Windows.Automation.TreeScope]
$script:process = $null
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
    Click-WebView (Wait-For 'Settings JSON action' { Button $messages.settings_openJson })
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

function Click($button) {
    $press = [EnbuDesktopSmoke+Press]::new($button)
    $press.Finish()
}

function Click-WebView($button) {
    $window = Wait-For 'staged enbu window' { Window 'enbu' }
    [EnbuDesktopSmoke]::ClickOwnedControl($button, [IntPtr]$window.Current.NativeWindowHandle, $script:process.Id)
}

function Inside-OwnedControl($element, $owner) {
    $walker = [System.Windows.Automation.TreeWalker]::RawViewWalker
    for ($i = 0; $i -lt 24 -and $null -ne $element; $i++) {
        if ($element.Current.ProcessId -ne $script:process.Id) { return $false }
        if ([System.Windows.Automation.Automation]::Compare($element, $owner)) { return $true }
        $element = $walker.GetParent($element)
    }
    return $false
}

function Is-FolderLabel($element, $dialog) {
    if ($null -eq $element -or -not (Inside-OwnedControl $element $dialog)) { return $false }
    ([string]$element.Current.Name).Trim().TrimEnd(':') -ceq 'Folder'
}

function Owned-PickerRawControls($dialog) {
    # Focus may be reported on a native wrapper rather than its Edit. Walk
    # only the owned modal's raw tree, never the desktop or an app sibling.
    if ($dialog.Current.ProcessId -ne $script:process.Id) { throw 'Picker ownership changed' }
    $walker = [System.Windows.Automation.TreeWalker]::RawViewWalker
    $pending = [System.Collections.Generic.Stack[object]]::new()
    $first = $walker.GetFirstChild($dialog)
    if ($null -ne $first) { $pending.Push(@($first, 1)) }
    $visited = 0
    while ($pending.Count -gt 0) {
        $node, $depth = $pending.Pop()
        if (++$visited -gt 256 -or $depth -gt 12) {
            throw 'Owned native picker raw tree exceeded the bounded scan'
        }
        $next = $walker.GetNextSibling($node)
        if ($null -ne $next) { $pending.Push(@($next, $depth)) }
        if ($node.Current.ProcessId -ne $script:process.Id) { continue }
        $node
        $child = $walker.GetFirstChild($node)
        if ($null -ne $child) { $pending.Push(@($child, ($depth + 1))) }
    }
}

function Is-BesideFolderLabel($editor, $dialog, $labels) {
    # Some providers omit LabeledBy. Use only the exact visible Folder
    # caption in the same native control group, not Search Documents.
    $walker = [System.Windows.Automation.TreeWalker]::RawViewWalker
    foreach ($label in $labels) {
        $group = $walker.GetParent($label)
        if ($null -eq $group -or -not (Inside-OwnedControl $group $dialog) -or
            -not (Inside-OwnedControl $editor $group)) { continue }
        $caption = $label.Current.BoundingRectangle
        $field = $editor.Current.BoundingRectangle
        if ($caption.IsEmpty -or $field.IsEmpty) { continue }
        $centerY = $caption.Top + ($caption.Height / 2)
        $gap = $field.Left - $caption.Right
        if ($gap -ge -2 -and $gap -le 30 -and $centerY -ge $field.Top -and $centerY -le $field.Bottom) {
            return $true
        }
    }
    return $false
}

function Owned-FolderValue($dialog) {
    $nodes = @(Owned-PickerRawControls $dialog)
    $labels = @($nodes | Where-Object {
        $_.Current.ControlType -eq [System.Windows.Automation.ControlType]::Text -and
        -not $_.Current.IsOffscreen -and (Is-FolderLabel $_ $dialog)
    })
    $editors = @($nodes | Where-Object {
        $_.Current.ControlType -eq [System.Windows.Automation.ControlType]::Edit -and
        -not $_.Current.IsOffscreen -and $_.Current.IsEnabled
    })
    $writable = @(foreach ($editor in $editors) {
        if (-not (Inside-OwnedControl $editor $dialog) -or
            (-not (Is-FolderLabel $editor.Current.LabeledBy $dialog) -and
             -not (Is-BesideFolderLabel $editor $dialog $labels))) { continue }
        $value = $null
        if ($editor.TryGetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern, [ref]$value) -and
            -not $value.Current.IsReadOnly) { $value }
    })
    $script:pickerObservation = "ownedRaw=$($nodes.Count) folderLabels=$($labels.Count) visibleEdits=$($editors.Count) associatedWritable=$($writable.Count)"
    # Any ambiguity is a driver failure: never target a guessed field.
    if ($writable.Count -eq 1) { $writable[0] }
}

function Pick($label, $path) {
    Click-WebView (Wait-For $label { Button $label })
    try {
        $dialog = Wait-For 'owned Select folder dialog' { Window 'Select folder' }
    } catch {
        $current = Button $label
        $enabled = if ($null -eq $current) { 'not present' } else { $current.Current.IsEnabled }
        Write-Warning "WebView pointer completed; originating button enabled=$enabled"
        throw
    }
    if ($path) {
        $script:pickerObservation = 'no complete owned raw-tree observation'
        try {
            $value = Wait-For 'one exact writable Folder: edit in owned native picker' { Owned-FolderValue $dialog }
        } catch {
            Write-Warning "Owned picker raw observation: $script:pickerObservation"
            $focused = $uia::FocusedElement
            if ($null -ne $focused -and (Inside-OwnedControl $focused $dialog)) {
                $info = $focused.Current
                Write-Warning "Owned picker focus: type=$($info.ControlType.ProgrammaticName), id=$($info.AutomationId), hasFolderLabel=$(Is-FolderLabel $info.LabeledBy $dialog)"
            } else {
                Write-Warning 'No app-owned control has native picker focus'
            }
            throw
        }
        $value.SetValue($path)
        Wait-For 'native Folder: field readback equals the exact fixture path' { $value.Current.Value -ceq $path } | Out-Null
        Write-Output 'The owned native Folder: field acknowledged the fixture path'
        $id = '1' # IDOK
        $caption = 'Select Folder'
    } else {
        $id = '2' # IDCANCEL
        $caption = 'Cancel'
    }
    $action = Wait-For "enabled app-owned native $caption button" {
        $control = Find-Control $dialog $uia::AutomationIdProperty $id ([System.Windows.Automation.ControlType]::Button)
        if ($null -ne $control -and $control.Current.IsEnabled -and
            $control.Current.Name -ceq $caption -and (Inside-OwnedControl $control $dialog)) { $control }
    }
    Click $action
    Wait-For 'picker to close' { $null -eq (Window 'Select folder') } | Out-Null
}

function Assert-Selection($path, [string[]]$history) {
    # Go's TOML encoder uses basic strings. JSON string quoting matches these
    # ASCII test paths (including escaped Windows path separators).
    $quoted = ConvertTo-Json -Compress -InputObject $path
    Wait-For "persisted selected folder $(Split-Path -Leaf $path)" {
        (Test-Path -LiteralPath $settings) -and
        (Select-String -Quiet -LiteralPath $settings -Encoding UTF8 -SimpleMatch "selected_repo = $quoted")
    } | Out-Null
    $line = Get-Content -LiteralPath $settings -Encoding UTF8 | Where-Object { $_.StartsWith('repo_history = ') }
    if (-not $line) { throw 'Repository history was not written' }
    $expected = ($history | ForEach-Object { ConvertTo-Json -Compress -InputObject $_ }) -join ', '
    if ($line -cne "repo_history = [$expected]") { throw 'Unexpected repository history' }
    # A local folder with no GitHub remote is named by its full path in the sidebar.
    Wait-For "visible folder $(Split-Path -Leaf $path)" { Button $path } | Out-Null
}

function Launch {
    $script:launchNumber++
    $script:process = Start-Process -FilePath $exe -WorkingDirectory $root -PassThru `
        -RedirectStandardError (Join-Path $root "launch-$script:launchNumber.stderr.txt")
    Wait-For 'enbu native window' { Window 'enbu' } 15 | Out-Null
}

function Close-App {
    if (-not $script:process.CloseMainWindow()) { throw 'enbu main window could not close' }
    if (-not $script:process.WaitForExit(5000)) { throw 'enbu did not exit after closing normally' }
    if ($script:process.ExitCode -ne 0) { throw "enbu exited with $($script:process.ExitCode)" }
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
    $appLogs = Join-Path $env:LOCALAPPDATA enbu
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
    $document.fontSize = 18
    (Settings-Values $editor).SetValue((ConvertTo-Json -Compress -InputObject $document))
    Click-WebView (Wait-For 'Apply and return to Settings form' { Button $messages.settings_openForm })
    Wait-For 'Settings form after applying edit' { Button $messages.settings_openJson } | Out-Null
    Pick $messages.sidebar_addRepository $b
    Wait-For 'workspace setup screen after switching' { Text-Visible $messages.init_title } | Out-Null
    Assert-Selection $b @($a, $b)

    $script:step = 'restart and switch back'
    Close-App
    Launch
    Wait-For 'restored workspace setup screen' { Text-Visible $messages.init_title } | Out-Null
    Assert-Selection $b @($a, $b)
    Click-WebView (Wait-For 'Settings button after restart' { Button $messages.settings_title })
    $editor = Edit-Settings
    $document = (Settings-Values $editor).Current.Value | ConvertFrom-Json
    if ($document.fontSize -ne 18) { throw 'The Settings edit did not persist through restart' }
    Click-WebView (Wait-For 'first folder history action' { Button $a })
    Assert-Selection $a @($a, $b)
    Close-App
    Write-Output "PASS: native startup, picker accept/cancel/error, Settings, workspace switch, restart ($([int]$clock.Elapsed.TotalSeconds) sec)"
} catch {
    Write-Warning "Native scenario failed at: $script:step"
    try { Show-StartupDiagnostics } catch { Write-Warning "Could not read synthetic app startup details: $_" }
    try { Save-Diagnostics } catch { Write-Warning "Could not capture app window: $_" }
    throw
} finally {
    if ($null -ne $script:process -and -not $script:process.HasExited) {
        Stop-Process -Id $script:process.Id -Force
    }
    foreach ($folder in $createdFolders) {
        Remove-Item -LiteralPath $folder -Recurse -Force -ErrorAction SilentlyContinue
    }
}
