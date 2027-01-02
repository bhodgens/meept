// First-run pairing screen (issue #59): shown when the app has NO API key
// (no stored key, no embedded dart-define key) — i.e. a distribution build
// meeting a daemon for the first time.
//
// Flow:
//   1. Desktop (kIsWeb false): try auto-pairing from the local
//      $HOME/.meept/dev_key file (same machine, MEEPT_HOME readable).
//   2. Otherwise ask for the daemon host/port (persisted) and the one-time
//      pairing code the daemon prints to its console, and exchange the code
//      via PairingService.
//   3. Loopback hosts (desktop): the on-disk daemon cert pin already
//      validated the exchange; the key is committed and [onPaired] fires
//      immediately (unchanged desktop behaviour).
//   4. Remote hosts (C3): the observed TLS cert SHA-256 is shown for user
//      confirmation. Only on confirm is the fingerprint pinned (keychain via
//      DaemonCertPinner) and the key/endpoint committed; cancel stores
//      nothing. [onPaired] then re-creates the connection stack.
//
// All UI text is lowercase per the TUI/GUI convention.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/constants.dart';
import '../../services/pairing_service.dart';
import '../../services/storage_service.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';

/// Whether the first-run pairing gate should show for the current storage
/// state. Exposed so main.dart's gate stays declarative.
bool shouldShowPairingGate(StorageService storage) =>
    PairingService.needsPairing(storage);

/// Full-screen gate shown before the main app when pairing is needed.
class PairingGate extends ConsumerStatefulWidget {
  /// Called once pairing succeeded (or was not needed) — the parent swaps
  /// to the real app, whose providers re-read the key from storage.
  final VoidCallback onPaired;

  /// Optional override for whether [host] requires the certificate
  /// fingerprint confirmation step. Defaults to requiring it for every
  /// non-loopback host: loopback pairing keeps the unchanged desktop flow
  /// (the on-disk daemon pin already validated the exchange handshake).
  final bool Function(String host)? confirmRequired;

  const PairingGate({super.key, required this.onPaired, this.confirmRequired});

  @override
  ConsumerState<PairingGate> createState() => _PairingGateState();
}

class _PairingGateState extends ConsumerState<PairingGate> {
  final _hostController = TextEditingController();
  final _portController = TextEditingController();
  final _codeController = TextEditingController();
  final _formKey = GlobalKey<FormState>();
  bool _busy = false;
  String? _error;
  bool _autoPairTried = false;

  /// Observed TLS cert SHA-256 (lowercase hex) awaiting user confirmation.
  String? _pendingFingerprint;
  String? _pendingHost;
  int? _pendingPort;
  PairingService? _pendingPairing;

  @override
  void initState() {
    super.initState();
    final storage = StorageService.instance;
    _hostController.text = storage.getApiHost() ?? AppConstants.defaultApiHost;
    _portController.text = (storage.getApiPort() ?? AppConstants.defaultApiPort)
        .toString();
    // Desktop: auto-pair from the local dev key file before asking the
    // user for anything. Web skips this entirely (no filesystem).
    WidgetsBinding.instance.addPostFrameCallback((_) => _tryAutoPair());
  }

  @override
  void dispose() {
    _hostController.dispose();
    _portController.dispose();
    _codeController.dispose();
    super.dispose();
  }

  Future<void> _tryAutoPair() async {
    if (_autoPairTried || !mounted) return;
    _autoPairTried = true;
    final storage = StorageService.instance;
    if (!storage.isInitialized) return; // web or failed storage: ask for code
    final pairing = PairingService(storage: storage);
    final paired = await pairing.autoPairFromLocalKeyFile();
    if (paired && mounted) {
      widget.onPaired();
    }
  }

  Future<void> _submit() async {
    if (_busy || _pendingFingerprint != null) return;
    if (!_formKey.currentState!.validate()) return;
    final host = _hostController.text.trim();
    final port = int.parse(_portController.text.trim());
    setState(() {
      _busy = true;
      _error = null;
    });
    final pairing = PairingService(
      storage: StorageService.instance,
      host: host,
      port: port,
    );
    final result = await pairing.exchange(_codeController.text);
    if (!mounted) return;
    if (!result.success) {
      await pairing.discardPendingPairing();
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = result.error ?? 'pairing failed';
      });
      return;
    }

    final observed = result.certSha256;
    final needsConfirm =
        widget.confirmRequired?.call(host) ??
        !AppConstants.isLoopbackHost(host);
    if (needsConfirm) {
      if (observed == null) {
        // Nothing to show the user => nothing to confirm => fail closed.
        await pairing.discardPendingPairing();
        if (!mounted) return;
        setState(() {
          _busy = false;
          _error = 'could not read the daemon certificate fingerprint';
        });
        return;
      }
      setState(() {
        _busy = false;
        _error = null;
        _pendingFingerprint = observed;
        _pendingHost = host;
        _pendingPort = port;
        _pendingPairing = pairing;
      });
      return;
    }

    // Loopback: the on-disk daemon pin already validated the exchange
    // handshake. Persist the key + endpoint and hand off without a confirm
    // step (unchanged desktop behaviour).
    await pairing.commitPairing();
    if (!mounted) return;
    setState(() => _busy = false);
    widget.onPaired();
  }

  Future<void> _confirmFingerprint() async {
    final sha = _pendingFingerprint;
    final pairing = _pendingPairing;
    if (sha == null || pairing == null || _busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    await pairing.confirmFingerprint(sha);
    if (!mounted) return;
    setState(() {
      _busy = false;
      _pendingFingerprint = null;
      _pendingHost = null;
      _pendingPort = null;
      _pendingPairing = null;
    });
    widget.onPaired();
  }

  Future<void> _cancelFingerprint() async {
    if (_busy) return;
    final pairing = _pendingPairing;
    await pairing?.discardPendingPairing();
    if (!mounted) return;
    setState(() {
      _busy = false;
      _pendingFingerprint = null;
      _pendingHost = null;
      _pendingPort = null;
      _pendingPairing = null;
      _error = 'fingerprint not confirmed - nothing was saved';
    });
  }

  InputDecoration _fieldDecoration(String label, String? hint) {
    return InputDecoration(
      labelText: label,
      labelStyle: CyberpunkTypography.bodySmall.copyWith(
        color: CyberpunkColors.active.textMuted,
      ),
      hintText: hint,
      hintStyle: CyberpunkTypography.bodyMedium.copyWith(
        color: CyberpunkColors.active.textMuted,
      ),
      border: const OutlineInputBorder(),
    );
  }

  Widget _buildForm() {
    return Form(
      key: _formKey,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'pair with daemon',
            style: CyberpunkTypography.headlineMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
          const SizedBox(height: 8),
          Text(
            'this gui has no api key yet. run the meept daemon on '
            'this machine and enter the one-time pairing code it '
            'prints on startup.',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.active.textMuted,
            ),
          ),
          const SizedBox(height: 24),
          TextFormField(
            controller: _hostController,
            enabled: !_busy,
            style: CyberpunkTypography.bodyLarge.copyWith(
              color: CyberpunkColors.active.textPrimary,
            ),
            decoration: _fieldDecoration('daemon host', '192.168.1.40'),
            validator: (v) => (v == null || v.trim().isEmpty)
                ? 'enter the daemon host'
                : null,
          ),
          const SizedBox(height: 12),
          TextFormField(
            controller: _portController,
            enabled: !_busy,
            keyboardType: TextInputType.number,
            style: CyberpunkTypography.bodyLarge.copyWith(
              color: CyberpunkColors.active.textPrimary,
            ),
            decoration: _fieldDecoration('daemon port', '8081'),
            validator: (v) {
              final p = int.tryParse((v ?? '').trim());
              if (p == null || p < 1 || p > 65535) {
                return 'enter a port between 1 and 65535';
              }
              return null;
            },
          ),
          const SizedBox(height: 12),
          TextFormField(
            controller: _codeController,
            enabled: !_busy,
            autofocus: true,
            style: CyberpunkTypography.bodyLarge.copyWith(
              color: CyberpunkColors.active.textPrimary,
              letterSpacing: 2,
            ),
            decoration: _fieldDecoration(
              'pairing code',
              'xxxx-xxxx-xxxx',
            ).copyWith(errorText: _error),
            validator: (v) => (v == null || v.trim().isEmpty)
                ? 'enter the pairing code'
                : null,
            onFieldSubmitted: (_) => _submit(),
          ),
          const SizedBox(height: 16),
          FilledButton(
            onPressed: _busy ? null : _submit,
            style: FilledButton.styleFrom(
              backgroundColor: CyberpunkColors.orangePrimary,
            ),
            child: _busy
                ? const SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : Text(
                    'pair',
                    style: CyberpunkTypography.bodyMedium.copyWith(
                      color: CyberpunkColors.black,
                    ),
                  ),
          ),
        ],
      ),
    );
  }

  Widget _buildConfirm(String fingerprint) {
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'confirm daemon certificate',
          style: CyberpunkTypography.headlineMedium.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        ),
        const SizedBox(height: 8),
        Text(
          'compare this sha-256 fingerprint with the daemon console before '
          'continuing. if it does not match, cancel.',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.active.textMuted,
          ),
        ),
        const SizedBox(height: 16),
        Text(
          '$_pendingHost:$_pendingPort',
          style: CyberpunkTypography.bodyLarge.copyWith(
            color: CyberpunkColors.active.textPrimary,
          ),
        ),
        const SizedBox(height: 8),
        Text(
          fingerprint,
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.active.textPrimary,
            letterSpacing: 1,
          ),
        ),
        const SizedBox(height: 8),
        Text(
          'sha-256 of the daemon tls certificate',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.active.textMuted,
          ),
        ),
        if (_error != null) ...[
          const SizedBox(height: 12),
          Text(
            _error!,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ],
        const SizedBox(height: 16),
        FilledButton(
          onPressed: _busy ? null : _confirmFingerprint,
          style: FilledButton.styleFrom(
            backgroundColor: CyberpunkColors.orangePrimary,
          ),
          child: _busy
              ? const SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(strokeWidth: 2),
                )
              : Text(
                  'confirm',
                  style: CyberpunkTypography.bodyMedium.copyWith(
                    color: CyberpunkColors.black,
                  ),
                ),
        ),
        const SizedBox(height: 8),
        TextButton(
          onPressed: _busy ? null : _cancelFingerprint,
          child: Text(
            'cancel',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.active.textMuted,
            ),
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final pending = _pendingFingerprint;
    return Scaffold(
      backgroundColor: CyberpunkColors.black,
      body: Center(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 480),
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: pending == null ? _buildForm() : _buildConfirm(pending),
          ),
        ),
      ),
    );
  }
}
