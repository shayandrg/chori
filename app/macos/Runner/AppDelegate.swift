import Cocoa
import FlutterMacOS

@main
class AppDelegate: FlutterAppDelegate {
  private var tray: DesktopTray? { (mainFlutterWindow as? MainFlutterWindow)?.tray }

  override func applicationDidFinishLaunching(_ notification: Notification) {
    // FlutterAppDelegate has no such method, so calling super would throw.
    if let menu = applicationMenu {
      let item = NSMenuItem(
        title: "Uninstall chori…", action: #selector(uninstall), keyEquivalent: "")
      item.target = self
      menu.insertItem(item, at: min(1, menu.items.count))
    }
    if !MainFlutterWindow.startsHidden { tray?.show() }
  }

  override func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
    return false
  }

  override func applicationShouldHandleReopen(
    _ sender: NSApplication, hasVisibleWindows flag: Bool
  ) -> Bool {
    tray?.show()
    return false
  }

  override func applicationSupportsSecureRestorableState(_ app: NSApplication) -> Bool {
    return true
  }

  override func applicationShouldTerminate(
    _ sender: NSApplication
  ) -> NSApplication.TerminateReply {
    guard let tray else { return .terminateNow }
    tray.prepareToQuit { sender.reply(toApplicationShouldTerminate: true) }
    return .terminateLater
  }

  @objc private func uninstall() {
    let ask = NSAlert()
    ask.messageText = "Uninstall chori?"
    ask.informativeText =
      "This disconnects chori, deletes its settings and saved routes, and moves the app to the Trash."
    ask.addButton(withTitle: "Uninstall").hasDestructiveAction = true
    ask.addButton(withTitle: "Cancel")
    guard ask.runModal() == .alertFirstButtonReturn else { return }

    do {
      // This step can be cancelled, so it comes before anything is deleted.
      try Uninstaller.removeHelper()
    } catch {
      let failed = NSAlert()
      failed.messageText = "chori was not uninstalled"
      failed.informativeText = error.localizedDescription
      failed.runModal()
      return
    }
    guard let tray else { return }
    tray.prepareToQuit {
      Uninstaller.removeEverythingElse { exit(0) }
    }
  }
}
