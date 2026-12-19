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
  a Settings edit that persists through restart. It requires the WebView2
  runtime and a disposable GitHub-hosted session. WebView buttons receive a
  pointer click only after the foreground window, UIA hit, and native hit
  agree on the staged enbu control. The test selects uniquely named
  fixture folders through the owned native dialog's Downloads navigation and
  requires native selection state before confirming. CI stages the production
  executable like an extracted portable zip; it does not test release download
  or an installer.
- **macOS arm64:** run
  `xcrun swiftc -swift-version 5 -O desktop/smoke/macos.swift -o /tmp/enbu-macos-smoke`,
  then `/tmp/enbu-macos-smoke --preflight` to verify the GUI/Accessibility
  session. The actual scenario runs only on a disposable GitHub-hosted
  runner. It creates and removes uniquely named fixtures in that runner's
  Downloads, then uses NSOpenPanel's own sidebar, selection and Open control.
  This exercises the real WKWebView, compact window switching and restart
  without posting keyboard events. CI reuses its ad-hoc signed app bundle;
  it does not mount a DMG or test a downloaded bundle's Gatekeeper checks.

A probe exit code of 77 means no suitable session or permissions. The CI
summary records **NOT RUN**, never **PASS**, in that case. After availability
is established, scenario or accessibility-tree failures fail the job. The
drivers do not request or grant permissions. No new jobs, runners or changes
to existing platform selection are needed.
