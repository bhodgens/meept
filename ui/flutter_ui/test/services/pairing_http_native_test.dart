// Pairing TLS trust tests (SEC-2 / T2): the pairing client must verify the
// daemon cert through DaemonCertPinner — matching fixture pin accepts, a
// mismatched pin rejects, a non-localhost host rejects, and a missing
// fingerprint fails closed without sending the pairing code.
//
// Loopback stub only (in-process SecureServerSocket from pairing_harness);
// no external network, no live daemon.
import 'dart:convert';
import 'dart:io';
import 'dart:typed_data';

import 'package:crypto/crypto.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/daemon_cert_pinner.dart';
import 'package:meept_ui/services/pairing_http_native.dart';

import '../features/pairing/pairing_harness.dart';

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

void main() {
  late _FakeCert fixtureCert;
  late _FakeCert otherCert;
  late String fixtureFingerprint;
  late String otherFingerprint;

  setUp(() {
    final der = _fixtureCertDer();
    fixtureCert = _FakeCert(der);
    fixtureFingerprint = sha256.convert(der).toString();
    final otherDer = Uint8List.fromList(utf8.encode('someone-elses-cert'));
    otherCert = _FakeCert(otherDer);
    otherFingerprint = sha256.convert(otherDer).toString();
    DaemonCertPinner.invalidate();
  });

  tearDown(DaemonCertPinner.invalidate);

  group('pairingCertAllowed (pairing client trust decision)', () {
    test('accepts the pinned fixture cert on loopback hosts', () {
      DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
      for (final host in <String>['localhost', '127.0.0.1', '::1']) {
        expect(pairingCertAllowed(fixtureCert, host), isTrue, reason: host);
      }
    });

    test('rejects a mismatched cert on loopback', () {
      DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
      expect(pairingCertAllowed(otherCert, '127.0.0.1'), isFalse);
      expect(pairingCertAllowed(otherCert, 'localhost'), isFalse);
    });

    test('rejects non-localhost hosts even with a matching pin', () {
      DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
      for (final host in <String>[
        '192.168.1.20',
        'board.example.com',
        '0.0.0.0',
        'localhost.evil.com',
      ]) {
        expect(pairingCertAllowed(fixtureCert, host), isFalse, reason: host);
      }
    });

    test('fails closed when no fingerprint is available', () {
      DaemonCertPinner.setFingerprintForTesting(null);
      expect(pairingCertAllowed(fixtureCert, '127.0.0.1'), isFalse);
      expect(pairingCertAllowed(fixtureCert, 'localhost'), isFalse);
    });
  });

  group('postJsonPairing against the loopback TLS stub', () {
    Future<PairingStubDaemon> startStub() async {
      final daemon = await PairingStubDaemon.start();
      addTearDown(daemon.dispose);
      daemon.exchangeBody = <String, dynamic>{'api_key': 'exchanged-key'};
      return daemon;
    }

    Uri exchangeUri(int port) =>
        Uri.parse('https://127.0.0.1:$port/api/v1/pair/exchange');

    test(
      'matching fixture pin: exchange succeeds and sends the code once',
      () async {
        DaemonCertPinner.setFingerprintForTesting(fixtureFingerprint);
        final daemon = await startStub();
        final body = await postJsonPairing(exchangeUri(daemon.port), {
          'code': 'ABCD-1234',
        });
        expect(body?['api_key'], 'exchanged-key');
        expect(daemon.requestCount, 1);
        expect((daemon.requests.single['body'] as Map)['code'], 'ABCD-1234');
      },
    );

    test(
      'mismatched pin: exchange is rejected and the code is never sent',
      () async {
        DaemonCertPinner.setFingerprintForTesting(otherFingerprint);
        final daemon = await startStub();
        final body = await postJsonPairing(exchangeUri(daemon.port), {
          'code': 'ABCD-1234',
        });
        expect(body, isNull);
        expect(
          daemon.requestCount,
          0,
          reason: 'TLS rejection must stop the request before the code is sent',
        );
      },
    );

    test('no fingerprint: fails closed and the code is never sent', () async {
      DaemonCertPinner.setFingerprintForTesting(null);
      final daemon = await startStub();
      final body = await postJsonPairing(exchangeUri(daemon.port), {
        'code': 'ABCD-1234',
      });
      expect(body, isNull);
      expect(daemon.requestCount, 0);
    });
  });
}
