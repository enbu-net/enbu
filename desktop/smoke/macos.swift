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
    guard CGPreflightPostEventAccess() else { return "this driver lacks permission to post app-targeted key events" }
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

func isPathEdit(_ node: AXUIElement) -> Bool {
    text(node, [kAXRoleAttribute]).contains { $0 == kAXTextFieldRole || $0 == kAXComboBoxRole }
}

func inNativePicker(_ node: AXUIElement, _ originalPanel: AXUIElement) -> Bool {
    var parent = elementAttribute(node, kAXParentAttribute)
    for _ in 0..<12 {
        guard let current = parent else { return false }
        let role = text(current, [kAXRoleAttribute]).first
        if role == "AXWebArea" { return false }
        if CFEqual(current, originalPanel) || role == kAXSheetRole { return true }
        if role == kAXWindowRole &&
            text(current, [kAXTitleAttribute]).contains("Go to Folder") { return true }
        parent = elementAttribute(current, kAXParentAttribute)
    }
    return false
}

func text(_ node: AXUIElement, _ keys: [String]) -> [String] {
    keys.compactMap { attr(node, $0) as? String }
}

func find(_ root: AXUIElement, _ matches: (AXUIElement) -> Bool) -> AXUIElement? {
    var nodes = [root]
    var seen = Set<CFHashCode>()
    for index in 0..<500 {
        guard index < nodes.count else { break }
        let node = nodes[index]
        guard seen.insert(CFHash(node)).inserted else { continue }
        if matches(node) { return node }
        nodes += (attr(node, kAXChildrenAttribute) as? [AXUIElement] ?? []).prefix(500 - min(500, nodes.count))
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

func key(_ pid: pid_t, _ key: CGKeyCode, flags: CGEventFlags = []) throws {
    // Used only for native NSOpenPanel's Go to Folder shortcut. Never post
    // to the session or other processes, and never use the system clipboard.
    guard kill(pid, 0) == 0,
          let down = CGEvent(keyboardEventSource: nil, virtualKey: key, keyDown: true),
          let up = CGEvent(keyboardEventSource: nil, virtualKey: key, keyDown: false) else {
        throw Failure("could not construct key input for enbu")
    }
    down.flags = flags
    up.flags = flags
    down.postToPid(pid)
    up.postToPid(pid)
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

func choose(_ ax: AXUIElement, _ pid: pid_t, _ labels: [String], _ path: URL?) throws {
    try press(element(ax, [kAXButtonRole], labels), "open native folder picker")
    let openPanel = try wait("native folder picker") { panel(ax) }
    if let path {
        var alreadyPresent = [AXUIElement]()
        _ = find(openPanel) { node in
            if isPathEdit(node) { alreadyPresent.append(node) }
            return false
        }
        if let originalFocus = elementAttribute(ax, kAXFocusedUIElementAttribute) {
            alreadyPresent.append(originalFocus)
        }
        try key(pid, 5, flags: [.maskCommand, .maskShift]) // ANSI G
        let field: AXUIElement
        do {
            field = try wait("Go to Folder path input") {
                // The new native sheet may be part of the app’s focus tree but
                // not of the original NSOpenPanel subtree. Refuse an existing
                // field (including the picker search box), a WebKit input, or
                // a focused element from another process.
                let focused = [
                    elementAttribute(ax, kAXFocusedUIElementAttribute),
                    elementAttribute(openPanel, kAXFocusedUIElementAttribute),
                    find(openPanel) { node in
                        isPathEdit(node) && (attr(node, kAXFocusedAttribute) as? Bool == true)
                    }
                ].compactMap { $0 }
                for node in focused {
                    guard isPathEdit(node), ownerPID(node) == pid,
                          !alreadyPresent.contains(where: { CFEqual(node, $0) }),
                          inNativePicker(node, openPanel), panel(ax) != nil else { continue }
                    var editable = DarwinBoolean(false)
                    if AXUIElementIsAttributeSettable(node, kAXValueAttribute as CFString, &editable) == .success,
                       editable.boolValue { return node }
                }
                return nil
            }
        } catch {
            // Log app-scoped roles and ownership, not field text or paths.
            let focus = elementAttribute(ax, kAXFocusedUIElementAttribute)
            let role = focus.flatMap { text($0, [kAXRoleAttribute]).first } ?? "none"
            let owner = focus.flatMap(ownerPID).map(String.init) ?? "none"
            let isFrontmost = NSWorkspace.shared.frontmostApplication?.processIdentifier == pid
            output("Go to Folder diagnostic: app frontmost=\(isFrontmost), app PID=\(pid), focused role=\(role), focused PID=\(owner), original editor count=\(alreadyPresent.count), native picker present=\(panel(ax) != nil)")
            throw error
        }
        let value = path.path as CFString
        let result = AXUIElementSetAttributeValue(field, kAXValueAttribute as CFString, value)
        guard result == .success else { throw Failure("set native Go to Folder path: \(result.rawValue)") }
        try key(pid, 36) // Return accepts the Go to Folder path
        _ = try wait("Go to Folder path confirmed") {
            (attr(field, kAXFocusedAttribute) as? Bool == true) ? nil : true
        }
        let confirm = try wait("enabled native folder confirmation") {
            find(openPanel) {
                matches($0, [kAXButtonRole], ["Open", "Choose"]) &&
                    attr($0, kAXEnabledAttribute) as? Bool == true
            }
        }
        try press(confirm, "confirm directory")
    } else {
        try press(element(openPanel, [kAXButtonRole], ["Cancel"]), "cancel native folder picker")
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
    let root = fm.temporaryDirectory.appendingPathComponent("enbu-ui-\(UUID().uuidString)", isDirectory: true)
    try fm.createDirectory(at: root, withIntermediateDirectories: false,
                           attributes: [.posixPermissions: 0o700])
    defer { try? fm.removeItem(at: root) }
    let profile = root.appendingPathComponent("profile", isDirectory: true)
    let folders = ["A workspace", "B workspace", "Bad workspace"].map {
        root.appendingPathComponent($0, isDirectory: true)
    }
    for directory in [profile] + folders {
        try fm.createDirectory(at: directory, withIntermediateDirectories: false)
    }
    let descriptor = folders[2].appendingPathComponent("enbu.artifact.json")
    let malformed = Data("not valid JSON\n".utf8)
    try malformed.write(to: descriptor)
    let config = profile.appendingPathComponent("enbu/gui.toml")
    let enbu = bundle.appendingPathComponent("Contents/MacOS/enbu-desktop")
    guard fm.isExecutableFile(atPath: enbu.path) else { throw Failure("not a built enbu .app") }

    func launch() throws -> Process {
        let p = Process()
        p.executableURL = enbu
        p.currentDirectoryURL = root
        p.environment = [
            "XDG_DATA_HOME": profile.path, "HOME": root.path, "PATH": "/usr/bin:/bin",
            "LANG": "en_US.UTF-8", "TMPDIR": root.path
        ]
        p.arguments = ["-AppleLanguages", "(en)", "-AppleLocale", "en_US"]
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

    let app = try launch()
    defer { stop(app) }
    let ax = AXUIElementCreateApplication(app.processIdentifier)
    _ = AXUIElementSetMessagingTimeout(ax, 0.5)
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
    print("PASS macOS native UI: select A, cancel, reject invalid, select B, restart B, switch A")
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
