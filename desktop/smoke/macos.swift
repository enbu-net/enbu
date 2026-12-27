import AppKit
import ApplicationServices
import CoreServices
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

func choose(_ ax: AXUIElement, _ pid: pid_t, _ labels: [String], _ path: URL?, stage: String) throws {
    let chooser = try wait("\(stage): app-owned folder-picker control") {
        find(ax) { ownerPID($0) == pid && matches($0, [kAXButtonRole], labels) }
    }
    try press(chooser, "\(stage): open native folder picker")
    var openPanel = try wait("\(stage): native folder picker") { () -> AXUIElement? in
        guard let dialog = panel(ax), ownerPID(dialog) == pid else { return nil }
        return dialog
    }
    if let path {
        let fixture = path.lastPathComponent
        var downloadsSelected = false
        var downloadsLocation = false
        var selectionCapabilities = Set<String>()
        do {
            // The sheet's accessibility tree populates asynchronously. On
            // every poll, fetch the live owned panel and accept either the
            // exact selectable fixture or the real Downloads sidebar row.
            let ready = try wait("\(stage): owned fixture or Downloads favorite") { () -> (fixture: AXUIElement?, downloads: AXUIElement?)? in
                guard let dialog = panel(ax), ownerPID(dialog) == pid else { return nil }
                openPanel = dialog
                if let target = fixtureRow(dialog, pid, fixture, &selectionCapabilities) {
                    return (target, nil)
                }
                if let downloads = row(dialog, pid, "Downloads", sidebar: true) {
                    return (nil, downloads)
                }
                return nil
            }
            let initialTarget = ready.fixture
            if let downloads = ready.downloads {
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
    _ = try wait("\(stage): native folder picker dismissed") { panel(ax) == nil ? true : nil }
}


func findFontControl(_ ax: AXUIElement, _ pid: pid_t) -> AXUIElement? {
    find(ax) { node in
        guard ownerPID(node) == pid,
              text(node, [kAXRoleAttribute]).contains(where: {
                  [kAXTextFieldRole, kAXIncrementorRole, "AXSpinButton"].contains($0)
              }) else { return false }
        if text(node, [kAXTitleAttribute, kAXDescriptionAttribute]).contains("Font size") {
            return true
        }
        guard let label = elementAttribute(node, kAXTitleUIElementAttribute),
              ownerPID(label) == pid else { return false }
        return text(label, [kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute])
            .contains("Font size")
    }
}

func fontControl(_ ax: AXUIElement, _ pid: pid_t, stage: String = "app-owned Font size control") throws -> AXUIElement {
    try wait(stage) {
        // The number control remains focusable but read-only during the
        // brief native acknowledgement. Wait for the Settings form to be
        // ready, without blurring it or accepting a stale initial value.
        guard let field = findFontControl(ax, pid),
              attr(field, kAXEnabledAttribute) as? Bool == true,
              find(ax, { node in
                  ownerPID(node) == pid &&
                  (attr(node, kAXEnabledAttribute) as? Bool == true) &&
                  matches(node, [kAXButtonRole, kAXCheckBoxRole, "AXToggleButton"], ["Open as JSON"])
              }) != nil else { return nil }
        return field
    }
}

func fontValue(_ node: AXUIElement) -> Int? {
    let value = attr(node, kAXValueAttribute)
    if let raw = value as? String { return Int(raw) }
    return (value as? NSNumber)?.intValue
}

func changeNativeFontSize(_ ax: AXUIElement, _ pid: pid_t) throws -> Int {
    let field = try fontControl(ax, pid)
    guard let old = fontValue(field), (10...24).contains(old) else {
        throw Failure("font size is not an in-range numeric control")
    }
    let new = old < 24 ? old + 1 : old - 1
    // AXIncrement may report success without dispatching a WKWebView input
    // event. Use the owned field's real keyboard route instead.
    guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
          AXUIElementSetAttributeValue(field, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success else {
        throw Failure("could not focus the owned font size field")
    }
    _ = try wait("focused font size input belongs to the staged application") { () -> Bool? in
        guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
              let focused = elementAttribute(ax, kAXFocusedUIElementAttribute),
              ownerPID(focused) == pid, CFEqual(focused, field) else { return nil }
        return true
    }
    let arrow: CGKeyCode = old < 24 ? 126 : 125
    guard let down = CGEvent(keyboardEventSource: nil, virtualKey: arrow, keyDown: true),
          let up = CGEvent(keyboardEventSource: nil, virtualKey: arrow, keyDown: false) else {
        throw Failure("could not construct the native arrow key event")
    }
    down.postToPid(pid)
    up.postToPid(pid)
    _ = try wait("changed font size \(old) → \(new) in the live WKWebView") { () -> Bool? in
        guard let current = elementAttribute(ax, kAXFocusedUIElementAttribute),
              ownerPID(current) == pid, fontValue(current) == new else { return nil }
        return true
    }
    let live = try fontControl(ax, pid)
    guard fontValue(live) == new else { throw Failure("the labeled field did not retain the keyboard edit") }

    // A focused WKWebView number field can expose an edited DOM value even
    // when its onChange has not reached React. NumberSetting restores the
    // committed value on blur. Use a real Tab and verify that value before exit.
    guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
          let focused = elementAttribute(ax, kAXFocusedUIElementAttribute),
          ownerPID(focused) == pid, CFEqual(focused, live),
          let tabDown = CGEvent(keyboardEventSource: nil, virtualKey: 48, keyDown: true),
          let tabUp = CGEvent(keyboardEventSource: nil, virtualKey: 48, keyDown: false) else {
        throw Failure("could not Tab away from the owned Font size field")
    }
    tabDown.postToPid(pid)
    tabUp.postToPid(pid)
    _ = try wait("font size field lost focus to the staged application") { () -> Bool? in
        guard NSWorkspace.shared.frontmostApplication?.processIdentifier == pid,
              let next = elementAttribute(ax, kAXFocusedUIElementAttribute),
              ownerPID(next) == pid, !CFEqual(next, live) else { return nil }
        return true
    }
    _ = try wait("font size committed after blur") { () -> Bool? in
        guard let committed = findFontControl(ax, pid), fontValue(committed) == new else { return nil }
        return true
    }
    output("Native Settings: Font size after blur = \(new)")
    return new
}

struct SettingsFont: Decodable { let fontSize: Int }

func checkedNativeFont(_ path: URL, _ expected: Int) throws {
    let stored = try JSONDecoder().decode(SettingsFont.self, from: Data(contentsOf: path))
    guard stored.fontSize == expected else {
        throw Failure("native display preferences Font size: expected \(expected), observed \(stored.fontSize)")
    }
}

func fontSizeFromSettingsDocument(_ ax: AXUIElement, _ pid: pid_t) throws -> Int {
    let openJSON = try wait("owned Open as JSON control") {
        find(ax) { node in
            ownerPID(node) == pid && (attr(node, kAXEnabledAttribute) as? Bool == true) && matches(node, [kAXButtonRole, kAXCheckBoxRole, "AXToggleButton"], ["Open as JSON"])
        }
    }
    try press(openJSON, "open Settings JSON from the native Settings view")
    return try wait("Font size in the visible Settings document") {
        guard let editor = find(ax, { node in
            ownerPID(node) == pid && text(node, [kAXRoleAttribute]).contains(kAXTextAreaRole)
        }), let value = attr(editor, kAXValueAttribute) as? String else { return nil }
        return (try? JSONDecoder().decode(SettingsFont.self, from: Data(value.utf8)))?.fontSize
    }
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

// The repository buttons already expose the live session selection as aria-current.
func checkedCurrentWorkspace(_ ax: AXUIElement, _ active: URL, _ inactive: URL) throws {
    let activeLabels = [active.path, active.resolvingSymlinksInPath().path]
    let inactiveLabels = [inactive.path, inactive.resolvingSymlinksInPath().path]
    _ = try wait("active sidebar workspace \(active.lastPathComponent)") { () -> Bool? in
        guard let activeButton = find(ax, { matches($0, [kAXButtonRole], activeLabels) }),
              let inactiveButton = find(ax, { matches($0, [kAXButtonRole], inactiveLabels) }),
              attr(activeButton, "AXARIACurrent") as? String == "true" else { return nil }
        let inactiveState = attr(inactiveButton, "AXARIACurrent")
        return inactiveState == nil || inactiveState as? String == "false" ? true : nil
    }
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
        return choices.contains { choice in
            let wanted = "selected_repo = \"\(choice)\""
            return recorded.map { $0.utf8.elementsEqual(wanted.utf8) } == true
        } ? data : nil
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
    let folders = [" A", " B 試験用 日本語", " Bad"].map {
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
    let display = profile.appendingPathComponent("enbu/display.json")
    var completed = false
    defer {
        if !completed {
            // The disposable profile contains only controlled synthetic smoke data.
            // Keep the diagnostic bounded before its directory is removed.
            let logs = root.appendingPathComponent("Library/Logs/enbu")
            if let entries = try? fm.contentsOfDirectory(atPath: logs.path) {
                for own in entries.sorted().suffix(3) {
                    if let contents = try? String(contentsOf: logs.appendingPathComponent(own), encoding: .utf8) {
                        output("Native startup log \(own) (last 30 lines):")
                        for line in contents.split(separator: "\n").suffix(30) { output(String(line)) }
                    }
                }
            }
            output("Native startup: display file exists=\(fm.fileExists(atPath: display.path))")
        }
    }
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

        let logs = root.appendingPathComponent("Library/Logs/enbu")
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

    func checkNativeOpenURL(_ app: Process, _ ax: AXUIElement, _ window: AXUIElement) throws {
        let pid = app.processIdentifier
        // Register the staged bundle only: this leaves the user's preferred
        // handler alone, so check that macOS picks this bundle for the link.
        guard LSRegisterURL(bundle as CFURL, true) == noErr,
              let url = URL(string: "enbu://native-smoke/\(UUID().uuidString)"),
              let handler = NSWorkspace.shared.urlForApplication(toOpen: url),
              handler.resolvingSymlinksInPath().path == bundle.resolvingSymlinksInPath().path else {
            throw Failure("macOS does not resolve enbu links to the staged app")
        }
        let before = try settingsSnapshot()
        let logs = root.appendingPathComponent("Library/Logs/enbu")
        func received() -> Int? {
            guard let names = try? fm.contentsOfDirectory(atPath: logs.path),
                  let own = names.first(where: { $0.hasSuffix("-\(pid).log") }),
                  let raw = try? String(contentsOf: logs.appendingPathComponent(own), encoding: .utf8) else { return nil }
            return raw.split(separator: "\n").filter { $0.contains("msg=\"URL opened\"") }.count
        }
        let earlier = try wait("log of the running app", received)
        guard let minimise = elementAttribute(window, kAXMinimizeButtonAttribute),
              ownerPID(minimise) == pid else { throw Failure("no owned native minimise button before the link") }
        try press(minimise, "minimise enbu before opening the link")
        _ = try wait("enbu window minimised before opening the link") {
            attr(window, kAXMinimizedAttribute) as? Bool == true ? true : nil
        }

        guard NSWorkspace.shared.open(url) else { throw Failure("macOS could not open the enbu link") }
        _ = try wait("the running app received the link") { received() == earlier + 1 ? true : nil }
        // Which app is frontmost is not checked: a command-line driver has no
        // foreground activation to hand to the app, unlike a person's click.
        _ = try wait("the link restored and focused the same window") { () -> Bool? in
            guard attr(window, kAXMinimizedAttribute) as? Bool == false,
                  let focused = elementAttribute(ax, kAXFocusedWindowAttribute),
                  ownerPID(focused) == pid, CFEqual(focused, window) else { return nil }
            return true
        }
        guard let id = Bundle(url: bundle)?.bundleIdentifier,
              NSRunningApplication.runningApplications(withBundleIdentifier: id).map(\.processIdentifier) == [pid],
              received() == earlier + 1, try settingsSnapshot() == before else {
            throw Failure("the link started another process, arrived twice, or changed the workspace selection")
        }
        print("PASS macOS enbu link: delivered once to the running app, same window restored, workspace unchanged")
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

    try choose(ax, app.processIdentifier, ["Open folder…"], folders[0], stage: "initial workspace")
    let initial = try checkedConfig(config, folders[0])
    _ = try wait("setup visible for initial folder") { heading(ax, "Set up enbu") ? true : nil }
    try resize(ax)
    try press(element(ax, [NSAccessibility.Role.link.rawValue], ["Settings"]), "open compact settings")
    _ = try wait("Settings route") { heading(ax, "Settings") ? true : nil }
    try choose(ax, app.processIdentifier, ["Open folder…"], nil, stage: "cancel from Settings")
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

    try choose(ax, app.processIdentifier, ["Open folder…"], folders[2], stage: "malformed workspace")
    _ = try element(ax, [kAXStaticTextRole], ["An unexpected error occurred.", "The input is invalid."])
    guard heading(ax, "Settings"), try Data(contentsOf: config) == initial,
          try Data(contentsOf: descriptor) == malformed else {
        throw Failure("invalid workspace changed Settings, selection, or descriptor")
    }

    try choose(ax, app.processIdentifier, ["Open folder…"], folders[1], stage: "switch to workspace B")
    let saved = try checkedConfig(config, folders[1])
    _ = try wait("successful switch closed Settings") { heading(ax, "Set up enbu") ? true : nil }

    // Finish the initial picker checks before sending the native preference input.
    let compactSettings = try wait("compact Settings link before editing Font size") {
        find(ax) {
            ownerPID($0) == app.processIdentifier &&
                matches($0, [NSAccessibility.Role.link.rawValue], ["Settings"])
        }
    }
    try press(compactSettings, "reopen compact Settings for the preference edit")
    _ = try wait("Settings route before editing Font size") { heading(ax, "Settings") ? true : nil }
    let editedFontSize = try changeNativeFontSize(ax, app.processIdentifier)
    output("Native Settings: live compact Font size changed to \(editedFontSize)")
    let committedFontSize = try fontSizeFromSettingsDocument(ax, app.processIdentifier)
    guard committedFontSize == editedFontSize else {
        throw Failure("font size edit did not reach Settings before restart: expected \(editedFontSize), saw \(committedFontSize)")
    }
    output("Native Settings: Settings document confirmed Font size \(committedFontSize) before restart")
    try checkedNativeFont(display, editedFontSize)
    output("Native Settings: atomic desktop preference file confirmed Font size \(editedFontSize) before close")

    // The native write has been acknowledged. Exercise the user's normal
    // close path, not the forced-stop cleanup used for a failing scenario.
    // Require a graceful process exit before testing the fresh launch.
    let closingWindow = try mainWindow(ax)
    guard let close = elementAttribute(closingWindow, kAXCloseButtonAttribute),
          ownerPID(close) == app.processIdentifier else {
        throw Failure("no owned native close button before restart")
    }
    // The accessibility peer can disappear while replying to its own close
    // action. Only CannotComplete is eligible for outcome-based verification.
    // Do not retry the press or send a process signal; require a clean exit
    // and the native controller's actual flush approval, even on AX success.
    let closeResult = AXUIElementPerformAction(close, kAXPressAction as CFString)
    guard closeResult == .success || closeResult == .cannotComplete else {
        throw Failure("close actual enbu window before restart: accessibility press \(closeResult.rawValue)")
    }
    _ = try wait("enbu exited normally after the native close (AX \(closeResult.rawValue))") {
        app.isRunning ? nil : true
    }
    app.waitUntilExit()
    guard app.terminationReason == .exit, app.terminationStatus == 0 else {
        throw Failure("enbu did not exit successfully after native close")
    }
    let closeLogs = root.appendingPathComponent("Library/Logs/enbu")
    guard let logNames = try? fm.contentsOfDirectory(atPath: closeLogs.path),
          let ownLog = logNames.first(where: { $0.hasSuffix("-\(app.processIdentifier).log") }),
          let closeLog = try? String(contentsOf: closeLogs.appendingPathComponent(ownLog), encoding: .utf8),
          closeLog.contains("msg=\"native display close requested\""),
          closeLog.contains("msg=\"native display close approved\"") else {
        throw Failure("native close exited without the observed preference flush request and approval")
    }
    output("Native Settings: normal window close exited cleanly after flush approval (AX \(closeResult.rawValue)) before restart")

    let restarted = try launch()
    defer { stop(restarted) }
    let newAX = AXUIElementCreateApplication(restarted.processIdentifier)
    _ = AXUIElementSetMessagingTimeout(newAX, 0.5)
    _ = try wait("restored workspace screen on fresh process") {
        heading(newAX, "Set up enbu") ? true : nil
    }
    guard try Data(contentsOf: config) == saved else { throw Failure("restart changed the saved selection") }
    try checkedCurrentWorkspace(newAX, folders[1], folders[0])
    try choose(newAX, restarted.processIdentifier, ["Add folder", "Open folder…"], folders[0], stage: "switch back after restart")
    _ = try checkedConfig(config, folders[0])
    try checkedCurrentWorkspace(newAX, folders[0], folders[1])
    print("PASS macOS native picker: select A, cancel, reject invalid, select B, restart B, switch A")
    // The checked workspace buttons above establish the wide sidebar layout.
    // Unlike the compact toolbar, the wide sidebar exposes Settings as a button.
    let pid = restarted.processIdentifier
    let settings = try wait("Settings button in the restarted app's wide sidebar") {
        find(newAX) { ownerPID($0) == pid && matches($0, [kAXButtonRole], ["Settings"]) }
    }
    try press(settings, "reopen Settings from the restarted app's sidebar")
    _ = try wait("Settings route after restart") { heading(newAX, "Settings") ? true : nil }
    let reopenedFont = try fontControl(newAX, pid, stage: "app-owned Font size control after restart")
    let reopenedValue = fontValue(reopenedFont)
    guard reopenedValue == editedFontSize else {
        throw Failure("font size did not persist after normal macOS app close: expected \(editedFontSize), observed \(String(describing: reopenedValue))")
    }
    try checkedNativeFont(display, editedFontSize)
    print("PASS macOS native Settings: real number control change persisted in the desktop preference file and WKWebView after restart")
    try checkNativeOpenURL(restarted, newAX, mainWindow(newAX))
    if let relaunchFailure { throw relaunchFailure }
    completed = true
}

let args = Array(CommandLine.arguments.dropFirst())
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
