import Cocoa
import FlutterMacOS

/// The menu bar icon and the window behaviour that belongs to it. The channel
/// is the one the Windows and Linux runners use.
final class DesktopTray: NSObject, NSWindowDelegate {
  private static let modes = [
    ("local_proxy", "Local Proxy"),
    ("system_proxy", "System proxy"),
    ("tun", "System VPN"),
    ("selected_apps", "Selected apps"),
  ]

  private let window: NSWindow
  private let channel: FlutterMethodChannel
  private var item: NSStatusItem?
  private let openItem = NSMenuItem(title: "Open chori", action: #selector(show), keyEquivalent: "")
  private let statusLine = NSMenuItem(title: "chori", action: nil, keyEquivalent: "")
  private var modeItems: [NSMenuItem] = []
  private var hidesOnClose = true
  private var reportedVisible: Bool
  private var readyToQuit = false

  init(window: NSWindow, messenger: FlutterBinaryMessenger, visible: Bool) {
    self.window = window
    reportedVisible = visible
    channel = FlutterMethodChannel(
      name: "dev.choriconnect/desktop_tray", binaryMessenger: messenger)
    super.init()
    window.delegate = self
    channel.setMethodCallHandler { [weak self] call, result in
      self?.handle(call, result)
    }
    let center = NotificationCenter.default
    for name in [NSApplication.didHideNotification, NSApplication.didUnhideNotification] {
      center.addObserver(self, selector: #selector(reportVisibility), name: name, object: nil)
    }
    addStatusItem()
  }

  private func addStatusItem() {
    let menu = NSMenu()
    menu.autoenablesItems = false
    let choices = NSMenu()
    choices.autoenablesItems = false
    for (index, mode) in Self.modes.enumerated() {
      let choice = NSMenuItem(title: mode.1, action: #selector(pickMode), keyEquivalent: "")
      choice.target = self
      choice.tag = index
      choices.addItem(choice)
      modeItems.append(choice)
    }
    let modeMenu = NSMenuItem(title: "Mode", action: nil, keyEquivalent: "")
    modeMenu.submenu = choices
    let reset = NSMenuItem(
      title: "Reset Window Position", action: #selector(resetWindow), keyEquivalent: "")
    let quit = NSMenuItem(title: "Quit", action: #selector(quit), keyEquivalent: "")
    openItem.target = self
    reset.target = self
    quit.target = self
    statusLine.isEnabled = false
    menu.items = [openItem, reset, .separator(), statusLine, modeMenu, .separator(), quit]

    let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
    item.menu = menu
    self.item = item
    setIcon("off")
    setTooltip("chori")
  }

  private func setIcon(_ badge: String) {
    // Same hues as the status light in the app.
    let colors = [
      "finding": NSColor(srgbRed: 0.949, green: 0.706, blue: 0.353, alpha: 1),
      "vpn": NSColor(srgbRed: 0.420, green: 0.890, blue: 0.643, alpha: 1),
      "proxy": NSColor(srgbRed: 0.420, green: 0.890, blue: 0.643, alpha: 1),
      "blocked": NSColor(srgbRed: 1, green: 0.478, blue: 0.498, alpha: 1),
    ]
    let outline = NSColor(srgbRed: 0.043, green: 0.051, blue: 0.078, alpha: 1)
    let logo = NSImage(named: "MenuBarLogo")
    item?.button?.image = NSImage(size: NSSize(width: 18, height: 18), flipped: false) { box in
      logo?.draw(in: box)
      guard let color = colors[badge] else { return true }
      let dot = NSRect(x: 9, y: 0, width: 9, height: 9)
      outline.setFill()
      NSBezierPath(ovalIn: dot).fill()
      color.setFill()
      NSBezierPath(ovalIn: dot.insetBy(dx: 1.2, dy: 1.2)).fill()
      if badge == "proxy" {
        outline.setFill()
        NSBezierPath(ovalIn: dot.insetBy(dx: 3, dy: 3)).fill()
      }
      return true
    }
  }

  private func setTooltip(_ text: String) {
    statusLine.title = text
    item?.button?.toolTip = text
    item?.button?.setAccessibilityLabel(text)
  }

  private func handle(_ call: FlutterMethodCall, _ result: @escaping FlutterResult) {
    let args = call.arguments as? [String: Any] ?? [:]
    switch call.method {
    case "syncState":
      if item == nil { addStatusItem() }
      hidesOnClose = args["closeBehavior"] as? String != "exit_app"
      let busy = args["busyConnecting"] as? Bool ?? false
      for (choice, mode) in zip(modeItems, Self.modes) {
        choice.isEnabled = !busy
        choice.state = mode.0 == args["tunnelMode"] as? String ? .on : .off
      }
      setDevMode(args["isDev"] as? Bool ?? false)
      setIcon(args["badge"] as? String ?? "off")
    case "setDevMode":
      setDevMode(args["isDev"] as? Bool ?? false)
    case "setHoverText":
      setTooltip(args["tooltip"] as? String ?? "chori")
    case "removeTrayIcon":
      if let item { NSStatusBar.system.removeStatusItem(item) }
      item = nil
      modeItems = []
    case "appIcon":
      result(appIcon(call.arguments as? String ?? ""))
      return
    default:
      result(FlutterMethodNotImplemented)
      return
    }
    result(nil)
  }

  private func setDevMode(_ isDev: Bool) {
    openItem.title = isDev ? "Open chori DEV" : "Open chori"
    window.title = isDev ? "chori DEV" : "chori"
  }

  /// The icon of an app from its bundle, a program inside it, or its name.
  private func appIcon(_ place: String) -> FlutterStandardTypedData? {
    var path = place
    if !place.hasPrefix("/") {
      let app = NSWorkspace.shared.runningApplications.first {
        $0.localizedName == place || $0.executableURL?.lastPathComponent == place
      }
      guard let url = app?.bundleURL ?? app?.executableURL else { return nil }
      path = url.path
    } else if let bundle = place.range(of: ".app/") {
      path = String(place[..<bundle.lowerBound]) + ".app"
    }
    guard FileManager.default.fileExists(atPath: path),
      let bitmap = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: 96, pixelsHigh: 96, bitsPerSample: 8,
        samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
        bytesPerRow: 0, bitsPerPixel: 0)
    else { return nil }
    NSGraphicsContext.saveGraphicsState()
    defer { NSGraphicsContext.restoreGraphicsState() }
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
    NSWorkspace.shared.icon(forFile: path).draw(in: NSRect(x: 0, y: 0, width: 96, height: 96))
    return bitmap.representation(using: .png, properties: [:])
      .map { FlutterStandardTypedData(bytes: $0) }
  }

  @objc func show() {
    NSApp.unhide(nil)
    if window.isMiniaturized { window.deminiaturize(nil) }
    window.makeKeyAndOrderFront(nil)
    NSApp.activate(ignoringOtherApps: true)
    reportVisibility()
  }

  @objc private func resetWindow() {
    if window.isZoomed { window.zoom(nil) }
    window.setContentSize(MainFlutterWindow.startSize)
    window.center()
    show()
  }

  @objc private func pickMode(_ sender: NSMenuItem) {
    channel.invokeMethod("onTunnelModeSelected", arguments: Self.modes[sender.tag].0)
  }

  @objc private func quit() {
    NSApp.terminate(nil)
  }

  /// Lets the app disconnect and give the network back before it quits.
  func prepareToQuit(_ done: @escaping () -> Void) {
    if readyToQuit { return done() }
    var waiting = true
    let finish = { [weak self] in
      guard waiting else { return }
      waiting = false
      self?.readyToQuit = true
      done()
    }
    channel.invokeMethod("onQuitRequested", arguments: nil) { _ in finish() }
    DispatchQueue.main.asyncAfter(deadline: .now() + 25, execute: finish)
  }

  @objc private func reportVisibility() {
    let visible = window.isVisible && !window.isMiniaturized && !NSApp.isHidden
    guard visible != reportedVisible else { return }
    reportedVisible = visible
    channel.invokeMethod("onWindowVisibilityChanged", arguments: visible)
  }

  func windowShouldClose(_ sender: NSWindow) -> Bool {
    if hidesOnClose {
      window.orderOut(nil)
      reportVisibility()
    } else {
      NSApp.terminate(nil)
    }
    return false
  }

  func windowDidMiniaturize(_ notification: Notification) { reportVisibility() }
  func windowDidDeminiaturize(_ notification: Notification) { reportVisibility() }
}
