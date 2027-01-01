// Connection status indicator and its details dialog.
//
// Lifted verbatim from `features/home/home_screen.dart` (leaf 01-03 of the
// 20261219-gui-rail-shell tree) so the legacy shell can be deleted without
// losing behaviour. `_ConnectionDot` became [ConnectionStatusButton] and
// `_ConnectionDetailsDialog` became [ConnectionDetailsDialog]; the popup menu
// items (details / disconnect / reconnect) are unchanged.
import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// Dialog showing connection details (host, port, cert, uptime, version).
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

    final items = <PopupMenuEntry<String>>[
      if (summary != null)
        PopupMenuItem<String>(
          enabled: false,
          child: Text(
            summary,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.active.textMuted,
            ),
          ),
        ),
      if (summary != null) const PopupMenuDivider(),
      if (connected)
        const PopupMenuItem<String>(value: 'details', child: Text('details')),
      if (connected)
        const PopupMenuItem<String>(
          value: 'disconnect',
          child: Text('disconnect'),
        ),
      if (!connected)
        const PopupMenuItem<String>(
          value: 'reconnect',
          child: Text('reconnect'),
        ),
    ];

    return PopupMenuButton<String>(
      onSelected: (value) {
        if (value == 'details') {
          final details = ref.read(connectionDetailsProvider);
          showDialog(
            context: context,
            builder: (_) => ConnectionDetailsDialog(details: details),
          );
        } else if (value == 'disconnect') {
          ref.read(websocketProvider).pause();
        } else if (value == 'reconnect') {
          ref.read(websocketProvider).connect();
        }
      },
      itemBuilder: (context) => items,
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

/// Open the connection details dialog for the current connection.
///
/// Wraps [ConnectionDetailsDialog] with the provider read so a shell chrome
/// widget (e.g. a top bar connection chip) can open the details from a tap
/// handler without mounting the whole [ConnectionStatusButton].
void showConnectionStatus(BuildContext context) {
  final details = ProviderScope.containerOf(
    context,
    listen: false,
  ).read(connectionDetailsProvider);
  showDialog(
    context: context,
    builder: (_) => ConnectionDetailsDialog(details: details),
  );
}
