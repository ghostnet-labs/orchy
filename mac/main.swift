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

/// Gives orchyd one of the person's commands. Returns what went wrong, or nil.
func tell(_ command: [String: Any], room: String = "") async -> String? {
    var at = URLComponents(url: home, resolvingAgainstBaseURL: false)!
    (at.scheme, at.path, at.queryItems) = (home.scheme == "https" ? "wss" : "ws", "/ws", [URLQueryItem(name: "json", value: "1")])
    let ws = URLSession.shared.webSocketTask(with: at.url!)
    ws.resume()
    defer { ws.cancel(with: .normalClosure, reason: nil) }
    do {
        let frame = try JSONSerialization.data(withJSONObject: ["requestId": "app", "command": command.merging(["roomId": room]) { a, _ in a }])
        try await ws.send(.string(String(decoding: frame, as: UTF8.self)))
        guard case let .string(said) = try await ws.receive(), let all = try JSONSerialization.jsonObject(with: Data(said.utf8)) as? [String: Any], let result = all["result"] as? [String: Any] else { return "It gave no answer." }
        return result["ok"] as? Bool == true ? nil : result["message"] as? String ?? "It said no."
    } catch { return "It can't be reached." }
}

final class App: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    func applicationWillFinishLaunching(_: Notification) {
        center.delegate = self
        // What can be answered without seeing what is approved. Why opens the room,
        // where the answer comes.
        center.setNotificationCategories([UNNotificationCategory(identifier: "card", actions: [
            UNNotificationAction(identifier: "hold", title: "Hold"),
            UNNotificationAction(identifier: "why", title: "Why?", options: .foreground),
        ], intentIdentifiers: [])])
    }

    func applicationDidFinishLaunching(_ start: Notification) {
        let args = Array(CommandLine.arguments.dropFirst())
        switch (args.first, args.count) {
        case ("--ask", 1):
            center.requestAuthorization(options: [.alert, .sound]) { ok, problem in end(ok ? nil : "notifications are off for orchy" + (problem.map { " (\($0.localizedDescription))" } ?? "")) }
        case ("--post", 6), ("--post", 7):
            post(id: args[1], room: args[2], title: args[3], body: args[4], link: args[5], card: args.count == 7)
        case ("--menu", 2):
            bar = Bar(ownPage(args[1]))
            return
        case ("--window", _):
            show(args.count > 1 ? ownPage(args[1]) : nil, behind: args.last == "--behind")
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
            // A button of a notification needs none.
            if (start.userInfo?[NSApplication.launchUserNotificationUserInfoKey] as? UNNotificationResponse)?.actionIdentifier == "hold" { break }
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

    func post(id: String, room: String, title: String, body: String, link: String, card: Bool = false) {
        center.getNotificationSettings { settings in
            guard settings.authorizationStatus == .authorized else { end("notifications are off for orchy") }
            let content = UNMutableNotificationContent()
            (content.title, content.body, content.sound) = (title, body, .default)
            content.threadIdentifier = room
            content.userInfo = ["link": link]
            if card { content.categoryIdentifier = "card" }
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
        let action = response.actionIdentifier, about = response.notification.request
        if ["hold", "why"].contains(action) {
            let answer = ["answerApproval": ["approvalId": about.identifier, "answer": action == "hold" ? "APPROVAL_ANSWER_HOLD" : "APPROVAL_ANSWER_ASK_WHY"]]
            Task { @MainActor in
                if let problem = await tell(answer, room: about.content.threadIdentifier) {
                    let content = UNMutableNotificationContent()
                    (content.title, content.body, content.userInfo) = ("orchy didn't get your answer", problem, about.content.userInfo)
                    try? await center.add(UNNotificationRequest(identifier: about.identifier, content: content, trigger: nil))
                }
                if action == "hold" && bar == nil && window == nil { end() }
            }
        }
        if action == UNNotificationDefaultActionIdentifier || action == "why" {
            let page = ownPage(response.notification.request.content.userInfo["link"] as? String)
            // macOS brings the copy it told to the front just after this. The menu
            // bar's waits for that, or the window would come up without the keys.
            DispatchQueue.main.asyncAfter(deadline: .now() + (bar == nil ? 0 : 0.3)) { self.open(page) }
        } else if action != "hold" && bar == nil && window == nil {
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
