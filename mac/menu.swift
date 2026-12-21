// The menu bar item: how many decisions wait on you, and each room at a
// glance. orchyd runs it while the person has it turned on, and it ends with
// orchyd.
import AppKit

struct Room: Decodable {
    struct Card: Decodable { let summary: String }
    let id, name, goal: String
    let paused, behind, archived: Bool
    let busy, done, total: Int
    let spent: Double
    let waiting: [Card]
}

final class Bar: NSObject, NSMenuDelegate {
    private let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
    let base: URL
    private var rooms: [Room] = []
    private var answers = true

    init(_ base: URL) {
        self.base = base
        super.init()
        let menu = NSMenu()
        menu.delegate = self
        item.menu = menu
        item.button?.image = NSImage(systemSymbolName: "circle.circle", accessibilityDescription: "orchy")
        item.button?.imagePosition = .imageLeading
        look()
        Timer.scheduledTimer(withTimeInterval: 5, repeats: true) { _ in
            if getppid() == 1 { exit(0) } // orchyd is gone
            self.look()
        }
    }

    private func look() {
        URLSession.shared.dataTask(with: base.appending(path: "api/rooms")) { data, _, _ in
            let got = data.flatMap { try? JSONDecoder().decode([Room].self, from: $0) }
            DispatchQueue.main.async {
                self.answers = got != nil
                self.rooms = (got ?? []).filter { !$0.archived }
                self.draw()
            }
        }.resume()
    }

    private func draw() {
        let needs = rooms.reduce(0) { $0 + $1.waiting.count }
        let busy = rooms.contains { $0.busy > 0 && !$0.paused }
        item.button?.title = needs > 0 ? " \(needs)" : ""
        item.button?.image = NSImage(systemSymbolName: needs > 0 ? "exclamationmark.circle.fill" : busy ? "circle.circle.fill" : "circle.circle", accessibilityDescription: "orchy")
        item.button?.setAccessibilityLabel("orchy, \(needs == 0 ? "nothing waiting on you" : "\(needs) waiting on you")")
    }

    func menuNeedsUpdate(_ menu: NSMenu) {
        menu.removeAllItems()
        if !answers { menu.addItem(withTitle: base.scheme == "https" ? "The Mac with your rooms isn't answering" : "orchyd isn't answering", action: nil, keyEquivalent: "") }
        for room in rooms {
            let state = room.paused ? "paused" : !room.waiting.isEmpty ? "waiting on you" : room.busy > 0 ? "\(room.busy) at work" : "idle"
            let progress = room.total > 0 ? ", \(room.done) of \(room.total) tasks" : ""
            add(menu, "\(room.name): \(state)\(room.behind ? ", behind" : "")\(progress), \(String(format: "$%.2f", room.spent)) today", room.id)
            for card in room.waiting { add(menu, "    ▸ " + card.summary.prefix(70) + (card.summary.count > 70 ? "…" : ""), room.id) }
        }
        menu.addItem(.separator())
        let all = !rooms.isEmpty && rooms.allSatisfy(\.paused)
        let pause = NSMenuItem(title: all ? "Resume every room" : "Pause every room", action: #selector(pauseAll(_:)), keyEquivalent: "")
        (pause.target, pause.representedObject) = (self, all ? "resumeAll" : "pauseAll")
        menu.addItem(pause)
        add(menu, "Open orchy", nil)
        let browser = NSMenuItem(title: "Open in browser", action: #selector(openBrowser), keyEquivalent: "")
        browser.target = self
        menu.addItem(browser)
    }

    private func add(_ menu: NSMenu, _ title: String, _ room: String?) {
        let x = NSMenuItem(title: title, action: #selector(openPage(_:)), keyEquivalent: "")
        (x.target, x.representedObject) = (self, room)
        menu.addItem(x)
    }

    @objc private func openPage(_ from: NSMenuItem) {
        let room = from.representedObject as? String
        show(room.map { base.appending(queryItems: [URLQueryItem(name: "room", value: $0)]) })
    }

    @objc private func openBrowser() { NSWorkspace.shared.open(base.scheme == "https" ? front : base) }

    @objc private func pauseAll(_ from: NSMenuItem) {
        guard let what = from.representedObject as? String, var url = URLComponents(url: base, resolvingAgainstBaseURL: false) else { return }
        (url.scheme, url.path, url.queryItems) = (base.scheme == "https" ? "wss" : "ws", "/ws", [URLQueryItem(name: "json", value: "1")])
        let ws = URLSession.shared.webSocketTask(with: url.url!)
        ws.resume()
        ws.send(.string("{\"requestId\":\"menu\",\"command\":{\"\(what)\":{}}}")) { _ in
            ws.receive { _ in // it is done once it answers
                ws.cancel(with: .normalClosure, reason: nil)
                DispatchQueue.main.async { self.look() }
            }
        }
    }
}
