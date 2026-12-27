# Native desktop smoke

Run these drivers only in a disposable GUI session. They launch the production
desktop app outside the checkout with a fresh data directory. They don't use
test builds, credentials, GitHub or remote storage. The app itself performs its
ordinary startup; on Windows that includes registering its URL handler for
the runner user. Never run this against an existing user profile.

These tests drive native controls through accessibility APIs, then check what
the next screen and a restarted process actually see. Screenshots are only
failure diagnostics, not assertions.

- **Windows x64:** use Windows PowerShell (5.1). Run
  `powershell -NoProfile -File desktop/smoke/windows.ps1 -Probe`, then
  `powershell -NoProfile -File desktop/smoke/windows.ps1 -App C:\path\enbu-desktop.exe -Diagnostics C:\new\smoke`.
  The driver tests the real folder dialog and the WebView2 frontend, including
  a Settings edit that persists in the desktop preference file and the WebView
  through restart. It requires the WebView2 runtime and a disposable
  GitHub-hosted session. WebView buttons receive a
  pointer click only after the foreground window, UIA hit, and native hit
  agree on the staged enbu control. The owned native dialog's focused
  Folder field must be labelled, writable, and report the exact fixture path
  before the test uses its Select Folder control. CI runs a copy of the
  production executable, which is also the Windows release asset. With
  `-Install`, the driver takes a release-versioned build instead, installs
  it through its own setup screen into the runner's profile, checks the
  files, the Start menu shortcut, the Settings > Apps entry and the enbu://
  handler, opens the installed app, and uninstalls it through the dialogs
  Settings > Apps shows, checking that everything is gone.
- **macOS arm64:** run
  `xcrun swiftc -swift-version 5 -O desktop/smoke/macos.swift -o /tmp/enbu-macos-smoke`,
  then `/tmp/enbu-macos-smoke --preflight` to verify the GUI/Accessibility
  session. The actual scenario runs only on a disposable GitHub-hosted
  runner. It creates and removes uniquely named fixtures in that runner's
  Downloads, then uses NSOpenPanel's own sidebar, selection and Open control.
  Folder selection uses accessibility controls. In compact Settings, the
  driver confirms the staged app and its Font size field own focus before
  sending an arrow key to that app's process only. It verifies the new
  live value, the value after moving focus away, and the same setting in the
  read-only check of the Settings JSON view. It closes the owned window,
  requires a normal process exit, then reopens Settings after restart to
  check persistence. Both drivers also verify the real acknowledged preference
  value in the disposable native data directory before and after the restart.
  This does not assert durability after forced termination.
  CI uses the runner's `hdiutil` to create a
  fresh UDZO DMG with the release layout (app and Applications link), mounts
  it read-only, copies just the signed bundle, detaches it, and runs the copy.

These packages wrap the existing CI builds. This tests package preparation and
first folder open, not the release DMG's Finder presentation, parity with
published downloads, SmartScreen, Gatekeeper, or OS installer behavior. The helpers verify and log package and
unpacked executable hashes and do not relax host security settings.

A probe exit code of 77 means no suitable session or permissions. The CI
summary records **NOT RUN**, never **PASS**, in that case. After availability
is established, scenario or accessibility-tree failures fail the job. The
drivers do not request or grant permissions. No new jobs, runners or changes
to existing platform selection are needed.
