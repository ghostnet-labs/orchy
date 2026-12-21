// Approving on a Mac that follows another, from orchy-tui or orchy's window,
// neither of which can use a passkey. This Mac has a key in its Secure Enclave that macOS uses only after Touch ID, or the Mac's password.
// The app asks the Mac with the rooms what is being approved, so that the prompt
// says what is true whichever program asked for it.
import CryptoKit
import Foundation
import LocalAuthentication

struct Problem: Error { let text: String; var unlinked = false }

private struct Kept: Codable { let id: String; let key: Data }
private let keptAt = FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Application Support/orchy/touchid")

private func post(_ path: String, _ body: [String: Any]) async throws -> [String: String] {
    guard home.scheme == "https" else { throw Problem(text: "this Mac has the rooms itself; nothing is linked to it") }
    var request = URLRequest(url: URL(string: path, relativeTo: home)!)
    request.httpMethod = "POST"
    request.setValue("application/json", forHTTPHeaderField: "Content-Type")
    request.httpBody = try JSONSerialization.data(withJSONObject: body)
    let data: Data, response: URLResponse
    do { (data, response) = try await URLSession.shared.data(for: request) } catch { throw Problem(text: "\(home.host ?? "the other Mac") can't be reached") }
    guard (response as? HTTPURLResponse)?.statusCode == 200 else {
        let said = String(decoding: data.prefix(300), as: UTF8.self).trimmingCharacters(in: .whitespacesAndNewlines)
        let unlinked = said == "this Mac isn't linked"
        if unlinked { try? FileManager.default.removeItem(at: keptAt) } // the other Mac forgot it
        throw Problem(text: said, unlinked: unlinked)
    }
    return (try? JSONDecoder().decode([String: String].self, from: data)) ?? [:]
}

/// Makes this Mac's key and has the other Mac let it in, with the code it shows.
func link(code: String) async throws {
    var problem: Unmanaged<CFError>?
    guard let access = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly, [.privateKeyUsage, .userPresence], &problem) else {
        throw Problem(text: "this Mac can't make a key for Touch ID")
    }
    let key = try SecureEnclave.P256.Signing.PrivateKey(accessControl: access)
    let said = try await post("/api/mac/key", ["code": code, "public": key.publicKey.x963Representation.base64EncodedString()])
    guard let id = said["id"] else { throw Problem(text: "the other Mac gave no answer") }
    try JSONEncoder().encode(Kept(id: id, key: key.dataRepresentation)).write(to: keptAt, options: .atomic)
    try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: keptAt.path)
}

/// Whether this Mac has such a key.
var linked: Bool { FileManager.default.fileExists(atPath: keptAt.path) }

/// Approves one card, or picks one of its options, once the person has touched
/// the sensor.
func approve(room: String, card: String, option: Int?) async throws {
    guard let data = try? Data(contentsOf: keptAt), let kept = try? JSONDecoder().decode(Kept.self, from: data) else { throw Problem(text: "this Mac isn't linked", unlinked: true) }
    let asked = try await post("/api/mac/answer", ["room": room, "approval": card, "option": option ?? 0, "choose": option != nil])
    guard let id = asked["id"], let challenge = asked["challenge"], let what = asked["what"] else { throw Problem(text: "the other Mac gave no answer") }
    let context = LAContext()
    context.localizedReason = what
    let signature: Data
    do {
        let key = try SecureEnclave.P256.Signing.PrivateKey(dataRepresentation: kept.key, authenticationContext: context)
        signature = try key.signature(for: Data("orchy approval\n\(challenge)".utf8)).derRepresentation
    } catch let error as NSError where error.domain == LAError.errorDomain {
        throw Problem(text: error.code == LAError.userCancel.rawValue ? "cancelled; nothing was approved" : "Touch ID isn't available here, so nothing was approved. Approve on orchy's page or your iPhone")
    }
    _ = try await post("/api/mac/answer/done?id=\(id)", ["key": kept.id, "signature": signature.base64EncodedString()])
}

/// Runs one of these and ends: 0 when it is done, 3 when this Mac has to be
/// linked first, 1 with why otherwise.
func carryOut(_ work: @escaping () async throws -> Void) {
    Task.detached {
        do { try await work() } catch let problem as Problem {
            FileHandle.standardError.write(Data((problem.text + "\n").utf8))
            exit(problem.unlinked ? 3 : 1)
        } catch { end(error.localizedDescription) }
        exit(0)
    }
}
