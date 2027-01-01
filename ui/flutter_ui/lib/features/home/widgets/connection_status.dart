// Connection status indicator and the connection status window.
//
// The status window is state-aware: it shows one of three views chosen from
// the live connection state (disconnected / connecting / connected) with the
// actions that make sense for that state. The legacy
// [ConnectionDetailsDialog] stays for the status-bar widget and its pin.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/command_menu.dart';

/// Dialog showing connection details (host, port, cert, uptime, version).
///
/// Legacy read-only details dialog kept for the status bar's connection
/// toggle and its copy-on-tap pins. New entry points open
/// [ConnectionStatusDialog] instead.
class ConnectionDetailsDialog extends ConsumerWidget {
  final ConnectionDetails? details;

  const ConnectionDetailsDialog({super.key, required this.details});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final rows = details?.dialogRows ?? [];

    return AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'connection details',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: rows.map((row) {
            final value = details != null
                ? details!.rowValue(row.label)
                : row.value;
            return Padding(
              padding: const EdgeInsets.symmetric(vertical: 2),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  SizedBox(
                    width: 90,
                    child: Text(
                      '${row.label}:',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.active.textMuted,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ),
                  Expanded(
                    child: Semantics(
                      button: true,
                      label: 'copy ${row.label}',
                      value: value,
                      onTap: () {
                        Clipboard.setData(ClipboardData(text: value));
                      },
                      child: ExcludeSemantics(
                        child: FocusableActionDetector(
                          mouseCursor: SystemMouseCursors.click,
                          actions: <Type, Action<Intent>>{
                            ActivateIntent: CallbackAction<ActivateIntent>(
                              onInvoke: (_) {
                                Clipboard.setData(ClipboardData(text: value));
                                return null;
                              },
                            ),
                          },
                          child: GestureDetector(
                            key: ValueKey('connection-value-${row.label}'),
                            onLongPress: () {
                              Clipboard.setData(ClipboardData(text: value));
                            },
                            child: Text(
                              value,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: CyberpunkColors.active.textPrimary,
                                fontFamily: 'SourceCodePro',
                              ),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ],
              ),
            );
          }).toList(),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: Text(
            'close',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      ],
    );
  }
}

/// Subtle "reconnecting" chip for the connection indicator.
///
/// Shown while the SDK's retry interceptor is absorbing a 429/502/503/504
/// from the daemon ("daemon is busy" family) so the user sees that the client
/// is retrying in the background instead of a rate-limit error. Renders
/// nothing when idle, so it can sit in the indicator unconditionally and
/// clears itself the moment the retry chain ends.
class ReconnectingIndicator extends ConsumerWidget {
  const ReconnectingIndicator({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final state = ref.watch(reconnectStateProvider);
    // Listen to the notifier directly: watching a notifying provider here
    // would rebuild the SDK client that owns the interceptor.
    return ListenableBuilder(
      listenable: state,
      builder: (context, _) {
        if (!state.isReconnecting) return const SizedBox.shrink();
        return Padding(
          key: const ValueKey('connection-reconnecting'),
          padding: const EdgeInsets.only(left: 6),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              SizedBox(
                width: 9,
                height: 9,
                child: CircularProgressIndicator(
                  strokeWidth: 1.4,
                  valueColor: AlwaysStoppedAnimation<Color>(
                    CyberpunkColors.orangePrimary,
                  ),
                ),
              ),
              const SizedBox(width: 4),
              Text(
                'reconnecting',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.orangePrimary,
                  fontFamily: 'SourceCodePro',
                  fontSize: 10,
                ),
              ),
            ],
          ),
        );
      },
    );
  }
}

/// Connection status dot - small indicator in toolbar.
/// Tapping opens a popup menu with details, disconnect/reconnect actions.
class ConnectionStatusButton extends ConsumerWidget {
  const ConnectionStatusButton({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final connected = ref.watch(connectionStateProvider);
    final isConnecting = ref.watch(isConnectingProvider);
    final statusText = ref.watch(connectionStatusProvider);
    final statusColor = ref.watch(connectionColorProvider);
    final details = ref.watch(connectionDetailsProvider);
    final summary = details?.summary;

    final options = <MeeptMenuOption<String>>[
      if (connected)
        const MeeptMenuOption<String>(value: 'details', label: 'details'),
      if (connected)
        const MeeptMenuOption<String>(value: 'disconnect', label: 'disconnect'),
      if (!connected)
        const MeeptMenuOption<String>(value: 'reconnect', label: 'reconnect'),
    ];

    return MeeptMenuButton<String>(
      tooltip: 'connection',
      header: summary,
      options: options,
      onSelected: (value) {
        if (value == 'details') {
          showDialog(
            context: context,
            builder: (_) => const ConnectionStatusDialog(),
          );
        } else if (value == 'disconnect') {
          ref.read(websocketProvider).pause();
        } else if (value == 'reconnect') {
          ref.read(websocketProvider).retryNow();
        }
      },
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 8,
            height: 8,
            decoration: BoxDecoration(
              color: isConnecting
                  ? CyberpunkColors.orangePrimary
                  : connected
                  ? CyberpunkColors.greenSuccess
                  : CyberpunkColors.redAlert,
              shape: BoxShape.circle,
            ),
          ),
          const SizedBox(width: 6),
          Text(
            statusText,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: statusColor == 'green'
                  ? CyberpunkColors.greenSuccess
                  : statusColor == 'orange'
                  ? CyberpunkColors.orangePrimary
                  : CyberpunkColors.redAlert,
              fontFamily: 'SourceCodePro',
              fontSize: 10,
            ),
          ),
          // Rate-limit absorb: visible only while a 429/busy response is
          // being retried in the background; clears itself on success.
          // ignore: prefer_const_constructors
          ReconnectingIndicator(),
        ],
      ),
    );
  }
}

/// Connection status window: one dialog with three state-driven views.
///
/// * disconnected - brief information about the prior connection attempts
///   (address, failure count, last attempt time, last failure detail) and a
///   connect action.
/// * connecting - what the client is attempting right now: target address,
///   attempt number, next retry countdown, last failure detail, and a retry
///   action that resets the backoff.
/// * connected - daemon address, live connection duration, basic daemon
///   service info (state, pid, uptime, version, tls), every configured MCP
///   server with its runtime state, a pairing section that mints a
///   single-use code for another client, and a disconnect action.
class ConnectionStatusDialog extends ConsumerStatefulWidget {
  const ConnectionStatusDialog({super.key});

  @override
  ConsumerState<ConnectionStatusDialog> createState() =>
      _ConnectionStatusDialogState();
}

class _ConnectionStatusDialogState
    extends ConsumerState<ConnectionStatusDialog> {
  Timer? _tick;
  Timer? _mcpPoll;
  bool _mcpLoading = false;
  bool _mcpFetched = false;
  String? _mcpError;
  List<Map<String, dynamic>> _mcpServers = const <Map<String, dynamic>>[];

  // Pairing code state. Local to the dialog: reopening starts fresh.
  bool _pairBusy = false;
  String? _pairCode;
  String _pairExpiry = '';
  String _pairUrl = '';
  String _pairFingerprint = '';
  String? _pairError;
  bool _pairCopied = false;

  @override
  void initState() {
    super.initState();
    // One 1 s ticker drives the live duration and the retry countdown.
    _tick = Timer.periodic(const Duration(seconds: 1), (_) {
      if (!mounted) return;
      if (ref.read(connectionStateProvider) || ref.read(isConnectingProvider)) {
        setState(() {});
      }
    });
    _mcpPoll = Timer.periodic(const Duration(seconds: 5), (_) {
      if (!mounted) return;
      if (ref.read(connectionStateProvider)) _loadMcpServers();
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      if (ref.read(connectionStateProvider)) _loadMcpServers();
    });
  }

  @override
  void dispose() {
    _tick?.cancel();
    _mcpPoll?.cancel();
    super.dispose();
  }

  Future<void> _loadMcpServers() async {
    if (_mcpLoading) return;
    _mcpLoading = true;
    try {
      final servers = await ref.read(sdkClientProvider).listMcpServers();
      if (!mounted) return;
      setState(() {
        _mcpServers = servers;
        _mcpError = null;
        _mcpFetched = true;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _mcpError = _friendlyConnectionError(e);
        _mcpFetched = true;
      });
    } finally {
      _mcpLoading = false;
    }
  }

  Future<void> _generatePairCode() async {
    if (_pairBusy) return;
    setState(() {
      _pairBusy = true;
      _pairError = null;
      _pairCopied = false;
    });
    try {
      final result = await ref.read(sdkClientProvider).setupPairCode();
      if (!mounted) return;
      setState(() {
        _pairBusy = false;
        _pairCode = (result['code'] ?? '').toString();
        _pairExpiry = (result['expires_at'] ?? '').toString();
        _pairUrl = (result['url'] ?? '').toString();
        _pairFingerprint = (result['tls_fingerprint'] ?? '').toString();
        _pairError = null;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _pairBusy = false;
        _pairCode = null;
        _pairExpiry = '';
        _pairUrl = '';
        _pairFingerprint = '';
        _pairError = _friendlyConnectionError(e);
      });
    }
  }

  void _copyPairCode() {
    final code = _pairCode;
    if (code == null || code.isEmpty) return;
    Clipboard.setData(ClipboardData(text: code));
    setState(() => _pairCopied = true);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final connected = ref.watch(connectionStateProvider);
    final connecting = ref.watch(isConnectingProvider);
    final state = connecting
        ? 'connecting'
        : (connected ? 'connected' : 'disconnected');

    // The connected view needs the MCP list: load it as soon as the dialog
    // is (or becomes) connected.
    if (connected && !connecting && !_mcpFetched && !_mcpLoading) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _loadMcpServers();
      });
    }

    return AlertDialog(
      key: const ValueKey('connection-status-dialog'),
      backgroundColor: palette.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(10),
        side: BorderSide(color: palette.border),
      ),
      title: Row(
        children: [
          Text(
            'connection',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: palette.primary,
            ),
          ),
          const SizedBox(width: 10),
          _stateChip(state),
        ],
      ),
      content: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 480),
        child: SingleChildScrollView(
          child: switch (state) {
            'connecting' => _connectingView(palette),
            'connected' => _connectedView(palette),
            _ => _disconnectedView(palette),
          },
        ),
      ),
      actions: switch (state) {
        'connecting' => <Widget>[
          _actionButton(
            key: const ValueKey('connection-close-button'),
            label: 'close',
            color: palette.textMuted,
            onPressed: () => Navigator.of(context).pop(),
          ),
          _actionButton(
            key: const ValueKey('connection-retry-button'),
            label: 'retry',
            color: palette.primary,
            onPressed: () => ref.read(websocketProvider).retryNow(),
          ),
        ],
        'connected' => <Widget>[
          _actionButton(
            key: const ValueKey('connection-close-button'),
            label: 'close',
            color: palette.textMuted,
            onPressed: () => Navigator.of(context).pop(),
          ),
          _actionButton(
            key: const ValueKey('connection-disconnect-button'),
            label: 'disconnect',
            color: palette.error,
            onPressed: () => ref.read(websocketProvider).pause(),
          ),
        ],
        _ => <Widget>[
          _actionButton(
            key: const ValueKey('connection-close-button'),
            label: 'close',
            color: palette.textMuted,
            onPressed: () => Navigator.of(context).pop(),
          ),
          _actionButton(
            key: const ValueKey('connection-connect-button'),
            label: 'connect',
            color: palette.secondary,
            onPressed: () => ref.read(websocketProvider).retryNow(),
          ),
        ],
      },
    );
  }

  // ===== Views =====

  Widget _disconnectedView(AppPalette palette) {
    final ws = ref.watch(websocketProvider);
    final errorTag = ref.watch(connectionErrorProvider);
    final errorDetail = ref.watch(connectionErrorDetailProvider);
    final lastFailure = (errorDetail ?? ws.lastConnectError ?? '').trim();
    final attempts = ws.connectAttempts;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        _stateLine(palette.error, 'disconnected'),
        const SizedBox(height: 12),
        _sectionTitle(palette, 'connection attempts'),
        _kv(palette, 'address', 'wss://${ws.host}:${ws.port}'),
        _kv(
          palette,
          'attempts',
          attempts == 0 ? 'none yet' : '$attempts failed',
          valueKey: 'connection-detail-attempts',
        ),
        _kv(
          palette,
          'last attempt',
          _formatWhen(ws.lastAttemptAt),
          valueKey: 'connection-detail-last-attempt',
        ),
        if (errorTag != null) _kv(palette, 'diagnosis', errorTag),
        _kv(
          palette,
          'last failure',
          lastFailure.isEmpty ? 'no failure recorded' : lastFailure,
          valueKey: 'connection-detail-last-failure',
        ),
        const SizedBox(height: 10),
        Text(
          'the daemon is not reachable right now. connect tries again '
          'immediately.',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
          ),
        ),
      ],
    );
  }

  Widget _connectingView(AppPalette palette) {
    final ws = ref.watch(websocketProvider);
    final errorTag = ref.watch(connectionErrorProvider);
    final errorDetail = ref.watch(connectionErrorDetailProvider);
    final lastFailure = (errorDetail ?? ws.lastConnectError ?? '').trim();
    final attempts = ws.connectAttempts;
    final next = ws.nextRetryAt;
    final String nextText;
    if (next == null) {
      nextText = 'attempting now';
    } else {
      final secs = next.difference(DateTime.now()).inSeconds;
      nextText = 'in ${secs < 0 ? 0 : secs}s';
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Row(
          children: [
            SizedBox(
              width: 12,
              height: 12,
              child: CircularProgressIndicator(
                strokeWidth: 1.6,
                valueColor: AlwaysStoppedAnimation<Color>(palette.warning),
              ),
            ),
            const SizedBox(width: 8),
            Text(
              errorTag == null ? 'connecting...' : 'connecting... ($errorTag)',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.warning,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ],
        ),
        const SizedBox(height: 12),
        _sectionTitle(palette, 'attempting'),
        _kv(palette, 'address', 'wss://${ws.host}:${ws.port}'),
        _kv(
          palette,
          'attempt',
          '#${attempts + 1}',
          valueKey: 'connection-detail-attempt',
        ),
        _kv(
          palette,
          'next retry',
          nextText,
          valueKey: 'connection-detail-next-retry',
        ),
        _kv(
          palette,
          'last attempt',
          _formatWhen(ws.lastAttemptAt),
          valueKey: 'connection-detail-last-attempt',
        ),
        _kv(
          palette,
          'last failure',
          lastFailure.isEmpty ? 'none yet' : lastFailure,
          valueKey: 'connection-detail-last-failure',
        ),
        const SizedBox(height: 10),
        Text(
          'retry resets the backoff and tries again right away.',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
          ),
        ),
      ],
    );
  }

  Widget _connectedView(AppPalette palette) {
    final ws = ref.watch(websocketProvider);
    final details = ref.watch(connectionDetailsProvider);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        _stateLine(palette.secondary, 'connected'),
        const SizedBox(height: 12),
        _sectionTitle(palette, 'daemon'),
        _kv(
          palette,
          'address',
          'wss://${ws.host}:${ws.port}',
          valueKey: 'connection-detail-address',
        ),
        _kv(
          palette,
          'duration',
          details?.duration ?? ws.connectionDuration,
          valueKey: 'connection-detail-duration',
        ),
        if (details != null && details.state != 'unknown')
          _kv(palette, 'daemon state', details.state),
        if (details?.pid != null) _kv(palette, 'pid', '${details!.pid}'),
        if (details?.uptime != null) _kv(palette, 'uptime', details!.uptime!),
        if (details?.version != null)
          _kv(palette, 'version', details!.version!),
        _kv(palette, 'tls', 'yes (pinned certificate)'),
        if (details?.certFingerprint != null)
          _kv(palette, 'certificate', details!.certFingerprint!),
        const SizedBox(height: 12),
        Row(
          children: [
            Expanded(child: _sectionTitle(palette, 'mcp servers')),
            TextButton(
              key: const ValueKey('connection-mcp-refresh'),
              onPressed: _loadMcpServers,
              child: Text(
                'refresh',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.primary,
                ),
              ),
            ),
          ],
        ),
        _mcpSection(palette),
        const SizedBox(height: 12),
        _sectionTitle(palette, 'pair another client'),
        _pairSection(palette),
      ],
    );
  }

  // ===== Pairing section =====

  Widget _pairSection(AppPalette palette) {
    final code = _pairCode ?? '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'another client enters this code during pairing. codes are '
          'single-use and short-lived.',
          key: const ValueKey('connection-pair-help'),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
          ),
        ),
        const SizedBox(height: 4),
        Tooltip(
          message: 'generate a single-use pairing code for another client',
          child: TextButton(
            key: const ValueKey('connection-pair-generate'),
            onPressed: _pairBusy ? null : _generatePairCode,
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (_pairBusy)
                  Padding(
                    key: const ValueKey('connection-pair-busy'),
                    padding: const EdgeInsets.only(right: 6),
                    child: SizedBox(
                      width: 10,
                      height: 10,
                      child: CircularProgressIndicator(
                        strokeWidth: 1.4,
                        valueColor: AlwaysStoppedAnimation<Color>(
                          palette.primary,
                        ),
                      ),
                    ),
                  ),
                Text(
                  'generate pairing code',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: _pairBusy ? palette.textMuted : palette.primary,
                  ),
                ),
              ],
            ),
          ),
        ),
        if (code.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  code,
                  key: const ValueKey('connection-pair-code'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textPrimary,
                    fontFamily: 'SourceCodePro',
                    fontSize: 16,
                    letterSpacing: 1.5,
                  ),
                ),
                if (_pairExpiry.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(top: 2),
                    child: Text(
                      'expires at ${_formatPairExpiry(_pairExpiry)}',
                      key: const ValueKey('connection-pair-expiry'),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ),
                if (_pairUrl.isNotEmpty) _kv(palette, 'url', _pairUrl),
                if (_pairFingerprint.isNotEmpty)
                  _kv(palette, 'tls fingerprint', _pairFingerprint),
                Tooltip(
                  message: 'copy the pairing code to the clipboard',
                  child: TextButton(
                    key: const ValueKey('connection-pair-copy'),
                    onPressed: _copyPairCode,
                    child: Text(
                      _pairCopied ? 'copied' : 'copy code',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.primary,
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),
        if (_pairError != null)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Text(
              'pairing code failed: $_pairError',
              key: const ValueKey('connection-pair-error'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.error,
              ),
            ),
          ),
      ],
    );
  }

  /// Format an RFC3339 expiry as local HH:MM; unparsable values fall back to
  /// the raw string so the user still sees what the daemon sent.
  static String _formatPairExpiry(String raw) {
    final parsed = DateTime.tryParse(raw);
    if (parsed == null) return raw;
    final local = parsed.toLocal();
    final hh = local.hour.toString().padLeft(2, '0');
    final mm = local.minute.toString().padLeft(2, '0');
    return '$hh:$mm';
  }

  // ===== MCP servers section =====

  Widget _mcpSection(AppPalette palette) {
    if (!_mcpFetched && _mcpLoading) {
      return Row(
        key: const ValueKey('connection-mcp-loading'),
        children: [
          SizedBox(
            width: 10,
            height: 10,
            child: CircularProgressIndicator(
              strokeWidth: 1.4,
              valueColor: AlwaysStoppedAnimation<Color>(palette.textMuted),
            ),
          ),
          const SizedBox(width: 8),
          Text(
            'loading mcp servers...',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
            ),
          ),
        ],
      );
    }
    if (_mcpError != null && _mcpServers.isEmpty) {
      return Text(
        'mcp servers unavailable: $_mcpError',
        key: const ValueKey('connection-mcp-error'),
        style: CyberpunkTypography.bodySmall.copyWith(color: palette.error),
      );
    }
    if (_mcpServers.isEmpty) {
      return Text(
        'no mcp servers configured',
        key: const ValueKey('connection-mcp-empty'),
        style: CyberpunkTypography.bodySmall.copyWith(color: palette.textMuted),
      );
    }
    final active = _mcpServers.where(_isMcpActive).length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'mcp servers: ${_mcpServers.length} ($active active)',
          key: const ValueKey('connection-mcp-count'),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
          ),
        ),
        if (_mcpError != null)
          Padding(
            padding: const EdgeInsets.only(top: 2),
            child: Text(
              'refresh failed: $_mcpError',
              key: const ValueKey('connection-mcp-error'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.warning,
              ),
            ),
          ),
        const SizedBox(height: 4),
        ..._mcpServers.map((entry) => _mcpRow(palette, entry)),
      ],
    );
  }

  bool _isMcpActive(Map<String, dynamic> entry) {
    final stats = entry['stats'];
    if (stats is! Map) return false;
    return stats['state'] == 'active';
  }

  Widget _mcpRow(AppPalette palette, Map<String, dynamic> entry) {
    final configRaw = entry['config'];
    final config = configRaw is Map
        ? Map<String, dynamic>.from(configRaw)
        : <String, dynamic>{};
    final statsRaw = entry['stats'];
    final stats = statsRaw is Map
        ? Map<String, dynamic>.from(statsRaw)
        : <String, dynamic>{};
    final name = (config['name'] ?? '').toString();
    final enabled = config['enabled'] != false;
    final state = (stats['state'] ?? (enabled ? 'inactive' : 'disabled'))
        .toString();
    final errorsRaw = stats['errors'];
    final errors = errorsRaw is num ? errorsRaw.toInt() : 0;
    final Color stateColor = switch (state) {
      'active' => palette.secondary,
      'error' => palette.error,
      _ => palette.textMuted,
    };
    return Padding(
      key: ValueKey('connection-mcp-row-$name'),
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            enabled ? '●' : '○',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: enabled ? palette.textPrimary : palette.textMuted,
              fontFamily: 'SourceCodePro',
            ),
          ),
          const SizedBox(width: 6),
          SizedBox(
            width: 150,
            child: Text(
              name,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ),
          const SizedBox(width: 8),
          Text(
            state,
            style: CyberpunkTypography.bodySmall.copyWith(color: stateColor),
          ),
          if (errors > 0)
            Text(
              ' · $errors errors',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.error,
              ),
            ),
        ],
      ),
    );
  }

  // ===== Small building blocks =====

  Widget _stateChip(String state) {
    final palette = CyberpunkColors.active;
    final Color color = switch (state) {
      'connected' => palette.secondary,
      'connecting' => palette.warning,
      _ => palette.error,
    };
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        border: Border.all(color: color),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        state,
        key: const ValueKey('connection-state-chip'),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontFamily: 'SourceCodePro',
          fontSize: 10,
        ),
      ),
    );
  }

  Widget _stateLine(Color color, String word) {
    return Row(
      children: [
        Container(
          width: 8,
          height: 8,
          decoration: BoxDecoration(color: color, shape: BoxShape.circle),
        ),
        const SizedBox(width: 6),
        Text(
          word,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: color,
            fontFamily: 'SourceCodePro',
          ),
        ),
      ],
    );
  }

  Widget _sectionTitle(AppPalette palette, String title) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Text(
        title,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.primary,
          fontSize: 11,
        ),
      ),
    );
  }

  Widget _kv(
    AppPalette palette,
    String label,
    String value, {
    String? valueKey,
  }) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 110,
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ),
          Expanded(
            child: Text(
              value,
              key: valueKey == null ? null : ValueKey(valueKey),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _actionButton({
    Key? key,
    required String label,
    required Color color,
    required VoidCallback onPressed,
  }) {
    return TextButton(
      key: key,
      onPressed: onPressed,
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(color: color),
      ),
    );
  }

  static String _formatWhen(DateTime? when) {
    if (when == null) return 'none yet';
    final local = when.toLocal();
    final hh = local.hour.toString().padLeft(2, '0');
    final mm = local.minute.toString().padLeft(2, '0');
    final ss = local.second.toString().padLeft(2, '0');
    return '$hh:$mm:$ss';
  }

  static String _friendlyConnectionError(Object error) {
    final text = error.toString();
    const prefix = 'SdkApiException: ';
    return text.startsWith(prefix) ? text.substring(prefix.length) : text;
  }
}

/// Open the connection status window for the current connection.
///
/// Wraps [ConnectionStatusDialog] so a shell chrome widget (for example the
/// top bar connection chip) can open it from a tap handler.
void showConnectionStatus(BuildContext context) {
  showDialog(context: context, builder: (_) => const ConnectionStatusDialog());
}
