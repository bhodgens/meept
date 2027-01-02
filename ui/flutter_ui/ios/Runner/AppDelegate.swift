import Flutter
import UIKit

@main
@objc class AppDelegate: FlutterAppDelegate, FlutterImplicitEngineDelegate {
  private var platformOpenChannel: FlutterMethodChannel?

  override func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]?
  ) -> Bool {
    if let url = launchOptions?[.url] as? URL {
      DeepLinkChannel.shared.stashLaunchURL(url)
    }
    return super.application(application, didFinishLaunchingWithOptions: launchOptions)
  }

  override func application(
    _ app: UIApplication,
    open url: URL,
    options: [UIApplication.OpenURLOptionsKey: Any] = [:]
  ) -> Bool {
    DeepLinkChannel.shared.handle(url: url)
    return true
  }

  func didInitializeImplicitFlutterEngine(_ engineBridge: FlutterImplicitEngineBridge) {
    GeneratedPluginRegistrant.register(with: engineBridge.pluginRegistry)
    let messenger = engineBridge.applicationRegistrar.messenger()
    DeepLinkChannel.shared.register(messenger: messenger)
    registerPlatformOpenChannel(messenger: messenger)
    if let registrar = engineBridge.pluginRegistry.registrar(forPlugin: "DeepLinkChannel") {
      DeepLinkChannel.shared.registerSceneDelegate(registrar)
    }
  }

  /// External-URL opener channel (com.meept/platform_open). Dart side:
  /// ui/flutter_ui/lib/core/platform/platform_open_native.dart.
  private func registerPlatformOpenChannel(messenger: FlutterBinaryMessenger) {
    let channel = FlutterMethodChannel(name: "com.meept/platform_open",
                                       binaryMessenger: messenger)
    channel.setMethodCallHandler { call, result in
      guard call.method == "openExternal" else {
        result(FlutterMethodNotImplemented)
        return
      }
      guard let raw = call.arguments as? String,
            let url = URL(string: raw) else {
        result(false)
        return
      }
      UIApplication.shared.open(url, options: [:]) { ok in
        result(ok)
      }
    }
    platformOpenChannel = channel
  }
}
