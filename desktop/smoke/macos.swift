import AppKit
import ApplicationServices
import Darwin
import Foundation

// Standalone driver for the actual production .app. Run from the existing
// macOS native CI lane; no app instrumentation or permission changes.
struct Failure: Error, CustomStringConvertible {
    let description: String
    init(_ message: String) { description = message }
}

func output(_ message: String) {
    FileHandle.standardError.write(Data((message + "\n").utf8))
}

func preflight() -> String? {
    guard let session = CGSessionCopyCurrentDictionary() as? [String: Any],
          session[kCGSessionOnConsoleKey] as? Bool == true,
          session[kCGSessionLoginDoneKey] as? Bool == true else {
        return "no logged-in foreground graphical session"
    }
    guard AXIsProcessTrusted() else { return "this driver lacks Accessibility trust" }
    return nil
}

func wait<T>(_ stage: String, _ probe: () -> T?) throws -> T {
    let deadline = ProcessInfo.processInfo.systemUptime + 8
    repeat {
        if let result = probe() { return result }
        Thread.sleep(forTimeInterval: 0.1)
    } while ProcessInfo.processInfo.systemUptime < deadline
    throw Failure("timed out: \(stage)")
}

func attr(_ node: AXUIElement, _ key: String) -> CFTypeRef? {
    var value: CFTypeRef?
    guard AXUIElementCopyAttributeValue(node, key as CFString, &value) == .success else { return nil }
    return value
}

func elementAttribute(_ node: AXUIElement, _ key: String) -> AXUIElement? {
    guard let value = attr(node, key), CFGetTypeID(value) == AXUIElementGetTypeID() else {
        return nil
    }
    return (value as! AXUIElement)
}

func ownerPID(_ node: AXUIElement) -> pid_t? {
    var pid: pid_t = 0
    return AXUIElementGetPid(node, &pid) == .success ? pid : nil
}

func text(_ node: AXUIElement, _ keys: [String]) -> [String] {
    keys.compactMap { attr(node, $0) as? String }
}

func pickerChildren(_ node: AXUIElement) -> [AXUIElement] {
    var children = [AXUIElement]()
    let role = text(node, [kAXRoleAttribute]).first ?? ""
    let lists = [kAXBrowserRole, kAXColumnRole, kAXListRole, kAXOutlineRole, kAXTableRole]
    // A column browser may publish its entries through table attributes
    // rather than AXChildren. Prefer visible rows and cap every AX request.
    let attributes = lists.contains(role)
        ? [kAXVisibleRowsAttribute, kAXRowsAttribute, kAXChildrenAttribute]
        : [kAXChildrenAttribute]
    for key in attributes { children.append(contentsOf: pickerElements(node, key)) }
    return children
}

func pickerElements(_ node: AXUIElement, _ key: String) -> [AXUIElement] {
    var values: CFArray?
    if AXUIElementCopyAttributeValues(node, key as CFString, 0, 80, &values) == .success {
        return values as? [AXUIElement] ?? []
    }
    // Keep the proven AXChildren route for providers without paged arrays.
    if key == kAXChildrenAttribute, let items = attr(node, key) as? [AXUIElement] {
        return Array(items.prefix(80))
    }
    return []
}

func find(_ root: AXUIElement, _ matches: (AXUIElement) -> Bool) -> AXUIElement? {
    find(root, owner: nil, matches)
}

func find(_ root: AXUIElement, owner: pid_t?, _ matches: (AXUIElement) -> Bool) -> AXUIElement? {
    var nodes = [root]
    var seen: Set<CFHashCode> = [CFHash(root)]
    for index in 0..<500 {
        guard index < nodes.count else { break }
        let node = nodes[index]
        guard owner.map({ ownerPID(node) == $0 }) ?? true else { continue }
        if matches(node) { return node }
        let children = owner == nil ? (attr(node, kAXChildrenAttribute) as? [AXUIElement] ?? [])
            : pickerChildren(node)
        for child in children where nodes.count < 500 {
            if seen.insert(CFHash(child)).inserted { nodes.append(child) }
        }
    }
    return nil
}

func matches(_ node: AXUIElement, _ roles: [String], _ labels: [String]) -> Bool {
    guard text(node, [kAXRoleAttribute]).contains(where: { roles.contains($0) }) else { return false }
    return text(node, [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute])
        .contains(where: { labels.contains($0) })
}

func element(_ root: AXUIElement, _ roles: [String], _ labels: [String]) throws -> AXUIElement {
    try wait(labels.joined(separator: " or ")) { find(root) { matches($0, roles, labels) } }
}

func press(_ node: AXUIElement, _ stage: String) throws {
    let result = AXUIElementPerformAction(node, kAXPressAction as CFString)
    guard result == .success else { throw Failure("\(stage): accessibility press \(result.rawValue)") }
}

func panel(_ ax: AXUIElement) -> AXUIElement? {
    find(ax) { node in
        let roles = text(node, [kAXRoleAttribute])
        let isPicker = roles.contains(kAXSheetRole) ||
            (roles.contains(kAXWindowRole) && text(node, [kAXTitleAttribute]).contains("Select folder"))
        return isPicker && find(node) { matches($0, [kAXButtonRole], ["Cancel"]) } != nil
    }
}

func mainWindow(_ ax: AXUIElement) throws -> AXUIElement {
    try wait("enbu's application window") {
        (attr(ax, kAXWindowsAttribute) as? [AXUIElement])?.first
    }
}

func heading(_ ax: AXUIElement, _ name: String) -> Bool {
    find(ax) { matches($0, ["AXHeading"], [name]) } != nil
}

func actions(_ node: AXUIElement) -> [String] {
    var names: CFArray?
    guard AXUIElementCopyActionNames(node, &names) == .success else { return [] }
    return (names as? [String]) ?? []
}

func row(_ dialog: AXUIElement, _ pid: pid_t, _ label: String, sidebar: Bool = false) -> AXUIElement? {
    // NSOpenPanel uses outline/table rows or icon/list items depending on its
    // view. Find the exact fixture, never a substring of an unrelated entry.
    let roles = [kAXRowRole, kAXCellRole, "AXIcon", "AXListItem"]
    let nameAttributes = [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute]
    return find(dialog, owner: pid) { node in
        guard text(node, [kAXRoleAttribute]).contains(where: { roles.contains($0) }) else {
            return false
        }
        if sidebar && !selectionContainers(node, pid).contains(where: {
            text($0, [kAXRoleAttribute]).contains(kAXOutlineRole)
        }) { return false }
        if text(node, nameAttributes).contains(label) { return true }
        return find(node, owner: pid) { child in
            matches(child, [kAXStaticTextRole, kAXTextFieldRole], [label])
        } != nil
    }
}

func selectionContainers(_ node: AXUIElement, _ pid: pid_t) -> [AXUIElement] {
    var parents = [AXUIElement]()
    var candidate = elementAttribute(node, kAXParentAttribute)
    for _ in 0..<6 {
        guard let parent = candidate, ownerPID(parent) == pid else { break }
        let role = text(parent, [kAXRoleAttribute]).first
        if [kAXOutlineRole, kAXTableRole, kAXListRole, kAXBrowserRole, kAXColumnRole]
            .contains(where: { $0 == role }) {
            parents.append(parent)
        }
        candidate = elementAttribute(parent, kAXParentAttribute)
    }
    return parents
}

func selected(_ node: AXUIElement, _ pid: pid_t) -> Bool {
    if attr(node, kAXSelectedAttribute) as? Bool == true { return true }
    return selectionContainers(node, pid).contains { parent in
        [kAXSelectedRowsAttribute, kAXSelectedChildrenAttribute].contains { key in
            let values = attr(parent, key) as? [AXUIElement] ?? []
            return values.contains { CFEqual($0, node) }
        }
    }
}

func settable(_ node: AXUIElement, _ key: String) -> Bool {
    var allowed = DarwinBoolean(false)
    return AXUIElementIsAttributeSettable(node, key as CFString, &allowed) == .success && allowed.boolValue
}

// An editable selection attribute on a container is not evidence that an
// arbitrary child can be selected through it. Verify the exact item belongs
// to the supported rows or children collection before supplying it.
func pickerSelectionTargets(_ node: AXUIElement, _ pid: pid_t) -> [(AXUIElement, String)] {
    var targets = [(AXUIElement, String)]()
    for parent in selectionContainers(node, pid) {
        for (selectedKey, members) in [
            (kAXSelectedRowsAttribute, [kAXVisibleRowsAttribute, kAXRowsAttribute]),
            (kAXSelectedChildrenAttribute, [kAXVisibleChildrenAttribute, kAXChildrenAttribute]),
        ] where settable(parent, selectedKey) {
            if members.contains(where: { key in pickerElements(parent, key).contains { CFEqual($0, node) } }) {
                targets.append((parent, selectedKey))
            }
        }
    }
    return targets
}

func fixtureRow(_ dialog: AXUIElement, _ pid: pid_t, _ label: String, _ observed: inout Set<String>) -> AXUIElement? {
    let nameKeys = [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute]
    var candidate: AXUIElement?
    _ = find(dialog, owner: pid) { leaf in
        guard text(leaf, nameKeys).contains(label) else { return false }
        var ancestor: AXUIElement? = leaf
        for _ in 0..<7 {
            guard let item = ancestor, ownerPID(item) == pid, !CFEqual(item, dialog) else { break }
            let role = text(item, [kAXRoleAttribute]).first ?? "unknown"
            // Keep the match inside the native collection, not on a sheet or
            // toolbar label. The fixture's random exact name is not a sidebar
            // Favorite; the selectable object's role is intentionally open.
            let inFileBrowser = !selectionContainers(item, pid).isEmpty
            let direct = inFileBrowser && settable(item, kAXSelectedAttribute)
            let pick = inFileBrowser && actions(item).contains(kAXPickAction)
            let viaContainer = inFileBrowser && !pickerSelectionTargets(item, pid).isEmpty
            observed.insert("\(role):browser=\(inFileBrowser):selected=\(direct):pick=\(pick):container=\(viaContainer)")
            if direct || pick || viaContainer || (inFileBrowser && selected(item, pid)) {
                candidate = item
                return true
            }
            ancestor = elementAttribute(item, kAXParentAttribute)
        }
        return false
    }
    return candidate
}

func selectRow(_ node: AXUIElement, _ pid: pid_t, _ stage: String, sidebar: Bool = false) throws {
    guard ownerPID(node) == pid else { throw Failure("\(stage): wrong selection owner") }
    let offered = actions(node)
    // Sidebar activation should navigate, not only update its selected flag.
    // Never press a file row: its default action may enter that directory.
    if sidebar && offered.contains(kAXPressAction) {
        try press(node, stage)
        return
    }
    if selected(node, pid) { return }
    if settable(node, kAXSelectedAttribute),
       AXUIElementSetAttributeValue(node, kAXSelectedAttribute as CFString, kCFBooleanTrue) == .success {
        return
    }
    if sidebar {
        for parent in selectionContainers(node, pid) {
            for key in [kAXSelectedRowsAttribute, kAXSelectedChildrenAttribute] where settable(parent, key) {
                if AXUIElementSetAttributeValue(parent, key as CFString, [node] as NSArray) == .success { return }
            }
        }
    } else {
        for (parent, key) in pickerSelectionTargets(node, pid) {
            if AXUIElementSetAttributeValue(parent, key as CFString, [node] as NSArray) == .success { return }
        }
    }
    if offered.contains(kAXPickAction),
       AXUIElementPerformAction(node, kAXPickAction as CFString) == .success { return }
    throw Failure("\(stage): no writable native selection; AX actions \(offered.joined(separator: ","))")
}

func choose(_ ax: AXUIElement, _ pid: pid_t, _ labels: [String], _ path: URL?) throws {
    try press(element(ax, [kAXButtonRole], labels), "open native folder picker")
    var openPanel = try wait("native folder picker") { panel(ax) }
    if let path {
        let fixture = path.lastPathComponent
        var downloadsSelected = false
        var downloadsLocation = false
        var selectionCapabilities = Set<String>()
        do {
            let initialTarget = fixtureRow(openPanel, pid, fixture, &selectionCapabilities)
            if initialTarget == nil {
                let downloads = try wait("owned Downloads sidebar row") { row(openPanel, pid, "Downloads", sidebar: true) }
                try selectRow(downloads, pid, "navigate to Downloads", sidebar: true)
            }
            let target: AXUIElement
            if let initialTarget {
                target = initialTarget
            } else {
                target = try wait("owned test folder row in Downloads") { () -> AXUIElement? in
                    guard let dialog = panel(ax) else { return nil }
                    openPanel = dialog
                    if !downloadsSelected, let downloads = row(dialog, pid, "Downloads", sidebar: true) {
                        downloadsSelected = selected(downloads, pid)
                    }
                    if !downloadsLocation {
                        // The current-folder popup identifies navigation more
                        // directly than the sidebar's highlighted row. Some
                        // views only expose the resulting browser rows.
                        downloadsLocation = find(dialog, owner: pid) {
                            matches($0, [kAXPopUpButtonRole, kAXMenuButtonRole], ["Downloads"])
                        } != nil
                    }
                    return fixtureRow(dialog, pid, fixture, &selectionCapabilities)
                }
            }
            // An exact UUID fixture exists only in the runner's Downloads.
            // A visible matching row therefore also proves navigation when
            // the file chooser doesn't expose its current-folder popup.
            if initialTarget == nil {
                output("Owned Downloads fixture visible: locationPopup=\(downloadsLocation) sidebarSelected=\(downloadsSelected)")
            }
            try selectRow(target, pid, "select test folder")
            _ = try wait("native selected folder acknowledged") {
                selected(target, pid) ? true : nil
            }
            openPanel = try wait("native picker still open after selection") { panel(ax) }
            let confirm = try element(openPanel, [kAXButtonRole], ["Open", "Choose"])
            guard ownerPID(confirm) == pid,
                  attr(confirm, kAXEnabledAttribute) as? Bool == true else {
                throw Failure("selected picker has no enabled app-owned confirm action")
            }
            try press(confirm, "confirm directory")
        } catch {
            var roles = Set<String>()
            var exactFixtureText = false
            _ = find(openPanel, owner: pid) { node in
                roles.formUnion(text(node, [kAXRoleAttribute]))
                if !exactFixtureText {
                    exactFixtureText = text(node, [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute]).contains(fixture)
                }
                return false
            }
            output("Native Downloads diagnostic: sidebarSelected=\(downloadsSelected) " +
                   "locationPopup=\(downloadsLocation) exactFixtureText=\(exactFixtureText) " +
                   "app-owned roles \(roles.sorted().prefix(20).joined(separator: ","))")
            output("Exact fixture accessibility: \(selectionCapabilities.sorted().prefix(18).joined(separator: ","))")
            throw error
        }
    } else {
        let cancel = try element(openPanel, [kAXButtonRole], ["Cancel"])
        guard ownerPID(cancel) == pid else { throw Failure("cancel control belongs to another app") }
        try press(cancel, "cancel native folder picker")
    }
    _ = try wait("native folder picker dismissed") { panel(ax) == nil ? true : nil }
}

func resize(_ ax: AXUIElement) throws {
    let window = try mainWindow(ax)
    var size = CGSize(width: 680, height: 560)
    guard let value = AXValueCreate(.cgSize, &size),
          AXUIElementSetAttributeValue(window, kAXSizeAttribute as CFString, value) == .success else {
        throw Failure("could not resize actual enbu window through AX")
    }
    _ = try element(ax, [kAXButtonRole], ["Open folder…"])
}

func checkedConfig(_ path: URL, _ folder: URL) throws -> Data {
    try wait("persisted selection of \(folder.lastPathComponent)") {
        guard let data = try? Data(contentsOf: path),
              let config = String(data: data, encoding: .utf8) else { return nil }
        // The fixture directory names are controlled. macOS file dialogs may
        // canonicalize the temporary root (/var → /private/var); compare both.
        let recorded = config.split(separator: "\n")
            .first { $0.hasPrefix("selected_repo = ") }.map(String.init)
        let choices = [folder.path, folder.resolvingSymlinksInPath().path]
        return choices.contains { recorded == "selected_repo = \"\($0)\"" } ? data : nil
    }
}

func run(_ bundle: URL) throws {
    let fm = FileManager.default
    let environment = ProcessInfo.processInfo.environment
    guard environment["GITHUB_ACTIONS"] == "true", environment["RUNNER_ENVIRONMENT"] == "github-hosted",
          let downloads = fm.urls(for: .downloadsDirectory, in: .userDomainMask).first else {
        throw Failure("native smoke needs a disposable GitHub-hosted user Downloads folder")
    }
    var isDirectory: ObjCBool = false
    guard fm.fileExists(atPath: downloads.path, isDirectory: &isDirectory), isDirectory.boolValue else {
        throw Failure("runner Downloads folder is unavailable")
    }
    let root = fm.temporaryDirectory.appendingPathComponent("enbu-ui-\(UUID().uuidString)", isDirectory: true)
    try fm.createDirectory(at: root, withIntermediateDirectories: false,
                           attributes: [.posixPermissions: 0o700])
    defer { try? fm.removeItem(at: root) }
    let profile = root.appendingPathComponent("profile", isDirectory: true)
    let prefix = "Enbu smoke " + UUID().uuidString
    let folders = [" A", " B", " Bad"].map {
        downloads.appendingPathComponent(prefix + $0, isDirectory: true)
    }
    try fm.createDirectory(at: profile, withIntermediateDirectories: false)
    var createdFolders = [URL]()
    defer { for folder in createdFolders { try? fm.removeItem(at: folder) } }
    for folder in folders {
        try fm.createDirectory(at: folder, withIntermediateDirectories: false,
                               attributes: [.posixPermissions: 0o700])
        createdFolders.append(folder)
    }
    let descriptor = folders[2].appendingPathComponent("enbu.artifact.json")
    let malformed = Data("not valid JSON\n".utf8)
    try malformed.write(to: descriptor)
    let config = profile.appendingPathComponent("enbu/gui.toml")
    let enbu = bundle.appendingPathComponent("Contents/MacOS/enbu-desktop")
    guard fm.isExecutableFile(atPath: enbu.path) else { throw Failure("not a built enbu .app") }

    func launch(_ extra: [String] = []) throws -> Process {
        let p = Process()
        p.executableURL = enbu
        p.currentDirectoryURL = root
        p.environment = [
            "XDG_DATA_HOME": profile.path, "HOME": root.path, "PATH": "/usr/bin:/bin",
            "LANG": "en_US.UTF-8", "TMPDIR": root.path
        ]
        p.arguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"] + extra
        p.standardOutput = FileHandle.nullDevice
        p.standardError = FileHandle.nullDevice
        try p.run()
        return p
    }
    func stop(_ p: Process) {
        guard p.isRunning else { return }
        p.terminate()
        let deadline = ProcessInfo.processInfo.systemUptime + 2
        while p.isRunning, ProcessInfo.processInfo.systemUptime < deadline {
            Thread.sleep(forTimeInterval: 0.05)
        }
        if p.isRunning {
            _ = kill(p.processIdentifier, SIGKILL)
            p.waitUntilExit()
        }
    }

    func settingsSnapshot() throws -> Data? {
        do { return try Data(contentsOf: config) }
        catch let error as CocoaError where error.code == .fileReadNoSuchFile || error.code == .fileNoSuchFile { return nil }
    }

    func checkNativeRelaunch(_ app: Process, _ ax: AXUIElement, _ original: AXUIElement) throws {
        let started = ProcessInfo.processInfo.systemUptime
        let pid = app.processIdentifier
        let expected = try settingsSnapshot()
        guard let minimise = elementAttribute(original, kAXMinimizeButtonAttribute),
              ownerPID(minimise) == pid else { throw Failure("no owned native minimise button") }
        try press(minimise, "minimise actual enbu window")
        _ = try wait("original enbu window natively minimised") {
            attr(original, kAXMinimizedAttribute) as? Bool == true ? true : nil
        }

        let marker = "enbu-smoke-relaunch-" + UUID().uuidString
        let second = try launch([marker])
        defer { stop(second) }
        let secondary = AXUIElementCreateApplication(second.processIdentifier)
        _ = AXUIElementSetMessagingTimeout(secondary, 0.3)
        var duplicate = false
        _ = try wait("second enbu process exits without a duplicate window") { () -> Bool? in
            if !second.isRunning { return true }
            let windows = attr(secondary, kAXWindowsAttribute) as? [AXUIElement] ?? []
            duplicate = windows.contains { ownerPID($0) == second.processIdentifier }
            return duplicate ? true : nil
        }
        guard !duplicate, !second.isRunning, second.terminationReason == .exit,
              second.terminationStatus == 0, app.isRunning else {
            throw Failure("second launch opened a window, failed to exit normally, or replaced the original process")
        }
        print("Native relaunch: duplicate child exited 0 without an observed window")

        let logs = root.appendingPathComponent("Library/Caches/enbu")
        _ = try wait("original app receives second-launch event") { () -> Bool? in
            guard let names = try? fm.contentsOfDirectory(atPath: logs.path),
                  let own = names.first(where: { $0.hasSuffix("-\(pid).log") }),
                  let raw = try? String(contentsOf: logs.appendingPathComponent(own), encoding: .utf8) else { return nil }
            let received = raw.split(separator: "\n").contains { $0.contains(marker) && $0.contains("second instance launch") }
            return received ? true : nil
        }
        print("Native relaunch: original process received the correlated callback")
        _ = try wait("original enbu window restored and focused by macOS") { () -> Bool? in
            guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
                  attr(original, kAXMinimizedAttribute) as? Bool == false,
                  let focused = elementAttribute(ax, kAXFocusedWindowAttribute),
                  CFEqual(focused, original) else { return nil }
            return true
        }
        let windows = (attr(ax, kAXWindowsAttribute) as? [AXUIElement] ?? []).filter {
            ownerPID($0) == pid && matches($0, [kAXWindowRole], ["enbu"])
        }
        guard windows.count == 1, CFEqual(windows[0], original) else {
            throw Failure("relaunch did not preserve exactly one original enbu window")
        }
        guard try settingsSnapshot() == expected else {
            throw Failure("native relaunch changed workspace selection")
        }
        let elapsed = Int((ProcessInfo.processInfo.systemUptime - started) * 1_000)
        print("PASS native relaunch (\(elapsed) ms): same minimised window restored and focused; second process exited")
    }

    let app = try launch()
    defer { stop(app) }
    let ax = AXUIElementCreateApplication(app.processIdentifier)
    _ = AXUIElementSetMessagingTimeout(ax, 0.5)

    // Unlike the picker stage, this needs no selected workspace. Capture the
    // outcome before any recovery can restore the window that the app did not.
    var original: AXUIElement?
    var relaunchFailure: Error?
    do {
        let pid = app.processIdentifier
        _ = NSRunningApplication(processIdentifier: pid)?.activate(options: [.activateIgnoringOtherApps])
        _ = try element(ax, [kAXButtonRole], ["Open folder…"])
        let window: AXUIElement = try wait("original enbu focused native window") {
            guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
                  let focused = elementAttribute(ax, kAXFocusedWindowAttribute),
                  ownerPID(focused) == pid,
                  matches(focused, [kAXWindowRole], ["enbu"]) else { return nil }
            return focused
        }
        original = window
        try checkNativeRelaunch(app, ax, window)
    } catch {
        relaunchFailure = error
        output("FAIL macOS native relaunch: \(error)")
        guard app.isRunning else { throw Failure("original app exited; picker not run") }
        if let window = original, attr(window, kAXMinimizedAttribute) as? Bool == true {
            guard ownerPID(window) == app.processIdentifier,
                  AXUIElementSetAttributeValue(window, kAXMinimizedAttribute as CFString, kCFBooleanFalse) == .success else {
                throw Failure("could not restore the original app for the independent picker")
            }
            _ = try wait("original window restored for independent picker") { () -> Bool? in
                attr(window, kAXMinimizedAttribute) as? Bool == false ? true : nil
            }
        }
    }

    try choose(ax, app.processIdentifier, ["Open folder…"], folders[0])
    let initial = try checkedConfig(config, folders[0])
    _ = try wait("setup visible for initial folder") { heading(ax, "Set up enbu") ? true : nil }
    try resize(ax)
    try press(element(ax, [NSAccessibility.Role.link.rawValue], ["Settings"]), "open compact settings")
    _ = try wait("Settings route") { heading(ax, "Settings") ? true : nil }

    try choose(ax, app.processIdentifier, ["Open folder…"], nil)
    // Wait for a complete frontend↔native picker cycle, not just dismissal.
    _ = try wait("picker action complete after cancel") {
        find(ax) {
            matches($0, [kAXButtonRole], ["Open folder…"]) &&
                (attr($0, kAXEnabledAttribute) as? Bool == true)
        }
    }
    guard heading(ax, "Settings"), try Data(contentsOf: config) == initial else {
        throw Failure("cancel changed Settings or the persisted selection")
    }

    try choose(ax, app.processIdentifier, ["Open folder…"], folders[2])
    _ = try element(ax, [kAXStaticTextRole], ["An unexpected error occurred.", "The input is invalid."])
    guard heading(ax, "Settings"), try Data(contentsOf: config) == initial,
          try Data(contentsOf: descriptor) == malformed else {
        throw Failure("invalid workspace changed Settings, selection, or descriptor")
    }

    try choose(ax, app.processIdentifier, ["Open folder…"], folders[1])
    let saved = try checkedConfig(config, folders[1])
    _ = try wait("successful switch closed Settings") { heading(ax, "Set up enbu") ? true : nil }
    stop(app)

    let restarted = try launch()
    defer { stop(restarted) }
    let newAX = AXUIElementCreateApplication(restarted.processIdentifier)
    _ = AXUIElementSetMessagingTimeout(newAX, 0.5)
    _ = try wait("restored workspace screen on fresh process") {
        heading(newAX, "Set up enbu") ? true : nil
    }
    guard try Data(contentsOf: config) == saved else { throw Failure("restart changed the saved selection") }
    try choose(newAX, restarted.processIdentifier, ["Add folder", "Open folder…"], folders[0])
    _ = try checkedConfig(config, folders[0])
    print("PASS macOS native picker: select A, cancel, reject invalid, select B, restart B, switch A")
    if let relaunchFailure { throw relaunchFailure }
}

// Opt-in only: production bundle, real NSWindow, test-owned workspace and OCI.
func runUnsavedClose(_ bundle: URL, registry: URL) throws {
    let started = ProcessInfo.processInfo.systemUptime
    let fm = FileManager.default
    let host = ProcessInfo.processInfo.environment
    guard host["GITHUB_ACTIONS"] == "true", host["RUNNER_ENVIRONMENT"] == "github-hosted" else {
        throw Failure("unsaved close requires a disposable GitHub-hosted macOS runner")
    }

    let root = fm.temporaryDirectory.appendingPathComponent("enbu-close-\(UUID().uuidString)", isDirectory: true)
    try fm.createDirectory(at: root, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
    defer { try? fm.removeItem(at: root) }
    let appExecutable = bundle.appendingPathComponent("Contents/MacOS/enbu-desktop")
    guard fm.isExecutableFile(atPath: appExecutable.path), fm.isExecutableFile(atPath: registry.path) else {
        throw Failure("the staged enbu app or test registry executable is missing")
    }
    let workspace = root.appendingPathComponent("workspace", isDirectory: true)
    let profile = root.appendingPathComponent("data", isDirectory: true)
    let docker = root.appendingPathComponent("docker", isDirectory: true)
    for folder in [workspace, profile, docker] {
        try fm.createDirectory(at: folder, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
    }
    let tracked = workspace.appendingPathComponent(".env")
    let original = Data("NATIVE_ORIGINAL=fixture-value\n".utf8)
    try original.write(to: tracked)

    let environment = [
        "HOME": root.path, "XDG_DATA_HOME": profile.path, "TMPDIR": root.path,
        "DOCKER_CONFIG": docker.path, "PATH": "/usr/bin:/bin", "LANG": "en_US.UTF-8",
        "ENBU_IDENTITY_BACKEND": "keyring",
    ]
    func stopChild(_ child: Process) {
        guard child.isRunning else { return }
        child.terminate()
        let deadline = ProcessInfo.processInfo.systemUptime + 2
        while child.isRunning && ProcessInfo.processInfo.systemUptime < deadline {
            Thread.sleep(forTimeInterval: 0.05)
        }
        if child.isRunning {
            _ = kill(child.processIdentifier, SIGKILL)
            child.waitUntilExit()
        }
    }

    // The helper publishes its one-line lease only after binding its own
    // loopback listener. Read at most 257 bytes without waiting on a pipe.
    let readiness = root.appendingPathComponent("registry.stdout")
    guard fm.createFile(atPath: readiness.path, contents: nil, attributes: [.posixPermissions: 0o600]) else {
        throw Failure("could not create isolated registry readiness file")
    }
    let sink = try FileHandle(forWritingTo: readiness)
    defer { try? sink.close() }
    let registryProcess = Process()
    registryProcess.executableURL = registry
    registryProcess.currentDirectoryURL = root
    registryProcess.environment = environment
    registryProcess.standardOutput = sink
    registryProcess.standardError = FileHandle.nullDevice
    try registryProcess.run()
    defer { stopChild(registryProcess) }
    let storage = try wait("bounded test registry readiness") { () -> String? in
        guard registryProcess.isRunning,
              let reader = try? FileHandle(forReadingFrom: readiness) else { return nil }
        defer { try? reader.close() }
        guard let data = try? reader.read(upToCount: 257), data.count <= 256,
              let line = String(data: data, encoding: .utf8), line.hasSuffix("\n") else { return nil }
        let value = String(line.dropLast())
        guard let url = URLComponents(string: value), url.scheme == "oci", url.host == "127.0.0.1",
              let port = url.port, (1...65535).contains(port),
              value == "oci://127.0.0.1:\(port)/native-smoke/close?plain_http=true" else { return nil }
        return value
    }

    let app = Process()
    app.executableURL = appExecutable
    app.currentDirectoryURL = root
    app.environment = environment
    app.arguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
    app.standardOutput = FileHandle.nullDevice
    app.standardError = FileHandle.nullDevice
    try app.run()
    defer { stopChild(app) }
    let pid = app.processIdentifier
    let ax = AXUIElementCreateApplication(pid)
    _ = AXUIElementSetMessagingTimeout(ax, 0.5)
    let window = try wait("owned enbu window for unsaved close") { () -> AXUIElement? in
        (attr(ax, kAXWindowsAttribute) as? [AXUIElement])?.first {
            ownerPID($0) == pid && matches($0, [kAXWindowRole], ["enbu"])
        }
    }

    // WebKit controls use the ordinary AXChildren tree like the baseline
    // smoke. Do not apply the NSOpenPanel row walk to the renderer.
    func content(_ matches: (AXUIElement) -> Bool) -> AXUIElement? {
        if let node = find(window, { ownerPID($0) == pid && matches($0) }) { return node }
        return find(ax) { node in
            guard ownerPID(node) == pid, matches(node) else { return false }
            if let owner = elementAttribute(node, kAXWindowAttribute),
               ownerPID(owner) == pid, CFEqual(owner, window) { return true }
            var ancestor = elementAttribute(node, kAXParentAttribute)
            for _ in 0..<12 {
                guard let parent = ancestor else { break }
                if CFEqual(parent, window) { return true }
                ancestor = elementAttribute(parent, kAXParentAttribute)
            }
            return false
        }
    }
    func button(_ name: String) throws -> AXUIElement {
        try wait("enabled owned \(name) action") { () -> AXUIElement? in
            guard app.isRunning && registryProcess.isRunning else { return nil }
            return content {
                matches($0, [kAXButtonRole], [name]) && attr($0, kAXEnabledAttribute) as? Bool == true
            }
        }
    }
    func field(_ label: String) -> AXUIElement? {
        content { node in
            guard text(node, [kAXRoleAttribute]).contains(kAXTextFieldRole) else { return false }
            if text(node, [kAXTitleAttribute, kAXDescriptionAttribute]).contains(label) { return true }
            guard let title = elementAttribute(node, kAXTitleUIElementAttribute), ownerPID(title) == pid else {
                return false
            }
            return text(title, [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute]).contains(label)
        }
    }
    func fill(_ label: String, _ value: String, focus: Bool = false) throws {
        let input = try wait("owned text field \(label)") { field(label) }
        if focus {
            guard AXUIElementSetAttributeValue(input, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success else {
                throw Failure("the fixture draft field did not accept native focus")
            }
            _ = try wait("native keyboard focus on the exact owned draft field") { () -> Bool? in
                guard let focused = elementAttribute(ax, kAXFocusedUIElementAttribute),
                      ownerPID(focused) == pid, CFEqual(focused, input) else { return nil }
                return true
            }
        }
        var writable = DarwinBoolean(false)
        guard AXUIElementIsAttributeSettable(input, kAXValueAttribute as CFString, &writable) == .success,
              writable.boolValue,
              AXUIElementSetAttributeValue(input, kAXValueAttribute as CFString, value as CFString) == .success else {
            throw Failure("owned AX field \(label) does not accept a semantic text edit")
        }
        _ = try wait("exact value acknowledged for \(label)") { () -> Bool? in
            text(input, [kAXValueAttribute]).contains(value) ? true : nil
        }
    }
    func fillStorage(_ url: String) throws {
        let input = try wait("Storage field in the owned setup window") { field("Storage") }
        guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
              AXUIElementSetAttributeValue(input, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success else {
            throw Failure("could not focus Storage in the frontmost owned setup window")
        }
        _ = try wait("native focus on the exact owned Storage field") { () -> Bool? in
            guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
                  let fresh = field("Storage"), CFEqual(fresh, input),
                  let focused = elementAttribute(ax, kAXFocusedUIElementAttribute),
                  ownerPID(focused) == pid, CFEqual(focused, fresh) else { return nil }
            return true
        }
        var writable = DarwinBoolean(false)
        guard AXUIElementIsAttributeSettable(input, kAXValueAttribute as CFString, &writable) == .success,
              writable.boolValue,
              AXUIElementSetAttributeValue(input, kAXValueAttribute as CFString, url as CFString) == .success else {
            throw Failure("the exact focused Storage field did not accept the edit")
        }
        // A fresh read of the owned control and the renderer's enabled Create
        // action distinguish a committed edit from a setter acknowledgement.
        _ = try wait("renderer-acknowledged exact Storage and enabled Create workspace") { () -> Bool? in
            guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
                  let fresh = field("Storage"),
                  let current = text(fresh, [kAXValueAttribute]).first, current.utf8.elementsEqual(url.utf8),
                  content({
                      matches($0, [kAXButtonRole], ["Create workspace"]) &&
                          attr($0, kAXEnabledAttribute) as? Bool == true
                  }) != nil else { return nil }
            return true
        }
    }
    func present(_ words: String) -> Bool {
        content { matches($0, [kAXStaticTextRole], [words]) } != nil
    }
    func requireUntouched(_ paths: [String]) throws {
        guard try Data(contentsOf: tracked) == original,
              try fm.contentsOfDirectory(atPath: workspace.path).sorted() == paths else {
            throw Failure("the in-editor close journey changed the original file or created a proposal")
        }
    }

    _ = NSRunningApplication(processIdentifier: pid)?.activate(options: [.activateIgnoringOtherApps])
    do {
        _ = try wait("the staged app is frontmost before welcome input") { () -> Bool? in
            app.isRunning && NSWorkspace.shared.frontmostApplication?.processIdentifier == pid ? true : nil
        }
        try press(button("Enter a path…"), "open the normal path form")
        try fill("Folder", workspace.path)
    } catch {
        let front = NSWorkspace.shared.frontmostApplication?.processIdentifier == pid
        output("Native admission diagnostic: app=\(app.isRunning) OCI=\(registryProcess.isRunning) frontmost=\(front)")
        // Read only fixed startup labels and control state; never log field values,
        // URLs, arbitrary labels, or anything from an unrelated application.
        let known = ["Enter a path…", "Open folder…", "Start", "Loading...", "Set up enbu"]
        for (scope, root) in [("window", window), ("app", ax)] {
            var hits = [String]()
            let cutoff = ProcessInfo.processInfo.systemUptime + 1
            _ = find(root) { node in
                if ProcessInfo.processInfo.systemUptime >= cutoff || hits.count >= 10 { return true }
                guard let role = text(node, [kAXRoleAttribute]).first,
                      [kAXButtonRole, kAXStaticTextRole, "AXHeading", NSAccessibility.Role.link.rawValue].contains(role),
                      let label = text(node, [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute])
                          .first(where: { known.contains($0) }) else { return false }
                let enabled = (attr(node, kAXEnabledAttribute) as? Bool).map { $0 ? "true" : "false" } ?? "missing"
                let pressable = actions(node).contains(kAXPressAction)
                hits.append("\(label):\(role)/own=\(ownerPID(node) == pid)/enabled=\(enabled)/press=\(pressable)")
                return false
            }
            output("Native admission \(scope): \(hits.joined(separator: ", "))")
        }
        throw error
    }
    try press(button("Continue"), "select isolated workspace")
    try fillStorage(storage)
    try press(button("Create workspace"), "initialize workspace with normal keyring identity")
    _ = try wait("normal local workspace track form") { field("Path in the repository") }
    let descriptor = workspace.appendingPathComponent("enbu.artifact.json")
    let location = try JSONSerialization.jsonObject(with: Data(contentsOf: descriptor)) as? [String: Any]
    guard location?["storage"] as? String == storage else {
        throw Failure("the packaged app did not create the exact anonymous local workspace")
    }
    print("PASS macOS packaged fixture admission: ordinary anonymous OCI / generated runner keyring identity")
    try fill("Path in the repository", ".env")
    try press(button("Track file"), "track the existing synthetic dotenv file")
    try press(button("Edit .env variables"), "open the normal dotenv editor")
    let paths = try fm.contentsOfDirectory(atPath: workspace.path).sorted()
    guard paths.contains("enbu.artifact.json"), paths.contains(".env"),
          paths.filter({ $0.hasPrefix(".env") }) == [".env"],
          !paths.contains(where: { $0.hasPrefix(".enbu-dotenv-") }) else {
        throw Failure("workspace did not contain exactly the expected tracked dotenv and no proposal")
    }
    let name = "Variable name 1"
    let changed = "NATIVE_EDITED"
    let before = try wait("original variable name in owned editor") { field(name) }
    guard text(before, [kAXValueAttribute]).contains("NATIVE_ORIGINAL") else {
        throw Failure("editor did not load the original fixture")
    }
    try fill(name, changed, focus: true)
    _ = try wait("visible unsaved state and exact edited variable") { () -> Bool? in
        guard let input = field(name), text(input, [kAXValueAttribute]).contains(changed),
              present("Unsaved changes.") else { return nil }
        return true
    }
    try requireUntouched(paths)

    guard let close = elementAttribute(window, kAXCloseButtonAttribute), ownerPID(close) == pid else {
        throw Failure("the actual enbu NSWindow has no owned close control")
    }
    try press(close, "attempt to close the actual NSWindow while editing")
    // A successful AXPress only means the event was accepted. Observe the
    // expected veto for a bounded interval, allowing the native event to run.
    let deadline = ProcessInfo.processInfo.systemUptime + 1
    repeat {
        guard app.isRunning,
              let windows = attr(ax, kAXWindowsAttribute) as? [AXUIElement],
              windows.contains(where: { ownerPID($0) == pid && CFEqual($0, window) }),
              let input = field(name), text(input, [kAXValueAttribute]).contains(changed),
              present("Unsaved changes.") else {
            throw Failure("the native close did not preserve this window and its exact unsaved draft")
        }
        Thread.sleep(forTimeInterval: 0.08)
    } while ProcessInfo.processInfo.systemUptime < deadline
    try requireUntouched(paths)

    try press(button("Cancel"), "ask to cancel the dirty editor")
    try press(button("Discard changes"), "discard synthetic draft without writing")
    _ = try wait("editor closed before repeating native close") { () -> Bool? in
        guard field(name) == nil, !present("Unsaved changes.") else { return nil }
        return true
    }
    try requireUntouched(paths)
    guard let sameClose = elementAttribute(window, kAXCloseButtonAttribute),
          ownerPID(sameClose) == pid, CFEqual(close, sameClose) else {
        throw Failure("no matching owned native close control after discard")
    }
    try press(sameClose, "close the same NSWindow after discarding")
    _ = try wait("normal app exit after the second native close") { () -> Bool? in
        app.isRunning ? nil : true
    }
    guard app.terminationReason == .exit, app.terminationStatus == 0 else {
        throw Failure("the app did not exit normally after the accepted close")
    }
    try requireUntouched(paths)
    let elapsed = Int((ProcessInfo.processInfo.systemUptime - started) * 1_000)
    print("PASS macOS native unsaved close: actual window veto, exact unsaved name, discard, accepted close (\(elapsed) ms)")
}

let args = Array(CommandLine.arguments.dropFirst())
if args.count == 3 && args[1] == "--unsaved-close-fixture" {
    if let reason = preflight() {
        output("NOT RUN: macOS native unsaved close: \(reason)")
        exit(77)
    }
    do {
        try runUnsavedClose(
            URL(fileURLWithPath: args[0], isDirectory: true),
            registry: URL(fileURLWithPath: args[2])
        )
        exit(0)
    } catch {
        output("FAIL macOS native unsaved close: \(error)")
        exit(1)
    }
}
if args == ["--preflight"] {
    if let reason = preflight() {
        output("NOT RUN: macOS native UI: \(reason)")
        exit(77)
    }
    print("macOS native UI preflight passed (scenario not yet run)")
    exit(0)
}
guard args.count == 1 else {
    output("usage: gui-native-macos --preflight | /path/to/enbu-desktop.app")
    exit(2)
}
if let reason = preflight() {
    output("NOT RUN: macOS native UI: \(reason)")
    exit(77)
}
do {
    try run(URL(fileURLWithPath: args[0], isDirectory: true))
} catch {
    output("FAIL macOS native UI: \(error)")
    exit(1)
}
