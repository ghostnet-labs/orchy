// orchy's Mac app: it puts orchyd's notifications on screen, and opens the
// page a clicked one is about. orchyd runs it for each one and it ends at
// once; macOS starts it again for a click. It is also the menu bar item, while
// the person has that on (menu.swift), and asks for Touch ID when orchy-tui
// approves (touchid.swift). Opened by hand, it is orchy's window (window.swift).
import AppKit
import UserNotifications

/// The orchyd this is for: this Mac's, or the one on another Mac it follows.
/// Read each time, since a window can be open while that changes.
var home: URL {
    let file = FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Application Support/orchy/home")
    if let text = try? String(contentsOf: file, encoding: .utf8).trimmingCharacters(in: .whitespacesAndNewlines),
       let url = URL(string: text + "/"), url.scheme == "https", url.host != nil { return url }
    return URL(string: "http://127.0.0.1:7477/")!
}
/// The page itself; app=1 says this Mac has the app, so it needn't be offered.
var front: URL { home.scheme == "https" ? home.appending(queryItems: [URLQueryItem(name: "app", value: "1")]) : home }
var bar: Bar? // set while this is the menu bar item, which stays
var clicked = Date.distantPast // when a notification last was
let center = UNUserNotificationCenter.current()

func end(_ problem: String? = nil) -> Never {
    if let problem { FileHandle.standardError.write(Data((problem + "\n").utf8)) }
    exit(problem == nil ? 0 : 1)
}

/// Only orchyd's own pages, whatever a notification says.
func ownPage(_ text: String?) -> URL {
    guard let text, let url = URL(string: text), let host = url.host else { return front }
    let home = home
    let ours = home.scheme == "https" ? url.scheme == "https" && host == home.host : url.scheme == "http" && ["127.0.0.1", "localhost"].contains(host)
    return ours ? url : front
}

final class App: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    func applicationWillFinishLaunching(_: Notification) { center.delegate = self }

    func applicationDidFinishLaunching(_: Notification) {
        let args = Array(CommandLine.arguments.dropFirst())
        switch (args.first, args.count) {
        case ("--ask", 1):
            center.requestAuthorization(options: [.alert, .sound]) { ok, problem in end(ok ? nil : "notifications are off for orchy" + (problem.map { " (\($0.localizedDescription))" } ?? "")) }
        case ("--post", 6):
            post(id: args[1], room: args[2], title: args[3], body: args[4], link: args[5])
        case ("--menu", 2):
            bar = Bar(ownPage(args[1]))
            return
        case ("--window", _):
            show(args.count > 1 ? ownPage(args[1]) : nil)
            if window != nil { return }
        case ("--link", 2):
            carryOut { try await link(code: args[1]) }
        case ("--approve", 3), ("--approve", 4):
            carryOut { try await approve(room: args[1], card: args[2], option: args.count == 4 ? Int(args[3]) : nil) }
        case ("--remove", 2):
            center.removeDeliveredNotifications(withIdentifiers: [args[1]])
            // Removing has no reply; asking for what is left waits until it is done.
            center.getDeliveredNotifications { _ in end() }
        case (nil, _):
            // Opened by hand, or started by a click, which arrives in a moment and
            // takes the window to its page.
            show(nil)
            if window != nil { return }
        default:
            end("this is run by orchyd")
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + (args.first == "--approve" ? 110 : 60)) { end(args.isEmpty || args.first == "--window" ? nil : "macOS didn't answer") }
    }

    /// Opened by hand while it is the menu bar item: macOS asks the one that runs
    /// instead of starting another. A clicked notification can ask as well, and
    /// opens its own page.
    func applicationShouldHandleReopen(_: NSApplication, hasVisibleWindows _: Bool) -> Bool {
        if bar != nil {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) { if clicked.timeIntervalSinceNow < -2 { self.open(nil) } }
        }
        return window != nil // which comes back from the Dock
    }

    func post(id: String, room: String, title: String, body: String, link: String) {
        center.getNotificationSettings { settings in
            guard settings.authorizationStatus == .authorized else { end("notifications are off for orchy") }
            let content = UNMutableNotificationContent()
            (content.title, content.body, content.sound) = (title, body, .default)
            content.threadIdentifier = room
            content.userInfo = ["link": link]
            center.add(UNNotificationRequest(identifier: id, content: content, trigger: nil)) { end($0.map { "\($0)" }) }
        }
    }

    func open(_ url: URL?) {
        show(url)
        if bar == nil && window == nil { DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { end() } }
    }

    func userNotificationCenter(_: UNUserNotificationCenter, didReceive response: UNNotificationResponse, withCompletionHandler done: @escaping () -> Void) {
        done()
        clicked = Date()
        if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
            let page = ownPage(response.notification.request.content.userInfo["link"] as? String)
            // macOS brings the copy it told to the front just after this. The menu
            // bar's waits for that, or the window would come up without the keys.
            DispatchQueue.main.asyncAfter(deadline: .now() + (bar == nil ? 0 : 0.3)) { self.open(page) }
        } else if bar == nil && window == nil {
            end()
        }
    }

    func userNotificationCenter(_: UNUserNotificationCenter, willPresent _: UNNotification, withCompletionHandler show: @escaping (UNNotificationPresentationOptions) -> Void) {
        show([.banner, .list, .sound])
    }
}

let app = App()
NSApplication.shared.delegate = app
// Not .prohibited: macOS refuses notifications from such an app without asking,
// and then remembers that for its bundle identifier.
NSApplication.shared.setActivationPolicy(.accessory)
NSApplication.shared.run()
