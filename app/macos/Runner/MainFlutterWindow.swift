import Cocoa
import FlutterMacOS

class MainFlutterWindow: NSWindow {
  static let startSize = NSSize(width: 420, height: 720)
  static let startsHidden = CommandLine.arguments.contains("--startup")

  private(set) var tray: DesktopTray?

  override func awakeFromNib() {
    let project = FlutterDartProject()
    project.dartEntrypointArguments = Array(CommandLine.arguments.dropFirst())
    // A view starts its engine only once it is on screen, and after a login the
    // app has to connect without a window.
    let engine = FlutterEngine(name: "chori", project: project)
    let controller = FlutterViewController(engine: engine, nibName: nil, bundle: nil)
    let background = NSColor(srgbRed: 0x0B / 255, green: 0x0D / 255, blue: 0x14 / 255, alpha: 1)
    controller.backgroundColor = background
    contentViewController = controller

    title = "chori"
    titlebarAppearsTransparent = true
    backgroundColor = background
    appearance = NSAppearance(named: .darkAqua)
    isRestorable = false
    contentMinSize = NSSize(width: 360, height: 560)
    setContentSize(Self.startSize)
    center()
    setFrameAutosaveName("main")

    RegisterGeneratedPlugins(registry: controller)
    tray = DesktopTray(
      window: self, messenger: engine.binaryMessenger, visible: !Self.startsHidden)
    engine.run(withEntrypoint: nil)

    super.awakeFromNib()
  }
}
