import AppKit
import Carbon.HIToolbox
import ApplicationServices
import Security

// JSON-lines protocol over stdio. The typed Go side is internal/helper/client.go: keep the two in step.
// In : {"id":1,"cmd":"read","excluded":["bundle.id"]}
//      {"id":2,"cmd":"write","text":"...","pid":123,"method":"ax|clipboard"}
//      {"cmd":"caret","excluded":[..],"deep":true} {"cmd":"snapshot","excluded":[..],"ranges":[{"loc":0,"len":1}]}
//      {"cmd":"replace_range","loc":0,"len":3,"text":"..","expect":"..","pid":123}
//      {"id":3,"cmd":"status"} {"cmd":"prompt_ax"} {"cmd":"set_hotkey","key":"G","mods":["alt","cmd"],"slot":1}
//      {"cmd":"keychain_get|keychain_set|keychain_delete","service":"..","account":"..","value":".."}
//      {"cmd":"app_info","ids":["bundle.id"]} -> {"apps":[{"id":"..","name":"..","icon":"<base64 png>"}]}
//      {"cmd":"activate","pid":123}
//      {"id":4,"cmd":"copy","text":".."} -> sets the clipboard text; no paste, previous contents are not restored
//      Any of them may have "expires", in Unix ms: read later than that, it is not run.
// Out: {"id":1,"ok":true,...} | {"id":1,"ok":false,"error":"..."} | {"event":"hotkey","slot":1}
//      {"event":"trust"} -> the Accessibility list changed, maybe not for us: ask for "status"

let out = FileHandle.standardOutput
let outLock = NSLock()

func emit(_ obj: [String: Any]) {
    guard let data = try? JSONSerialization.data(withJSONObject: obj, options: [.withoutEscapingSlashes]) else { return }
    outLock.lock(); defer { outLock.unlock() }
    out.write(data); out.write("\n".data(using: .utf8)!)
}

func reply(_ id: Any?, _ ok: Bool, _ extra: [String: Any] = [:]) {
    var o = extra
    if let id = id { o["id"] = id }
    o["ok"] = ok
    emit(o)
}

// MARK: - Accessibility

func axTrusted(prompt: Bool = false) -> Bool {
    let opts = [kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String: prompt] as CFDictionary
    return AXIsProcessTrustedWithOptions(opts) && axAnswers()
}

/// macOS can go on calling a running process trusted after its grant is gone, so ask for something real:
/// the role of the Dock, which is always there. Only a refusal counts; a slow Dock says nothing about us.
func axAnswers() -> Bool {
    guard let dock = NSRunningApplication.runningApplications(withBundleIdentifier: "com.apple.dock").first else { return true }
    let el = AXUIElementCreateApplication(dock.processIdentifier)
    AXUIElementSetMessagingTimeout(el, 0.5)
    var role: CFTypeRef?
    return AXUIElementCopyAttributeValue(el, kAXRoleAttribute as CFString, &role) != .apiDisabled
}

/// Reports when anyone's Accessibility grant changes. macOS posts this a moment before the new answer is in, hence twice.
func watchTrust() {
    DistributedNotificationCenter.default().addObserver(forName: Notification.Name("com.apple.accessibility.api"), object: nil, queue: .main) { _ in
        for delay in [0.3, 1.5] {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { emit(["event": "trust"]) }
        }
    }
}

func axString(_ el: AXUIElement, _ attr: String) -> String? {
    var v: CFTypeRef?
    guard AXUIElementCopyAttributeValue(el, attr as CFString, &v) == .success else { return nil }
    return v as? String
}

/// Read on the main thread: from the worker, the cached value goes stale while the idle main run loop sleeps.
func frontmostApp() -> NSRunningApplication? {
    DispatchQueue.main.sync { NSWorkspace.shared.frontmostApplication }
}

/// Focused element of the frontmost app (or of `pid`), not system-wide: our own popover must never be mistaken for the target.
var axEnabledPids = Set<pid_t>()

func focusedElement(pid: pid_t? = nil) -> AXUIElement? {
    guard let p = pid ?? frontmostApp()?.processIdentifier else { return nil }
    let appEl = AXUIElementCreateApplication(p)
    if !axEnabledPids.contains(p) { // Chromium/Electron apps (Claude, Slack, Chrome) only build their AX tree on request
        axEnabledPids.insert(p)
        AXUIElementSetAttributeValue(appEl, "AXManualAccessibility" as CFString, kCFBooleanTrue)
        AXUIElementSetAttributeValue(appEl, "AXEnhancedUserInterface" as CFString, kCFBooleanTrue)
        sleepMs(120)
    }
    var v: CFTypeRef?
    guard AXUIElementCopyAttributeValue(appEl, kAXFocusedUIElementAttribute as CFString, &v) == .success,
          let v = v, CFGetTypeID(v) == AXUIElementGetTypeID() else { return nil }
    return (v as! AXUIElement)
}

func isSecure(_ el: AXUIElement) -> Bool {
    if axString(el, kAXSubroleAttribute as String) == "AXSecureTextField" { return true }
    if axString(el, kAXRoleAttribute as String) == "AXSecureTextField" { return true }
    return false
}

// MARK: - Key synthesis / clipboard

func postKey(_ code: CGKeyCode, flags: CGEventFlags) {
    let src = CGEventSource(stateID: .combinedSessionState)
    let down = CGEvent(keyboardEventSource: src, virtualKey: code, keyDown: true)
    let up = CGEvent(keyboardEventSource: src, virtualKey: code, keyDown: false)
    down?.flags = flags; up?.flags = flags
    down?.post(tap: .cgSessionEventTap)
    up?.post(tap: .cgSessionEventTap)
}

struct PasteboardSnapshot {
    let items: [[NSPasteboard.PasteboardType: Data]]
    init(_ pb: NSPasteboard) {
        items = (pb.pasteboardItems ?? []).map { item in
            var d: [NSPasteboard.PasteboardType: Data] = [:]
            for t in item.types { if let data = item.data(forType: t) { d[t] = data } }
            return d
        }
    }
    func restore(_ pb: NSPasteboard) {
        pb.clearContents()
        let objs: [NSPasteboardItem] = items.map { d in
            let it = NSPasteboardItem()
            for (t, data) in d { it.setData(data, forType: t) }
            return it
        }
        if !objs.isEmpty { pb.writeObjects(objs) }
    }
}

func sleepMs(_ ms: Int) { Thread.sleep(forTimeInterval: Double(ms) / 1000) }

func clipboardCopySelection() -> String? {
    let pb = NSPasteboard.general
    let snap = PasteboardSnapshot(pb)
    let before = pb.changeCount
    postKey(CGKeyCode(kVK_ANSI_C), flags: .maskCommand)
    var text: String? = nil
    for _ in 0..<20 {
        sleepMs(25)
        if pb.changeCount != before { text = pb.string(forType: .string); break }
    }
    if pb.changeCount != before { snap.restore(pb) }
    return text
}

/// Pastes over the selection. Returns why not, with nothing pasted, when that is no longer right.
func clipboardPaste(_ text: String, _ msg: [String: Any]) -> String? {
    let pb = NSPasteboard.general
    let snap = PasteboardSnapshot(pb)
    pb.clearContents()
    pb.setString(text, forType: .string)
    let ours = pb.changeCount
    sleepMs(150) // let the accept hotkey's modifiers release before pasting
    let problem = !inFront(msg) ? "focus_changed" : expired(msg) ? "expired" : pb.changeCount != ours ? "clipboard_changed" : nil
    if problem == nil {
        postKey(CGKeyCode(kVK_ANSI_V), flags: .maskCommand)
        sleepMs(500)
    }
    if pb.changeCount == ours { snap.restore(pb) } // else something was copied meanwhile: that is the clipboard now
    return problem
}

/// The app msg is meant for.
func target(_ msg: [String: Any]) -> pid_t? { (msg["pid"] as? Int).map { pid_t($0) } }

func inFront(_ msg: [String: Any]) -> Bool {
    guard let pid = target(msg) else { return true }
    return frontmostApp()?.processIdentifier == pid
}

func expired(_ msg: [String: Any]) -> Bool {
    guard let expires = msg["expires"] as? Double else { return false }
    return Date().timeIntervalSince1970 * 1000 > expires
}

// MARK: - Commands

func handleRead(_ id: Any?, _ msg: [String: Any]) {
    guard axTrusted() else { return reply(id, false, ["error": "accessibility_not_trusted"]) }
    guard let app = frontmostApp() else { return reply(id, false, ["error": "no_frontmost_app"]) }
    let bundle = app.bundleIdentifier ?? ""
    let appInfo: [String: Any] = ["bundleId": bundle, "appName": app.localizedName ?? "", "pid": Int(app.processIdentifier)]
    let excluded = (msg["excluded"] as? [String]) ?? []
    if excluded.contains(bundle) {
        return reply(id, false, appInfo.merging(["error": "excluded_app"]) { a, _ in a })
    }
    let el = focusedElement()
    if let el = el, isSecure(el) {
        return reply(id, false, appInfo.merging(["error": "secure_field"]) { a, _ in a })
    }
    if let el = el, let sel = axString(el, kAXSelectedTextAttribute as String), !sel.isEmpty {
        return reply(id, true, appInfo.merging(["text": sel, "method": "ax"]) { a, _ in a })
    }
    // Fallback: simulate Cmd+C.
    if let text = clipboardCopySelection(), !text.isEmpty {
        return reply(id, true, appInfo.merging(["text": text, "method": "clipboard"]) { a, _ in a })
    }
    reply(id, false, appInfo.merging(["error": "no_selection"]) { a, _ in a })
}

/// Where to anchor the typing badge: caret bounds if the app reports them, else the focused text element's frame.
func handleCaret(_ id: Any?, _ msg: [String: Any]) {
    guard axTrusted(), let app = frontmostApp() else { return reply(id, true, ["visible": false]) }
    let bundle = app.bundleIdentifier ?? ""
    if ((msg["excluded"] as? [String]) ?? []).contains(bundle) { return reply(id, true, ["visible": false]) }
    guard let el = focusedElement(), !isSecure(el) else { return reply(id, true, ["visible": false]) }
    let role = axString(el, kAXRoleAttribute as String) ?? ""
    var rangeRef: CFTypeRef?
    let hasRange = AXUIElementCopyAttributeValue(el, kAXSelectedTextRangeAttribute as CFString, &rangeRef) == .success
    guard hasRange || ["AXTextField", "AXTextArea", "AXComboBox"].contains(role) else { return reply(id, true, ["visible": false]) }
    var rect = CGRect.zero
    var precise = false
    var selLen = 0
    var cf = CFRange(location: 0, length: 0)
    if hasRange, let r = rangeRef, AXValueGetValue(r as! AXValue, .cfRange, &cf) { selLen = cf.length }
    if hasRange, let r = rangeRef {
        var b: CFTypeRef?
        if AXUIElementCopyParameterizedAttributeValue(el, kAXBoundsForRangeParameterizedAttribute as CFString, r, &b) == .success,
           let b = b, CFGetTypeID(b) == AXValueGetTypeID(),
           AXValueGetValue(b as! AXValue, .cgRect, &rect), rect.height > 0, rect.height < 200, rect.width > 0 { precise = true }
    }
    // Chromium reports 0×0 or the whole window for a range: measure the first and last selected characters instead.
    if !precise, hasRange, msg["deep"] as? Bool == true, let value = axString(el, kAXValueAttribute as String), value.utf16.count <= 20000 {
        let n = value.utf16.count
        let first = min(max(cf.length > 0 ? cf.location : cf.location - 1, 0), max(n - 1, 0))
        let last = min(max(cf.location + cf.length - 1, first), max(n - 1, 0))
        var leaves: [(el: AXUIElement, start: Int, len: Int)]? = nil
        if n > 0, let a = rangeRect(el, value, &leaves, first, 1) {
            rect = rangeRect(el, value, &leaves, last, 1).map { a.union($0) } ?? a
            precise = true
        }
    }
    if !precise {
        guard let f = frame(el) else { return reply(id, true, ["visible": false]) }
        rect = f
    }
    reply(id, true, ["visible": true, "precise": precise, "selLen": selLen, "x": rect.origin.x, "y": rect.origin.y, "w": rect.size.width, "h": rect.size.height, "bundleId": bundle])
}

func cfRangeValue(_ loc: Int, _ len: Int) -> AXValue? {
    var cf = CFRange(location: loc, length: len)
    return AXValueCreate(.cfRange, &cf)
}

/// Bounds of a range that sits on one text line; nil when the app has none (or reports the whole field/window).
func lineRect(_ el: AXUIElement, _ loc: Int, _ len: Int) -> CGRect? {
    guard let v = cfRangeValue(loc, len) else { return nil }
    var b: CFTypeRef?
    var rect = CGRect.zero
    guard AXUIElementCopyParameterizedAttributeValue(el, kAXBoundsForRangeParameterizedAttribute as CFString, v, &b) == .success,
          let b = b, CFGetTypeID(b) == AXValueGetTypeID(), AXValueGetValue(b as! AXValue, .cgRect, &rect),
          rect.height > 0, rect.height < 60, rect.width > 0 else { return nil }
    return rect
}

/// `lineRect`, falling back to the AXStaticText leaves: Chromium contenteditable answers only there, with leaf-local offsets.
func rangeRect(_ el: AXUIElement, _ value: String, _ leaves: inout [(el: AXUIElement, start: Int, len: Int)]?, _ loc: Int, _ len: Int) -> CGRect? {
    if let r = lineRect(el, loc, len) { return r }
    if leaves == nil { leaves = textLeaves(el, value) }
    guard let lf = leaves!.first(where: { loc >= $0.start && loc < $0.start + $0.len }) else { return nil }
    return lineRect(lf.el, loc - lf.start, min(len, lf.start + lf.len - loc))
}

/// AXStaticText descendants in document order, each located in `value` (UTF-16 offsets); paragraph breaks exist only in `value`.
func textLeaves(_ root: AXUIElement, _ value: String) -> [(el: AXUIElement, start: Int, len: Int)] {
    let full = value as NSString
    var out: [(el: AXUIElement, start: Int, len: Int)] = []
    var cursor = 0
    var visited = 0
    func walk(_ e: AXUIElement) {
        visited += 1
        if visited > 3000 { return }
        if axString(e, kAXRoleAttribute as String) == "AXStaticText", let t = axString(e, kAXValueAttribute as String), !t.isEmpty {
            let r = full.range(of: t, options: [], range: NSRange(location: cursor, length: full.length - cursor))
            if r.location != NSNotFound { out.append((e, r.location, r.length)); cursor = r.location + r.length }
            return
        }
        var kids: CFTypeRef?
        guard AXUIElementCopyAttributeValue(e, kAXChildrenAttribute as CFString, &kids) == .success, let list = kids as? [AXUIElement] else { return }
        for k in list { walk(k) }
    }
    walk(root)
    return out
}

/// Text, caret and per-range bounds of the focused field, for auto-check and underlines.
func handleSnapshot(_ id: Any?, _ msg: [String: Any]) {
    // Said outright: auto-check takes any other answer as proof that the permission is there.
    guard axTrusted() else { return reply(id, false, ["error": "accessibility_not_trusted"]) }
    guard let app = frontmostApp() else { return reply(id, true, ["visible": false]) }
    let bundle = app.bundleIdentifier ?? ""
    if ((msg["excluded"] as? [String]) ?? []).contains(bundle) { return reply(id, true, ["visible": false]) }
    guard let el = focusedElement() else { return reply(id, true, ["visible": false, "reason": "no_focus"]) }
    let role = axString(el, kAXRoleAttribute as String) ?? ""
    guard !isSecure(el), ["AXTextField", "AXTextArea", "AXComboBox", "AXWebArea"].contains(role) else {
        return reply(id, true, ["visible": false, "reason": "role:\(role)"])
    }
    guard let value = axString(el, kAXValueAttribute as String), value.utf16.count <= 20000 else {
        return reply(id, true, ["visible": false, "reason": "no_value:\(role)"])
    }
    var rangeRef: CFTypeRef?
    var cf = CFRange(location: 0, length: 0)
    guard AXUIElementCopyAttributeValue(el, kAXSelectedTextRangeAttribute as CFString, &rangeRef) == .success,
          let rr = rangeRef, AXValueGetValue(rr as! AXValue, .cfRange, &cf) else { return reply(id, true, ["visible": false, "reason": "no_range:\(role)"]) }
    var bounds: [Any] = []
    var leaves: [(el: AXUIElement, start: Int, len: Int)]? = nil
    for r in (msg["ranges"] as? [[String: Any]]) ?? [] {
        guard let loc = r["loc"] as? Int, let len = r["len"] as? Int else { bounds.append(NSNull()); continue }
        if let rect = rangeRect(el, value, &leaves, loc, len) { bounds.append(["x": rect.origin.x, "y": rect.origin.y, "w": rect.size.width, "h": rect.size.height]) }
        else { bounds.append(NSNull()) }
    }
    // Only bounds requests place a popup; plain polls skip the frame lookups.
    func json(_ r: CGRect?) -> Any { r.map { ["x": $0.origin.x, "y": $0.origin.y, "w": $0.size.width, "h": $0.size.height] } ?? NSNull() }
    let placing = !bounds.isEmpty
    reply(id, true, ["visible": true, "text": value, "caret": cf.location, "selLen": cf.length, "pid": Int(app.processIdentifier),
                     "bundleId": bundle, "appName": app.localizedName ?? "", "bounds": bounds,
                     "field": placing ? json(frame(el)) : NSNull(), "window": placing ? json(focusedWindowFrame(app.processIdentifier)) : NSNull()])
}

/// Screen frame of an element.
func frame(_ el: AXUIElement) -> CGRect? {
    var pv: CFTypeRef?, sv: CFTypeRef?
    var pt = CGPoint.zero, sz = CGSize.zero
    guard AXUIElementCopyAttributeValue(el, kAXPositionAttribute as CFString, &pv) == .success,
          AXUIElementCopyAttributeValue(el, kAXSizeAttribute as CFString, &sv) == .success,
          AXValueGetValue(pv as! AXValue, .cgPoint, &pt), AXValueGetValue(sv as! AXValue, .cgSize, &sz) else { return nil }
    return CGRect(origin: pt, size: sz)
}

func focusedWindowFrame(_ pid: pid_t) -> CGRect? {
    var wv: CFTypeRef?
    guard AXUIElementCopyAttributeValue(AXUIElementCreateApplication(pid), kAXFocusedWindowAttribute as CFString, &wv) == .success,
          let w = wv, CFGetTypeID(w) == AXUIElementGetTypeID() else { return nil }
    return frame(w as! AXUIElement)
}

/// Brings the app forward, so a fix picked from the menu-bar list can be written into it.
func handleActivate(_ id: Any?, _ msg: [String: Any]) {
    guard let pid = msg["pid"] as? Int, let app = NSRunningApplication(processIdentifier: pid_t(pid)) else {
        return reply(id, false, ["error": "no_app"])
    }
    let ok = DispatchQueue.main.sync { app.activate(options: []) }
    reply(id, ok, [:])
}

/// Leaves `text` on the clipboard for the user to paste: unlike clipboardPaste, no ⌘V and no restore.
func handleCopy(_ id: Any?, _ msg: [String: Any]) {
    guard let text = msg["text"] as? String else { return reply(id, false, ["error": "missing_text"]) }
    let pb = NSPasteboard.general
    pb.clearContents()
    reply(id, pb.setString(text, forType: .string), [:])
}

/// Replace one range of the focused field, only if it still holds `expect` (the user may have kept typing).
func handleReplaceRange(_ id: Any?, _ msg: [String: Any]) {
    guard axTrusted() else { return reply(id, false, ["error": "accessibility_not_trusted"]) }
    guard let loc = msg["loc"] as? Int, let len = msg["len"] as? Int, let text = msg["text"] as? String, let expect = msg["expect"] as? String else {
        return reply(id, false, ["error": "bad_args"])
    }
    guard inFront(msg) else { return reply(id, false, ["error": "focus_changed"]) }
    guard let el = focusedElement(pid: target(msg)), !isSecure(el), let value = axString(el, kAXValueAttribute as String) else {
        return reply(id, false, ["error": "no_field"])
    }
    let u = Array(value.utf16)
    guard loc >= 0, loc + len <= u.count, String(utf16CodeUnits: Array(u[loc..<(loc + len)]), count: len) == expect else {
        return reply(id, false, ["error": "stale"])
    }
    let oldCaret = selectedRange(el) ?? CFRange(location: loc + len, length: 0)
    // An app that is slow to answer can use up the time on the way here.
    guard !expired(msg) else { return reply(id, false, ["error": "expired"]) }
    /// Undoes the selection: the next key typed would replace the whole sentence.
    func giveUp(_ error: String) {
        if let c = cfRangeValue(oldCaret.location, oldCaret.length) { AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute as CFString, c) }
        reply(id, false, ["error": error])
    }
    guard let sel = cfRangeValue(loc, len),
          AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute as CFString, sel) == .success else {
        return reply(id, false, ["error": "range_unsupported"])
    }
    guard !expired(msg) else { return giveUp("expired") }
    var method = "ax"
    var applied = AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute as CFString, text as CFTypeRef) == .success
    // Chromium contenteditables (Electron apps, web pages) report success but ignore the write.
    if applied { sleepMs(60); applied = rangeHolds(el, loc, text) }
    if !applied {
        guard selectedRange(el).map({ $0.location == loc && $0.length == len }) ?? false else {
            return reply(id, false, ["error": "range_unsupported"])
        }
        if let problem = clipboardPaste(text, msg) { return giveUp(problem) }
        guard rangeHolds(el, loc, text) else { return reply(id, false, ["error": "write_ignored"]) }
        method = "clipboard"
    }
    let delta = text.utf16.count - len
    let newCaret = oldCaret.location >= loc + len ? oldCaret.location + delta : loc + text.utf16.count
    if let c = cfRangeValue(max(0, newCaret), 0) { AXUIElementSetAttributeValue(el, kAXSelectedTextRangeAttribute as CFString, c) }
    reply(id, true, ["method": method])
}

func selectedRange(_ el: AXUIElement) -> CFRange? {
    var rr: CFTypeRef?
    var r = CFRange(location: 0, length: 0)
    guard AXUIElementCopyAttributeValue(el, kAXSelectedTextRangeAttribute as CFString, &rr) == .success, let v = rr,
          AXValueGetValue(v as! AXValue, .cfRange, &r) else { return nil }
    return r
}

/** Whether the field's value now has `text` at `loc`. */
func rangeHolds(_ el: AXUIElement, _ loc: Int, _ text: String) -> Bool {
    guard let value = axString(el, kAXValueAttribute as String) else { return false }
    let u = Array(value.utf16), t = Array(text.utf16)
    return loc + t.count <= u.count && Array(u[loc..<(loc + t.count)]) == t
}

func handleWrite(_ id: Any?, _ msg: [String: Any]) {
    guard axTrusted() else { return reply(id, false, ["error": "accessibility_not_trusted"]) }
    guard let text = msg["text"] as? String else { return reply(id, false, ["error": "missing_text"]) }
    guard inFront(msg) else { return reply(id, false, ["error": "focus_changed"]) }
    let method = (msg["method"] as? String) ?? "ax"
    if method == "ax", let el = focusedElement(pid: target(msg)), !isSecure(el) {
        var settable: DarwinBoolean = false
        if AXUIElementIsAttributeSettable(el, kAXSelectedTextAttribute as CFString, &settable) == .success, settable.boolValue {
            guard !expired(msg) else { return reply(id, false, ["error": "expired"]) }
            let r = AXUIElementSetAttributeValue(el, kAXSelectedTextAttribute as CFString, text as CFTypeRef)
            if r == .success {
                // Some apps report success but ignore the write; verify selection changed.
                sleepMs(60)
                let now = axString(el, kAXSelectedTextAttribute as String)
                if now == text || now == nil || now == "" {
                    return reply(id, true, ["method": "ax"])
                }
            }
        }
    }
    if let el = focusedElement(pid: target(msg)), isSecure(el) { return reply(id, false, ["error": "secure_field"]) }
    if let problem = clipboardPaste(text, msg) { return reply(id, false, ["error": problem]) }
    reply(id, true, ["method": "clipboard"])
}

// MARK: - Keychain

func keychainQuery(_ msg: [String: Any]) -> [String: Any]? {
    guard let service = msg["service"] as? String, let account = msg["account"] as? String else { return nil }
    return [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: account]
}

func handleKeychain(_ id: Any?, _ cmd: String, _ msg: [String: Any]) {
    guard var q = keychainQuery(msg) else { return reply(id, false, ["error": "bad_args"]) }
    switch cmd {
    case "keychain_get":
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var res: CFTypeRef?
        let s = SecItemCopyMatching(q as CFDictionary, &res)
        if s == errSecSuccess, let d = res as? Data, let str = String(data: d, encoding: .utf8) {
            reply(id, true, ["value": str])
        } else if s == errSecItemNotFound {
            reply(id, true, ["value": NSNull()])
        } else { reply(id, false, ["error": "keychain_status_\(s)"]) }
    case "keychain_set":
        guard let v = msg["value"] as? String else { return reply(id, false, ["error": "missing_value"]) }
        SecItemDelete(q as CFDictionary)
        q[kSecValueData as String] = v.data(using: .utf8)!
        let s = SecItemAdd(q as CFDictionary, nil)
        s == errSecSuccess ? reply(id, true) : reply(id, false, ["error": "keychain_status_\(s)"])
    default:
        let s = SecItemDelete(q as CFDictionary)
        (s == errSecSuccess || s == errSecItemNotFound) ? reply(id, true) : reply(id, false, ["error": "keychain_status_\(s)"])
    }
}

// MARK: - Hotkey

var hotKeyRefs: [UInt32: EventHotKeyRef] = [:]
var handlerInstalled = false

let keyCodes: [String: Int] = [
    "A": kVK_ANSI_A, "B": kVK_ANSI_B, "C": kVK_ANSI_C, "D": kVK_ANSI_D, "E": kVK_ANSI_E, "F": kVK_ANSI_F,
    "G": kVK_ANSI_G, "H": kVK_ANSI_H, "I": kVK_ANSI_I, "J": kVK_ANSI_J, "K": kVK_ANSI_K, "L": kVK_ANSI_L,
    "M": kVK_ANSI_M, "N": kVK_ANSI_N, "O": kVK_ANSI_O, "P": kVK_ANSI_P, "Q": kVK_ANSI_Q, "R": kVK_ANSI_R,
    "S": kVK_ANSI_S, "T": kVK_ANSI_T, "U": kVK_ANSI_U, "V": kVK_ANSI_V, "W": kVK_ANSI_W, "X": kVK_ANSI_X,
    "Y": kVK_ANSI_Y, "Z": kVK_ANSI_Z,
]

func setHotkey(key: String, mods: [String], slot: UInt32 = 1) -> String? {
    guard let code = keyCodes[key.uppercased()] else { return "unknown_key" }
    var m: UInt32 = 0
    for x in mods {
        switch x.lowercased() {
        case "cmd": m |= UInt32(cmdKey)
        case "alt", "option": m |= UInt32(optionKey)
        case "ctrl", "control": m |= UInt32(controlKey)
        case "shift": m |= UInt32(shiftKey)
        default: return "unknown_modifier"
        }
    }
    if m == 0 { return "modifier_required" }
    if !handlerInstalled {
        var spec = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
        InstallEventHandler(GetApplicationEventTarget(), { _, event, _ in
            var hk = EventHotKeyID()
            GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID), nil, MemoryLayout<EventHotKeyID>.size, nil, &hk)
            emit(["event": "hotkey", "slot": hk.id])
            return noErr
        }, 1, &spec, nil, nil)
        handlerInstalled = true
    }
    if let r = hotKeyRefs[slot] { UnregisterEventHotKey(r); hotKeyRefs[slot] = nil }
    let hkID = EventHotKeyID(signature: OSType(0x50524659), id: slot)
    var ref: EventHotKeyRef?
    let s = RegisterEventHotKey(UInt32(code), m, hkID, GetApplicationEventTarget(), 0, &ref)
    if s == noErr { hotKeyRefs[slot] = ref }
    return s == noErr ? nil : "register_failed_\(s)"
}

// MARK: - App info

func pngData(_ image: NSImage, side: Int) -> Data? {
    guard let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: side, pixelsHigh: side, bitsPerSample: 8, samplesPerPixel: 4,
                                     hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0) else { return nil }
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    image.draw(in: NSRect(x: 0, y: 0, width: side, height: side))
    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])
}

/// Display name and a 44px PNG icon (base64) per bundle id; ids with no installed app come back bare.
func handleAppInfo(_ id: Any?, _ msg: [String: Any]) {
    let ids = (msg["ids"] as? [String]) ?? []
    let apps: [[String: Any]] = DispatchQueue.main.sync {
        ids.map { bid in
            var o: [String: Any] = ["id": bid]
            guard let url = NSWorkspace.shared.urlForApplication(withBundleIdentifier: bid) else { return o }
            let info = Bundle(url: url)?.localizedInfoDictionary ?? Bundle(url: url)?.infoDictionary ?? [:]
            o["name"] = (info["CFBundleDisplayName"] as? String) ?? (info["CFBundleName"] as? String) ?? url.deletingPathExtension().lastPathComponent
            if let png = pngData(NSWorkspace.shared.icon(forFile: url.path), side: 44) { o["icon"] = png.base64EncodedString() }
            return o
        }
    }
    reply(id, true, ["apps": apps])
}

// MARK: - Dispatch

func dispatch(_ msg: [String: Any]) {
    let id = msg["id"]
    if expired(msg) { return reply(id, false, ["error": "expired"]) }
    switch msg["cmd"] as? String ?? "" {
    case "status":
        reply(id, true, ["trusted": axTrusted(), "version": 1])
    case "prompt_ax":
        reply(id, true, ["trusted": axTrusted(prompt: true)])
    case "set_hotkey":
        let err = DispatchQueue.main.sync {
            setHotkey(key: (msg["key"] as? String) ?? "", mods: (msg["mods"] as? [String]) ?? [], slot: UInt32((msg["slot"] as? Int) ?? 1))
        }
        err == nil ? reply(id, true) : reply(id, false, ["error": err!])
    case "read": handleRead(id, msg)
    case "write": handleWrite(id, msg)
    case "caret": handleCaret(id, msg)
    case "snapshot": handleSnapshot(id, msg)
    case "replace_range": handleReplaceRange(id, msg)
    case "app_info": handleAppInfo(id, msg)
    case "activate": handleActivate(id, msg)
    case "copy": handleCopy(id, msg)
    case let c where c.hasPrefix("keychain_"): handleKeychain(id, c, msg)
    default: reply(id, false, ["error": "unknown_command"])
    }
}

setvbuf(stdout, nil, _IOLBF, 0)
let app = NSApplication.shared
app.setActivationPolicy(.prohibited)
watchTrust()

let worker = DispatchQueue(label: "helper.worker")
Thread.detachNewThread {
    while let line = readLine() {
        guard let data = line.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { continue }
        // Serial: read/write must not interleave.
        worker.sync { dispatch(obj) }
    }
    exit(0) // stdin closed: parent gone
}

app.run()
