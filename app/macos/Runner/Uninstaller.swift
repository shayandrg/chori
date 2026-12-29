import Cocoa

/// Removes what dragging the app to the Trash would leave behind.
enum Uninstaller {
  struct Failure: LocalizedError {
    let errorDescription: String?
  }

  private static let label = "dev.choriconnect.helper"
  private static let core = Bundle.main.bundleURL.appendingPathComponent("Contents/Resources/core")

  static func removeHelper() throws {
    let files = FileManager.default
    guard
      files.fileExists(atPath: "/Library/PrivilegedHelperTools/\(label)")
        || files.fileExists(atPath: "/Library/LaunchDaemons/\(label).plist")
    else { return }
    let helper = core.appendingPathComponent("chori-helper").path
    let command = "'" + helper.replacingOccurrences(of: "'", with: "'\\''") + "' uninstall"
    let quoted = command.replacingOccurrences(of: "\\", with: "\\\\")
      .replacingOccurrences(of: "\"", with: "\\\"")
    let script = NSAppleScript(
      source: "do shell script \"\(quoted)\" with prompt "
        + "\"chori needs your password to remove its VPN helper.\" with administrator privileges")
    var error: NSDictionary?
    script?.executeAndReturnError(&error)
    guard let error else { return }
    if error[NSAppleScript.errorNumber] as? Int == -128 {
      throw Failure(errorDescription: "The VPN helper needs your Mac password to be removed.")
    }
    throw Failure(
      errorDescription: error[NSAppleScript.errorMessage] as? String
        ?? "The VPN helper could not be removed.")
  }

  static func removeEverythingElse(_ done: @escaping () -> Void) {
    let clean = Process()
    clean.executableURL = core.appendingPathComponent("chori-core")
    clean.arguments = ["--clean"]
    try? clean.run()
    if clean.isRunning { clean.waitUntilExit() }

    let files = FileManager.default
    let library = files.homeDirectoryForCurrentUser.appendingPathComponent("Library")
    let app = Bundle.main.bundleIdentifier ?? "dev.choriconnect.chori"
    UserDefaults.standard.removePersistentDomain(forName: app)
    for place in [
      "Application Support/ChoriConnect",
      "Application Support/Chori",
      "Caches/\(app)",
      "HTTPStorages/\(app)",
      "Saved Application State/\(app).savedState",
      "LaunchAgents/dev.choriconnect.chori.plist",
      "Preferences/\(app).plist",
    ] {
      try? files.removeItem(at: library.appendingPathComponent(place))
    }
    NSWorkspace.shared.recycle([Bundle.main.bundleURL]) { _, _ in
      DispatchQueue.main.async(execute: done)
    }
  }
}
