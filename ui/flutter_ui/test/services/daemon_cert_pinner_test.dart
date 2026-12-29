// Unit tests for DaemonCertPinner (SEC-2 / T1): pinned match accepts,
// mismatch rejects, non-loopback always rejects, and no fingerprint fails
// closed. Pure fixture certs — no live sockets or network.
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/constants.dart';
import 'package:meept_ui/services/daemon_cert_pinner.dart';

/// Minimal X509Certificate stand-in carrying arbitrary DER bytes. The pinner
/// only reads `.der` (sha256 over DER), so everything else delegates away.
class _FakeCert implements X509Certificate {
  _FakeCert(this.der);

  @override
  final Uint8List der;

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Uint8List _fixtureCertDer() {
  final pem = File(
    'test/features/pairing/fixtures/pairing_test_cert.pem',
  ).readAsStringSync();
  final b64 = pem
      .split('\n')
      .where((line) => !line.startsWith('-----'))
      .join()
      .trim();
  return base64.decode(b64);
}

String _fingerprintOf(List<int> der) => sha256.convert(der).toString();

void main() {
  late Uint8List fixtureDer;
  late String fixtureFingerprint;
  late _FakeCert fixtureCert;
  late _FakeCert otherCert;

  setUp(() {
    fixtureDer = _fixtureCertDer();
    fixtureFingerprint = _fingerprintOf(fixtureDer);
    fixtureCert = _FakeCert(fixtureDer);
    otherCert = _FakeCert(
      Uint8List.fromList(utf8.encode('not-the-daemon-cer')),
    );
    DaemonCertPinner.debugCertPathsOverride = null;
    DaemonCertPinner.invalidate();
  });

  tearDown(() {
    DaemonCertPinner.debugCertPathsOverride = null;
    DaemonCertPinner.invalidate();
  });

  group('AppConstants.isLoopbackHost', () {
    test('accepts localhost / 127.0.0.1 / ::1 only', () {
      for (final host in <String>[
        'localhost',
        'LOCALHOST',
        ' 127.0.0.1 ',
        '127.0.0.1',
        '::1',
        '[::1]',
      ]) {
        expect(AppConstants.isLoopbackHost(host), isTrue, reason: host);
      }
      for (final host in <String>[
        '192.168.1.20',
        '10.0.0.5',
        'example.com',
        'localhost.evil.com',
        '0.0.0.0',
        '127.0.0.2',
        '',
      ]) {
        expect(AppConstants.isLoopbackHost(host), isFalse, reason: host);
      }
    });
  });

  group('DaemonCertPinner.validateCert', () {
    test('accepts the pinned fixture cert on loopback hosts', () {
      DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
      for (final host in <String>['localhost', '127.0.0.1', '::1']) {
        expect(
          DaemonCertPinner.validateCert(fixtureCert, host),
          isTrue,
          reason: host,
        );
      }
    });

    test('rejects a mismatched cert on loopback even with a pin loaded', () {
      DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
      expect(DaemonCertPinner.validateCert(otherCert, '127.0.0.1'), isFalse);
      expect(DaemonCertPinner.validateCert(otherCert, 'localhost'), isFalse);
    });

    test('rejects non-localhost hosts even when the fingerprint matches', () {
      DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
      for (final host in <String>[
        '192.168.1.20',
        '10.0.0.5',
        'board.example.com',
        '0.0.0.0',
        '127.0.0.2',
      ]) {
        expect(
          DaemonCertPinner.validateCert(fixtureCert, host),
          isFalse,
          reason: host,
        );
      }
    });

    test('fails closed when no fingerprint is available', () {
      DaemonCertPinner.setFingerprintForTesting(null);
      expect(DaemonCertPinner.currentFingerprint, isNull);
      for (final host in <String>['localhost', '127.0.0.1', '::1']) {
        expect(
          DaemonCertPinner.validateCert(fixtureCert, host),
          isFalse,
          reason: 'no pin => reject on $host',
        );
      }
    });

    test('loadFingerprint does not repopulate after a testing clear', () async {
      DaemonCertPinner.setFingerprintForTesting(null);
      expect(await DaemonCertPinner.loadFingerprint(), isNull);
    });

    test(
      'retries a missing cert and loads once the cert appears (SEC-2)',
      () async {
        final dir = Directory.systemTemp.createTempSync('meept_pinner_retry_');
        addTearDown(() => dir.deleteSync(recursive: true));
        final certPath = '${dir.path}/tls/cert.pem';
        DaemonCertPinner.debugCertPathsOverride = <String>[certPath];

        expect(await DaemonCertPinner.loadFingerprint(), isNull);
        expect(DaemonCertPinner.currentFingerprint, isNull);

        Directory('${dir.path}/tls').createSync(recursive: true);
        File(certPath).writeAsStringSync(
          File(
            'test/features/pairing/fixtures/pairing_test_cert.pem',
          ).readAsStringSync(),
        );

        expect(await DaemonCertPinner.loadFingerprint(), fixtureFingerprint);
        expect(DaemonCertPinner.currentFingerprint, fixtureFingerprint);
        expect(DaemonCertPinner.validateCert(fixtureCert, '127.0.0.1'), isTrue);
        expect(DaemonCertPinner.validateCert(otherCert, '127.0.0.1'), isFalse);
        expect(DaemonCertPinner.validateCert(fixtureCert, '10.0.0.5'), isFalse);
      },
    );

    test(
      'testing clear stays sealed even when a cert path is readable',
      () async {
        DaemonCertPinner.debugCertPathsOverride = <String>[
          'test/features/pairing/fixtures/pairing_test_cert.pem',
        ];
        DaemonCertPinner.setFingerprintForTesting(null);
        expect(await DaemonCertPinner.loadFingerprint(), isNull);
        expect(DaemonCertPinner.currentFingerprint, isNull);
      },
    );
  });
}
