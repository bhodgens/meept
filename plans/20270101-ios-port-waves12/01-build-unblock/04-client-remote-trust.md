# Client Cert Pinning, Pairing Screen, Keychain - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. Do NOT commit. Do NOT run git add.
> Do not use read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, verify output, and any deviations.

## Meta

- **Parent:** `../orchestrator.md` (branch 01)
- **Scope:** Extend DaemonCertPinner and PairingService for paired non-loopback fingerprints (C3) and rework the pairing gate for runtime host/port, fingerprint confirm, and secure storage.
- **Dependencies:** 00T gate (C2 frozen)
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Let an iPhone pair with a remote daemon: show host/port fields, exchange the pairing code, capture the presented certificate fingerprint, show it for user confirmation, store it, and verify it on later connections. Loopback desktop behaviour is unchanged.

## Context

`lib/services/daemon_cert_pinner.dart:18-19` policy (loopback only), :140-153 rejects non-loopback, :56-80 loads the desktop fingerprint. `lib/services/sdk_client.dart:118-124` installs badCertificateCallback, :192 initCertPinning. `lib/services/pairing_service.dart:55-84` exchange posts to https://host:port/api/v1/pair/exchange (https only, no client cert hook), :101 autoPairFromLocalKeyFile. `lib/features/pairing/pairing_gate.dart` has one code field and a fixed endpoint. `lib/core/constants.dart:103-109` isLoopbackHost. Use `HttpClient.badCertificateCallback` during exchange to read the presented X509Certificate.der and compute its sha256 hex locally; compare with the C2 response `cert_sha256` when present.

## Verified Anchors

- `ui/flutter_ui/lib/services/daemon_cert_pinner.dart:56-80,140-153` - `ui/flutter_ui/lib/services/sdk_client.dart:118-124,192` - `ui/flutter_ui/lib/services/pairing_service.dart:55-84,101` - `ui/flutter_ui/lib/features/pairing/pairing_gate.dart` - `ui/flutter_ui/lib/core/constants.dart:103-109` - `ui/flutter_ui/lib/services/storage_service.dart` (read-only consumer; leaf 02 owns edits)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// C3: DaemonCertPinner.setPairedFingerprint(host, hex), pairedFingerprint(host), verifyPaired(host, certDer)
// PairingResult gains certSha256
// Pairing gate exposes host, port, pairing code, fingerprint confirm row
```

### What This Leaf Consumes

- C3 client trust store (see `../master.md`)
- C2 response keys (cert_sha256)
- C1 isIosPlatform from leaf 02 (import only when landed)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Paired fingerprint store + verification | Modify: `lib/services/daemon_cert_pinner.dart`; Test: `test/services/daemon_cert_pinner_ios_test.dart` | `cd ui/flutter_ui && flutter test test/services/daemon_cert_pinner_ios_test.dart` | paired API missing | non-loopback host accepted only with stored matching sha256; mismatch rejected; loopback path unchanged | Given stored hex for 192.168.1.40; When verifyPaired with that DER; Then true; different DER -> false |
| T2 | Exchange captures the cert fingerprint | Modify: `lib/services/pairing_service.dart` | same dart test + `flutter analyze` | PairingResult lacks certSha256 | exchange uses a badCertificateCallback that records der sha256 once, returns PairingResult(certSha256) | Given https exchange; When completes; Then result.certSha256 is 64-hex of presented cert |
| T3 | Pairing gate: runtime host/port + fingerprint confirm | Modify: `lib/features/pairing/pairing_gate.dart`; Test: `test/features/pairing/pairing_gate_test.dart` | `cd ui/flutter_ui && flutter test test/features/pairing/pairing_gate_test.dart` | fixed endpoint, no confirm | fields persist host/port; after exchange shows fingerprint and a confirm control; confirm stores fingerprint and calls onPaired | Given remote host and valid code; When exchange succeeds; Then fingerprint shown and stored only after confirm |
| T4 | Wire stored fingerprint into connection TLS | Modify: `lib/services/sdk_client.dart` | `cd ui/flutter_ui && flutter analyze && flutter test test/services/` | callback only consult loopback pin | for non-loopback hosts with a paired fingerprint, callback verifies against it; otherwise rejects | Given paired fp; When client connects to remote host; Then matching cert accepted, mismatch rejected |
| T5 | Keychain storage for the fingerprint | Modify: `lib/services/daemon_cert_pinner.dart` (storage call); Test | `cd ui/flutter_ui && flutter test` | fp stored in plain prefs | fingerprint stored via flutter_secure_storage when available on iOS | Given iOS; When setPairedFingerprint; Then secure storage write occurs |

## Self-Verification Checklist

- [ ] All tasks implemented and the verify commands pass
- [ ] Interface contracts satisfied exactly
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - only what the tasks specify
- [ ] Existing desktop tests still pass

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines of each verify command
3. **Deviations:** none or list with rationale
4. **Discovered issues:** any new problem found, with evidence

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; tests passing; gate tests untouched
- [ ] Interface contracts match exactly (signatures, types, paths)
- [ ] Conventions followed; no bugs, no security issues, no secret logging
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

Bootstrap rule: the exchange itself runs before a fingerprint is pinned; accept the cert during that one request only and record its hash from the TLS handshake. Later connections must verify. If the C2 response includes cert_sha256 and it disagrees with the observed DER hash, fail the pairing.
