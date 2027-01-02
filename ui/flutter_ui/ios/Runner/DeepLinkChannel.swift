//
//  DeepLinkChannel.swift
//  Runner (meept gui, iOS)
//
//  Registers the meept:// URL scheme into the Dart listener
//  (com.meept/deep_link). Mirrors the macOS runner:
//  ui/flutter_ui/macos/Runner/DeepLinkChannel.swift
//
//    cold start  -> URL stashed from launchOptions or scene connection
//                   options; Dart pulls it via getInitialLink
//    warm link   -> scene openURLContexts forwarded by the engine's scene
//                   lifecycle delegate; pushed as onDeepLink(String)
//    both        -> channel method onDeepLink(String)
//
//  Dart side: ui/flutter_ui/lib/core/deep_link.dart
//  (initDesktopDeepLinkChannel). Invalid URLs are ignored there with a
//  lowercase log line; non-meept schemes are ignored here.
//

import Flutter
import UIKit

/// Bridge object for the meept:// deep link channel. Kept alive as a
/// singleton because the plugin registrar holds scene delegates weakly.
final class DeepLinkChannel: NSObject, FlutterSceneLifeCycleDelegate {
    static let shared = DeepLinkChannel()
    static let channelName = "com.meept/deep_link"

    private var pendingURL: String?
    private var initialPulled = false
    private weak var channel: FlutterMethodChannel?

    private override init() {
        super.init()
    }

    /// Attach the method channel to the engine's binary messenger. Call once
    /// from AppDelegate.didInitializeImplicitFlutterEngine.
    func register(messenger: FlutterBinaryMessenger) {
        let channel = FlutterMethodChannel(name: DeepLinkChannel.channelName,
                                           binaryMessenger: messenger)
        self.channel = channel
        channel.setMethodCallHandler { [weak self] call, result in
            switch call.method {
            case "getInitialLink", "initialLink":
                result(self?.consumeInitialLink())
            default:
                result(FlutterMethodNotImplemented)
            }
        }
    }

    /// Register for scene URL callbacks through the plugin registrar.
    func registerSceneDelegate(_ registrar: FlutterPluginRegistrar) {
        registrar.addSceneDelegate(self)
    }

    /// Stash a meept:// URL received at launch (launchOptions or scene
    /// connection options) so the Dart getInitialLink pull finds it.
    func stashLaunchURL(_ url: URL) {
        guard url.scheme?.lowercased() == "meept" else { return }
        pendingURL = url.absoluteString
    }

    /// Deliver a meept:// URL: push onDeepLink once Dart has pulled its
    /// initial link, else stash for the getInitialLink pull.
    func handle(url: URL) {
        guard url.scheme?.lowercased() == "meept" else { return }
        let link = url.absoluteString
        if let channel = channel, initialPulled {
            channel.invokeMethod("onDeepLink", arguments: link)
        } else {
            pendingURL = link
        }
    }

    private func consumeInitialLink() -> String? {
        initialPulled = true
        let link = pendingURL
        pendingURL = nil
        return link
    }

    // MARK: - FlutterSceneLifeCycleDelegate

    func scene(_ scene: UIScene,
               willConnectTo session: UISceneSession,
               options connectionOptions: UIScene.ConnectionOptions?) -> Bool {
        if let connectionOptions = connectionOptions {
            for context in connectionOptions.urlContexts {
                stashLaunchURL(context.url)
            }
        }
        return false
    }

    func scene(_ scene: UIScene,
               openURLContexts URLContexts: Set<UIOpenURLContext>) -> Bool {
        var handled = false
        for context in URLContexts
        where context.url.scheme?.lowercased() == "meept" {
            handle(url: context.url)
            handled = true
        }
        return handled
    }
}
