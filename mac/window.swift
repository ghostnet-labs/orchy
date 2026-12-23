// orchy's own window: its page, as an app with a place in the Dock. A copy of
// the app that has the window is an ordinary app and ends when it is closed;
// the menu bar item is another copy, which orchyd restarts with itself.
//
// On a Mac that follows another, approving takes Touch ID. macOS lets browsers
// alone use passkeys, so there the page has the app sign instead (touchid.swift).
import AppKit
import WebKit

var window: Window? // set in the copy that has it
let asked = Notification.Name((Bundle.main.bundleIdentifier ?? "orchy") + ".show")

/// Shows orchy at a page, or as it was left, in whichever copy has the window.
func show(_ url: URL?, behind: Bool = false) {
    if let window {
        window.show(url)
    } else if let other = NSRunningApplication.runningApplications(withBundleIdentifier: Bundle.main.bundleIdentifier ?? "").first(where: { $0 != .current && $0.activationPolicy == .regular }) {
        DistributedNotificationCenter.default().postNotificationName(asked, object: url?.absoluteString ?? "", userInfo: nil, deliverImmediately: true)
        NSApp.yieldActivation(to: other)
        other.activate()
    } else if let bar {
        let new = NSWorkspace.OpenConfiguration()
        new.createsNewApplicationInstance = true
        new.arguments = ["--window", (url ?? bar.base).absoluteString]
        NSWorkspace.shared.openApplication(at: Bundle.main.bundleURL, configuration: new)
    } else {
        window = Window(url ?? front, behind: behind)
    }
}

/// When the app on the disk was built, which is another than this one's after an update.
private func built() -> Date? {
    (try? FileManager.default.attributesOfItem(atPath: Bundle.main.executablePath ?? ""))?[.modificationDate] as? Date
}

final class Window: NSObject, NSWindowDelegate, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandlerWithReply {
    private let frame = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 1440, height: 900), styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
    private let web = WKWebView()
    private var page: URL
    private var up = false // orchy's page is on screen
    private let born = built()
    private var tint: NSKeyValueObservation?
    private var needs = 0 // the count on the Dock icon
    private var pressed: NSEvent? // the last click, which may turn out to drag the window

    /// `behind` for one that takes the place of a window the person isn't in.
    init(_ page: URL, behind: Bool = false) {
        self.page = page
        super.init()
        NSApp.setActivationPolicy(.regular)
        NSApp.mainMenu = menus()
        (web.navigationDelegate, web.uiDelegate, frame.delegate) = (self, self, self)
        web.configuration.userContentController.addScriptMessageHandler(self, contentWorld: .page, name: "orchy")
        // The page leaves to the menu what is in it, and its top row to the window's
        // buttons. Where that row has nothing to click it is the title bar.
        web.configuration.userContentController.addUserScript(WKUserScript(source: """
            Object.assign(document.documentElement.dataset, { menus: '', bar: '' })
            addEventListener('mousedown', (e) => {
              if (e.button || e.clientY > 40 || !('bar' in document.documentElement.dataset) || e.target.closest('button, a, input, select, textarea, [role=tab], [role=dialog]')) return
              e.preventDefault()
              webkit.messageHandlers.orchy.postMessage({ do: e.detail === 2 ? 'zoom' : 'drag' })
            })
            """, injectionTime: .atDocumentStart, forMainFrameOnly: true))
        NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] in self?.pressed = $0; return $0 }
        web.setValue(false, forKey: "drawsBackground") // no white flash before the page
        web.configuration.preferences.inactiveSchedulingPolicy = .throttle // behind other windows it would be stopped, and miss updates
        (frame.backgroundColor, frame.appearance) = (NSColor(srgbRed: 0.04, green: 0.043, blue: 0.051, alpha: 1), NSAppearance(named: .darkAqua))
        // The title bar takes the colour of the page, whatever its theme.
        tint = web.observe(\.themeColor) { [weak self] _, _ in self?.colour() }
        (frame.title, frame.titleVisibility, frame.titlebarAppearsTransparent) = ("orchy", .hidden, true)
        // An empty toolbar has the buttons sit lower, in the middle of the page's row.
        (frame.toolbar, frame.toolbarStyle, frame.titlebarSeparatorStyle) = (NSToolbar(), .unifiedCompact, .none)
        (frame.contentView, frame.contentMinSize) = (web, NSSize(width: 390, height: 560))
        frame.isReleasedWhenClosed = false
        frame.center()
        frame.setFrameAutosaveName("orchy")
        DistributedNotificationCenter.default().addObserver(forName: asked, object: nil, queue: .main) { [weak self] in
            self?.show(($0.object as? String).flatMap { $0.isEmpty ? nil : ownPage($0) })
        }
        load()
        count()
        Timer.scheduledTimer(withTimeInterval: 5, repeats: true) { [weak self] _ in self?.count() }
        if behind { frame.orderBack(nil) } else { show(nil) }
    }

    func show(_ url: URL?) {
        if let url {
            page = url
            // The page changes room by itself, which keeps what is half written.
            if up, let room = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "room" })?.value {
                web.callAsyncJavaScript("dispatchEvent(new CustomEvent('orchy-room', { detail: room }))", arguments: ["room": room], in: nil, in: .page)
            } else if !up { load() }
        }
        if frame.isMiniaturized { frame.deminiaturize(nil) }
        frame.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    private func colour() {
        guard up, let colour = web.themeColor?.usingColorSpace(.sRGB) else { return }
        (frame.backgroundColor, frame.appearance) = (colour, NSAppearance(named: colour.brightnessComponent > 0.5 ? .aqua : .darkAqua))
    }

    /// How many decisions wait on you, on the Dock icon.
    private func count() {
        waiting(home) { [weak self] rooms in
            guard let self, let rooms else { return }
            let needs = rooms.reduce(0) { $0 + $1.waiting.count }
            guard needs != self.needs else { return }
            self.needs = needs
            NSApp.dockTile.contentView = needs > 0 ? NSImageView(image: counted(needs)) : nil
            NSApp.dockTile.display()
        }
    }

    private func load() {
        page = ownPage(page.absoluteString) // the rooms may be on another Mac by now
        web.load(URLRequest(url: page, cachePolicy: .reloadRevalidatingCacheData))
    }
    @objc private func reload() { if up { web.reload() } else { load() } }
    @objc private func settings() {
        show(nil)
        web.evaluateJavaScript("dispatchEvent(new Event('orchy-settings'))")
    }
    @objc private func browser() { NSWorkspace.shared.open(up ? web.url ?? page : page) }

    func windowWillClose(_: Notification) { NSApp.terminate(nil) }

    // A full screen has no buttons to make room for.
    func windowWillEnterFullScreen(_: Notification) { frame.toolbar = nil; bar(false) }
    func windowWillExitFullScreen(_: Notification) { bar(true) }
    func windowDidExitFullScreen(_: Notification) { frame.toolbar = NSToolbar() }
    private func bar(_ on: Bool) { web.evaluateJavaScript("document.documentElement.toggleAttribute('data-bar', \(on))") }

    // ---- The page ----

    /// orchy's own pages stay here; a link to anywhere else goes to the browser.
    func webView(_: WKWebView, decidePolicyFor action: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = action.request.url else { return decisionHandler(.cancel) }
        func same(_ x: URL) -> Bool { url.scheme == x.scheme && url.host == x.host && url.port == x.port }
        if action.targetFrame != nil {
            if url.scheme == "about" || same(page) { return decisionHandler(.allow) }
            // This Mac has just begun to follow another, or to run the rooms itself.
            if action.targetFrame?.isMainFrame == true, action.navigationType != .linkActivated, same(home) {
                page = url
                return decisionHandler(.allow)
            }
        }
        if action.navigationType == .linkActivated && ["https", "http", "x-apple.systempreferences"].contains(url.scheme) { NSWorkspace.shared.open(url) }
        decisionHandler(.cancel)
    }

    /// Tailscale answers for orchyd while that is down.
    func webView(_: WKWebView, decidePolicyFor response: WKNavigationResponse, decisionHandler: @escaping (WKNavigationResponsePolicy) -> Void) {
        guard response.isForMainFrame, let status = (response.response as? HTTPURLResponse)?.statusCode, status >= 500 else { return decisionHandler(.allow) }
        decisionHandler(.cancel)
        wait()
    }

    func webView(_: WKWebView, didFinish _: WKNavigation!) {
        up = web.url?.host == page.host
        colour()
        if frame.styleMask.contains(.fullScreen) { bar(false) }
        if up, built() != born { return again() }
        guard up, home.scheme == "https" else { return } // the Mac with the rooms asks in its setup
        center.getNotificationSettings { if $0.authorizationStatus == .notDetermined { center.requestAuthorization(options: [.alert, .sound]) { _, _ in } } }
    }

    /// The app was updated under this window, whose page has just been loaded anew:
    /// the new app takes its place once it is gone, on the same page of orchy, and
    /// no further forward.
    private func again() {
        guard !frame.isMiniaturized else { return }
        let front = frame.isKeyWindow
        web.evaluateJavaScript("JSON.parse(sessionStorage.getItem('orchy-fresh') ?? 'null')?.view ?? document.documentElement.dataset.view ?? ''") { view, _ in
            var url = self.web.url ?? self.page
            if let view = view as? String, !view.isEmpty { url.append(queryItems: [URLQueryItem(name: "view", value: view)]) }
            let new = Process()
            new.executableURL = URL(fileURLWithPath: "/bin/sh")
            new.arguments = ["-c", "while kill -0 $0 2>/dev/null; do sleep 0.1; done; exec open -n \"$@\"", String(getpid())]
                + (front ? [] : ["-g"]) + [Bundle.main.bundlePath, "--args", "--window", url.absoluteString] + (front ? [] : ["--behind"])
            if (try? new.run()) != nil { NSApp.terminate(nil) }
        }
    }

    func webView(_: WKWebView, didFailProvisionalNavigation _: WKNavigation!, withError problem: Error) {
        guard (problem as NSError).domain == NSURLErrorDomain, (problem as NSError).code != NSURLErrorCancelled else { return }
        wait()
    }

    private func wait() {
        up = false
        let (what, why) = page.scheme == "https" ? ("The Mac with your rooms can't be reached", "This opens as soon as it can. Is that Mac awake, and Tailscale on?")
            : ("orchy isn't answering", "This opens as soon as it does. It can take a moment after an update.")
        web.loadHTMLString("""
            <body style="margin:0;height:100vh;display:grid;place-content:center;text-align:center;background:#0A0B0D;color:#E6E8EB;font:15px -apple-system">
            <p style="margin:0 0 6px;font-weight:600">\(what)</p><p style="margin:0;color:#9BA1A8">\(why)</p>
            """, baseURL: nil)
        DispatchQueue.main.asyncAfter(deadline: .now() + 2) { if !self.up { self.load() } }
    }

    func webViewWebContentProcessDidTerminate(_: WKWebView) { up = false; load() }

    /// The page asks for files to attach.
    func webView(_: WKWebView, runOpenPanelWith wants: WKOpenPanelParameters, initiatedByFrame _: WKFrameInfo, completionHandler done: @escaping ([URL]?) -> Void) {
        let panel = NSOpenPanel()
        (panel.allowsMultipleSelection, panel.canChooseDirectories) = (wants.allowsMultipleSelection, false)
        panel.prompt = "Attach"
        panel.beginSheetModal(for: frame) { done($0 == .OK ? panel.urls : nil) }
    }

    // ---- Approving ----

    /// What the page asks of the app: whether this Mac is linked, to link it, or
    /// to approve a card. Only orchy's own page may, and the prompt's words come
    /// from the other Mac, not from the page.
    func userContentController(_: WKUserContentController, didReceive message: WKScriptMessage) async -> (Any?, String?) {
        let from = message.frameInfo.securityOrigin
        switch (message.body as? [String: Any])?["do"] as? String {
        case "drag":
            if let pressed, NSEvent.pressedMouseButtons & 1 == 1 { frame.performDrag(with: pressed) }
            return (nil, nil)
        case "zoom": // or what the person has macOS do instead
            switch UserDefaults.standard.string(forKey: "AppleActionOnDoubleClick") {
            case "None": break
            case "Minimize": frame.performMiniaturize(nil)
            default: frame.performZoom(nil)
            }
            return (nil, nil)
        default: break
        }
        guard message.frameInfo.isMainFrame, from.protocol == home.scheme, from.host == home.host, let x = message.body as? [String: Any] else { return (nil, "that isn't orchy's page") }
        do {
            switch x["do"] as? String {
            case "linked": break
            case "link": try await link(code: x["code"] as? String ?? "")
            case "approve": try await approve(room: x["room"] as? String ?? "", card: x["card"] as? String ?? "", option: x["option"] as? Int)
            default: return (nil, "the app can't do that")
            }
            return (["linked": linked, "problem": ""], nil)
        } catch { return (["linked": linked, "problem": (error as? Problem)?.text ?? error.localizedDescription], nil) }
    }

    // ---- The menus, for the keys everyone expects ----

    private func menus() -> NSMenu {
        let bar = NSMenu()
        func add(_ title: String, _ items: [(String, Selector, String, NSEvent.ModifierFlags)?]) {
            let menu = NSMenu(title: title)
            for x in items {
                guard let x else { menu.addItem(.separator()); continue }
                let item = NSMenuItem(title: x.0, action: x.1, keyEquivalent: x.2)
                item.keyEquivalentModifierMask = x.3
                if [#selector(reload), #selector(browser), #selector(settings)].contains(x.1) { item.target = self }
                menu.addItem(item)
            }
            let holder = NSMenuItem()
            holder.submenu = menu
            bar.addItem(holder)
            if title == "Window" { NSApp.windowsMenu = menu }
        }
        add("orchy", [("Settings…", #selector(settings), ",", .command), nil,
                      ("Hide orchy", #selector(NSApplication.hide(_:)), "h", .command), ("Hide Others", #selector(NSApplication.hideOtherApplications(_:)), "h", [.command, .option]), nil,
                      ("Quit orchy", #selector(NSApplication.terminate(_:)), "q", .command)])
        add("Edit", [("Undo", Selector(("undo:")), "z", .command), ("Redo", Selector(("redo:")), "z", [.command, .shift]), nil,
                     ("Cut", #selector(NSText.cut(_:)), "x", .command), ("Copy", #selector(NSText.copy(_:)), "c", .command),
                     ("Paste", #selector(NSText.paste(_:)), "v", .command), ("Select All", #selector(NSText.selectAll(_:)), "a", .command)])
        add("View", [("Reload", #selector(reload), "r", .command), ("Open in Browser", #selector(browser), "", []), ("Enter Full Screen", #selector(NSWindow.toggleFullScreen(_:)), "f", [.command, .control])])
        add("Window", [("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m", .command), ("Zoom", #selector(NSWindow.performZoom(_:)), "", []), ("Close", #selector(NSWindow.performClose(_:)), "w", .command)])
        return bar
    }
}

/// The app's icon with a count on it. macOS draws its own only for an app that
/// may show badges, which those who allowed notifications before weren't asked.
private func counted(_ n: Int) -> NSImage {
    NSImage(size: NSSize(width: 128, height: 128), flipped: false) { all in
        NSApp.applicationIconImage.draw(in: all)
        let text = NSAttributedString(string: "\(n)", attributes: [.font: NSFont.systemFont(ofSize: 28, weight: .medium), .foregroundColor: NSColor.white])
        let size = text.size(), wide = max(44, size.width + 24)
        let spot = NSRect(x: all.maxX - wide, y: all.maxY - 44, width: wide, height: 44)
        NSColor.systemRed.setFill()
        NSBezierPath(roundedRect: spot, xRadius: 22, yRadius: 22).fill()
        text.draw(at: NSPoint(x: spot.midX - size.width / 2, y: spot.midY - size.height / 2))
        return true
    }
}
