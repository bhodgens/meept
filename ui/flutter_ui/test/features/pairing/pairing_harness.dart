// Test-only harness for the first-run pairing surface
// (lib/features/pairing/pairing_gate.dart + services/pairing_service.dart).
//
// Two pieces, both loopback-only:
//
//  1. _PairingStubDaemon — an in-process HTTPS server stubbing the daemon's
//     ONLY pairing endpoint, POST /api/v1/pair/exchange (pairing_service.dart
//     POSTs {'code': <code>} there; the Go handler replies either
//     {'api_key': ...} on success or {'error': ..., 'message': ...} on
//     rejection). Reply status/body are scripted per test; every request is
//     logged (method, path, decoded body) so flow tests can assert the
//     exact wire call.
//
//     TLS, not plain HTTP: pairing_service.dart HARDCODES the https scheme,
//     so the stub must terminate TLS to be reachable by the code under
//     test. It binds SecureServerSocket with a throwaway self-signed
//     localhost cert (fixtures/pairing_test_cert.pem); the handshake is
//     accepted by the REAL client-side trust decision under test —
//     pairing_http_native.dart's badCertificateCallback allowing loopback
//     hosts only — which is precisely the behavior worth exercising.
//
//  2. installPairingHttpSpy() — swaps the process-global HttpOverrides for
//     a recording, forwarding client. test/flutter_test_config.dart installs
//     its hermetic loopback-only override in every test isolate; the pairing
//     tier legitimately performs REAL loopback sockets (same idiom as the
//     e2e tier's useRealHttp), so this file's isolate gets a spy instead:
//     every request is recorded BEFORE being forwarded to a real HttpClient
//     (loopback hosts only — non-loopback throws the same named StateError
//     the repo-wide guard uses), which proves the client call left through
//     the real dart:io HTTP surface rather than a mock.
//
// Each `flutter test` file runs in its own isolate, so the override swap is
// file-local and cannot affect any other suite.
//
// Test-only: lives under test/, never imported by lib/.
import 'dart:async' show unawaited;
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart' show fail;

/// SHA-256 fingerprint (hex) of the committed throwaway fixture cert
/// (`fixtures/pairing_test_cert.pem`). Tests seed [DaemonCertPinner] with this
/// so the real TLS handshake against [PairingStubDaemon] exercises the
/// fingerprint-pinned trust decision (no fingerprint => fail closed).
String pairingFixtureCertFingerprint() {
  final pem = File(
    'test/features/pairing/fixtures/pairing_test_cert.pem',
  ).readAsStringSync();
  final b64 = pem
      .split('\n')
      .where((line) => !line.startsWith('-----'))
      .join()
      .trim();
  return sha256.convert(base64.decode(b64)).toString();
}

/// The recording spy client installed by [installPairingHttpSpy] (re-export
/// under a public name for test assertions).
typedef PairingHttpClientSpy = _PairingHttpClientSpy;

/// The pairing endpoint stub daemon (re-export under a public name).
typedef PairingStubDaemon = _PairingStubDaemon;

class _PairingStubDaemon {
  _PairingStubDaemon._();

  /// Typed as HttpServer but actually the HTTPS variant: dart:io has no
  /// `SecureHttpServer` class — an HTTPS server IS an HttpServer serving a
  /// SecureServerSocket (the canonical pattern:
  /// `HttpServer.listenOn(await SecureServerSocket.bind(...))`).
  HttpServer? _server;
  bool _disposed = false;

  /// Scripted reply status for the next POST /api/v1/pair/exchange.
  int exchangeStatus = 200;

  /// Scripted reply body for the next POST /api/v1/pair/exchange.
  ///
  /// Success shape (PairingService.exchange's parser): {'api_key': <key>}.
  /// Rejection shape (daemon error envelope): {'error': ..., 'message': ...}.
  Map<String, dynamic> exchangeBody = <String, dynamic>{'api_key': ''};

  final List<Map<String, dynamic>> _requests = [];

  /// Every request the stub received, in order: {method, path, body}.
  List<Map<String, dynamic>> get requests => List.unmodifiable(_requests);

  /// http://127.0.0.1:<ephemeral>
  int get port => _server?.port ?? 0;

  int get requestCount => _requests.length;

  // Invoked from pairing_gate_test.dart through the public typedef.
  // ignore: unused_element
  static Future<_PairingStubDaemon> start() async {
    final daemon = _PairingStubDaemon._();
    // Self-signed loopback cert committed under fixtures/ (throwaway,
    // CN=localhost). The code under test hardcodes https; the client's
    // badCertificateCallback (loopback-only trust) is what lets this
    // handshake through — the production trust decision, exercised.
    final ctx = SecurityContext()
      ..useCertificateChain(_certPath)
      ..usePrivateKey(_keyPath);
    final server = await HttpServer.bindSecure(
      InternetAddress.loopbackIPv4,
      0,
      ctx,
    );
    daemon._server = server;
    unawaited(daemon._serve());
    return daemon;
  }

  static String get _certPath =>
      'test/features/pairing/fixtures/pairing_test_cert.pem';
  static String get _keyPath =>
      'test/features/pairing/fixtures/pairing_test_key.pem';

  /// Clear the wire log (between tests sharing one daemon).
  void resetRequests() => _requests.clear();

  Future<void> _serve() async {
    final server = _server;
    if (server == null) return;
    try {
      await for (final req in server) {
        if (_disposed) break;
        unawaited(_route(req));
      }
    } catch (_) {
      // Server force-closed during dispose — expected.
    }
  }

  Future<void> _route(HttpRequest req) async {
    final path = req.uri.path;
    if (req.method == 'POST' && path == '/api/v1/pair/exchange') {
      final raw = await utf8.decoder.bind(req).join();
      Map<String, dynamic> decoded;
      try {
        decoded = jsonDecode(raw) as Map<String, dynamic>;
      } catch (_) {
        decoded = <String, dynamic>{};
      }
      _requests.add(<String, dynamic>{
        'method': req.method,
        'path': path,
        'body': decoded,
      });
      req.response.statusCode = exchangeStatus;
      req.response.headers.contentType = ContentType.json;
      req.response.write(jsonEncode(exchangeBody));
      await req.response.close();
      return;
    }
    req.response.statusCode = 404;
    await req.response.close();
  }

  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    await _server?.close(force: true);
    _server = null;
  }
}

/// Loopback-only delegating HttpClient that records every request before
/// forwarding it to a real client. TLS certificates are accepted for
/// loopback hosts only (mirroring pairing_http_native.dart's policy), so
/// the real https pairing path stays exercisable on loopback too.
class _PairingHttpClientSpy implements HttpClient {
  /// Built through [_PairingHttpOverrides.bypassCreateHttpClient] so the
  /// inner client is a REAL HttpClient: calling `HttpClient()` here would
  /// consult HttpOverrides.global (this very override) and recurse forever.
  _PairingHttpClientSpy(this._inner) {
    _inner.badCertificateCallback = (cert, host, port) => _isLoopback(host);
    idleTimeout = _inner.idleTimeout;
  }

  final HttpClient _inner;

  static bool _isLoopback(String host) =>
      host == 'localhost' || host == '127.0.0.1' || host == '::1';

  static void _check(Uri url) {
    if (!_isLoopback(url.host)) {
      throw StateError(
        'pairing test spy: non-loopback HTTP refused (${url.host}). '
        'The pairing surface must only talk to the in-process loopback '
        'stub during tests.',
      );
    }
    _requests.add(<String, dynamic>{
      'method': _methodForUrl,
      'host': url.host,
      'port': url.port,
      'path': url.path,
    });
  }

  /// Records received by the spy, in order: {method, host, port, path}.
  /// The request BODY is not visible at the HttpClient surface (it is
  /// written as a stream afterwards); body-level assertions belong to the
  /// stub daemon's own request log.
  static final List<Map<String, dynamic>> _requests = <Map<String, dynamic>>[];
  // Accessed from pairing_gate_test.dart through the public typedef.
  // ignore: unused_element
  static List<Map<String, dynamic>> get requests =>
      List.unmodifiable(_requests);

  // ignore: unused_element
  static int get requestCount => _requests.length;

  /// Clear the spy's record (file-local; between tests).
  // ignore: unused_element
  static void clearRequests() => _requests.clear();

  /// Method of the request currently being opened (the guarded verbs do not
  /// take the method in the Url variants); set before _check in each entry.
  static String _methodForUrl = '';

  // --- guarded connect surface (loopback-only, recorded) ---

  @override
  Future<HttpClientRequest> open(
    String method,
    String host,
    int port,
    String path,
  ) {
    _checkUrl(Uri(scheme: 'http', host: host, port: port, path: path), method);
    return _inner.open(method, host, port, path);
  }

  @override
  Future<HttpClientRequest> openUrl(String method, Uri url) {
    _checkUrl(url, method);
    return _inner.openUrl(method, url);
  }

  void _checkUrl(Uri url, String method) {
    _methodForUrl = method;
    _check(url);
  }

  @override
  Future<HttpClientRequest> get(String host, int port, String path) =>
      open('GET', host, port, path);

  @override
  Future<HttpClientRequest> getUrl(Uri url) => openUrl('GET', url);

  @override
  Future<HttpClientRequest> head(String host, int port, String path) =>
      open('HEAD', host, port, path);

  @override
  Future<HttpClientRequest> headUrl(Uri url) => openUrl('HEAD', url);

  @override
  Future<HttpClientRequest> post(String host, int port, String path) =>
      open('POST', host, port, path);

  @override
  Future<HttpClientRequest> postUrl(Uri url) => openUrl('POST', url);

  @override
  Future<HttpClientRequest> put(String host, int port, String path) =>
      open('PUT', host, port, path);

  @override
  Future<HttpClientRequest> putUrl(Uri url) => openUrl('PUT', url);

  @override
  Future<HttpClientRequest> delete(String host, int port, String path) =>
      open('DELETE', host, port, path);

  @override
  Future<HttpClientRequest> deleteUrl(Uri url) => openUrl('DELETE', url);

  @override
  Future<HttpClientRequest> patch(String host, int port, String path) =>
      open('PATCH', host, port, path);

  @override
  Future<HttpClientRequest> patchUrl(Uri url) => openUrl('PATCH', url);

  // --- pure delegation (no host argument to check) ---

  @override
  late Duration idleTimeout;

  @override
  Duration? get connectionTimeout => _inner.connectionTimeout;
  @override
  set connectionTimeout(Duration? value) => _inner.connectionTimeout = value;

  @override
  int? get maxConnectionsPerHost => _inner.maxConnectionsPerHost;
  @override
  set maxConnectionsPerHost(int? value) => _inner.maxConnectionsPerHost = value;

  @override
  bool get autoUncompress => _inner.autoUncompress;
  @override
  set autoUncompress(bool value) => _inner.autoUncompress = value;

  @override
  String? get userAgent => _inner.userAgent;
  @override
  set userAgent(String? value) => _inner.userAgent = value;

  @override
  void addCredentials(
    Uri url,
    String realm,
    HttpClientCredentials credentials,
  ) => _inner.addCredentials(url, realm, credentials);

  @override
  void addProxyCredentials(
    String host,
    int port,
    String realm,
    HttpClientCredentials credentials,
  ) => _inner.addProxyCredentials(host, port, realm, credentials);

  @override
  set authenticate(
    Future<bool> Function(Uri url, String scheme, String? realm)? f,
  ) => _inner.authenticate = f;

  @override
  set authenticateProxy(
    Future<bool> Function(String host, int port, String scheme, String? realm)?
    f,
  ) => _inner.authenticateProxy = f;

  @override
  set badCertificateCallback(
    bool Function(X509Certificate cert, String host, int port)? callback,
  ) => _inner.badCertificateCallback = callback;

  @override
  set connectionFactory(
    Future<ConnectionTask<Socket>> Function(
      Uri url,
      String? proxyHost,
      int? proxyPort,
    )?
    f,
  ) => _inner.connectionFactory = f;

  @override
  set findProxy(String Function(Uri url)? f) => _inner.findProxy = f;

  @override
  set keyLog(void Function(String line)? callback) => _inner.keyLog = callback;

  @override
  void close({bool force = false}) => _inner.close(force: force);
}

class _PairingHttpOverrides extends HttpOverrides {
  @override
  HttpClient createHttpClient(SecurityContext? context) {
    // `super.createHttpClient` deliberately BYPASSES HttpOverrides.global
    // (the base HttpOverrides impl) — that is what makes the forwarded
    // client a real client instead of this override again (recursion).
    return _PairingHttpClientSpy(super.createHttpClient(context));
  }
}

/// Install the recording spy overrides for THIS test isolate (see the file
/// header). Call once at the top of main(), after
/// TestWidgetsFlutterBinding.ensureInitialized().
void installPairingHttpSpy() {
  HttpOverrides.global = _PairingHttpOverrides();
}

/// Poll a real-time condition from inside a widget test, releasing the
/// fake-async zone in bounded steps so real loopback I/O can complete.
/// Throws after [timeout] when [condition] never turns true. The caller
/// pumps afterwards to flush the widget-side continuations.
Future<void> waitForReal(
  bool Function() condition, {
  Duration timeout = const Duration(seconds: 10),
}) async {
  final deadline = DateTime.now().add(timeout);
  while (DateTime.now().isBefore(deadline)) {
    if (condition()) return;
    await Future<void>.delayed(const Duration(milliseconds: 20));
  }
  fail('waitForReal: condition not reached within $timeout');
}
