import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/gui_section.dart';
import '../../../models/api_models.dart' show Session;
import '../../../providers/acp_status_provider.dart';
import '../../../providers/providers.dart';
import '../../../providers/status_message_provider.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/status_bar.dart' show sessionBranchProvider;

/// GUI-C2: frozen footer height.
const double kFooterHeight = 32;

/// Footer state/turn summary derived from the active session's chat state
/// (#348).
///
/// State: `waiting` while a confirmation is pending, `working` while a turn
/// is loaded/processing/pending, otherwise `idle`.
///
/// Turn: distinct turn identities the chat state knows about - the distinct
/// non-empty `turn_id`s across loaded messages (plus any in-flight
/// [ChatState.pendingTurns] keys). History rows predating turn ids carry an
/// empty `turnId` and contribute nothing, so a legacy session reads `turn 0`
/// rather than a fabricated count.
({String state, int turn}) footerTurnSummary(ChatState chat) {
  final turnIds = <String>{
    for (final message in chat.messages)
      if (message.turnId.isNotEmpty) message.turnId,
    for (final id in chat.pendingTurns.keys)
      if (id.isNotEmpty) id,
  };
  final working =
      chat.isLoading || chat.isAgentProcessing || chat.pendingTurns.isNotEmpty;
  final state = chat.pendingConfirmation != null
      ? 'waiting'
      : (working ? 'working' : 'idle');
  return (state: state, turn: turnIds.length);
}

/// Three-zone status footer: state | hint | chips.
///
/// Width discipline (the reason for this widget's shape): the hint zone is the
/// only flexible child, so a narrow window truncates the hint and NEVER the
/// chips. Chips carry the numbers an operator reads at a glance (verbosity,
/// acp live count, branch, pending changes), so they keep intrinsic width and
/// the hint ellipsises first.
class GuiFooter extends ConsumerWidget {
  const GuiFooter({
    super.key,
    required this.section,
    this.session,
    this.state = 'idle',
    this.turn = 0,
  });

  /// Drives the per-section keybind hint.
  final GuiSection section;

  /// Session the chips describe; null hides the session-scoped chips.
  final Session? session;

  /// Turn state word — `idle`, `working`, `waiting`.
  final String state;

  /// Turn counter shown next to [state].
  final int turn;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final verbosity = ref.watch(verbosityProvider);
    // Transient status messages (showStatusMessage: verbosity/steer/tts/stop
    // feedback, create failures) surface in the footer's hint zone — the rail
    // shell no longer mounts the legacy StatusBar, and the chat composer's
    // TransientStatusLine is not visible on the other sections.
    final transient = ref.watch(statusMessageProvider);
    final hasTransient = transient != null && transient.isNotEmpty;
    final sessionId = session?.id;
    final sessionOpen = sessionId != null && sessionId.isNotEmpty;

    return Container(
      key: const ValueKey('gui-footer'),
      height: kFooterHeight,
      decoration: BoxDecoration(
        // Owner ruling 2026-12-25: whole-app gui-bg.png background — the
        // footer is transparent over the shell-level BackgroundImage.
        border: Border(top: BorderSide(color: palette.border)),
      ),
      padding: const EdgeInsets.symmetric(horizontal: 10),
      child: Row(
        children: [
          // Zone 1 — state.
          Text(
            '$state · turn $turn',
            key: const ValueKey('footer-state'),
            style: _base(palette).copyWith(color: palette.textPrimary),
          ),
          const SizedBox(width: 10),
          Text('·', style: _base(palette).copyWith(color: palette.textMuted)),
          const SizedBox(width: 10),
          // Zone 2 — hint (or the transient status message, which takes over
          // the zone until it auto-clears). Tight fit: this is the zone that
          // gives way.
          Flexible(
            fit: FlexFit.tight,
            child: Text(
              // Total over GuiSection.values — every section has a hint.
              hasTransient ? transient.toLowerCase() : kSectionHints[section]!,
              key: const ValueKey('footer-hint'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: _base(palette).copyWith(
                color: hasTransient ? palette.textPrimary : palette.textMuted,
              ),
            ),
          ),
          const SizedBox(width: 10),
          // Zone 3 — chips. Intrinsic width, never squeezed.
          Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              _FooterChip(
                key: const ValueKey('footer-chip-verbosity'),
                text: 'verbosity ${VerbosityLevel.name(verbosity)}',
                color: palette.textMuted,
              ),
              // Session-scoped chips: the footer describes the open session, so
              // it stays quiet (and network-free) until one is active. The
              // always-on daemon-wide counters remain the status bar's job.
              // ignore: prefer_const_constructors
              if (sessionOpen) _AcpChip(),
              if (sessionOpen) _BranchChip(sessionId: sessionId),
              _ChangesChip(sessionId: sessionId),
            ],
          ),
        ],
      ),
    );
  }

  TextStyle _base(AppPalette palette) => CyberpunkTypography.bodySmall.copyWith(
    fontSize: 11,
    color: palette.textMuted,
  );
}

/// Live acp agent count, when acp is enabled and has a live leg.
///
/// Built only while a session is open (the footer's chips describe the open
/// session), which also keeps the daemon fetch out of hermetic widget tests
/// that mount the shell with no session.
class _AcpChip extends ConsumerWidget {
  const _AcpChip();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final acp = ref.watch(acpStatusProvider).valueOrNull;
    if (acp == null || !acp.enabled || acp.liveCount <= 0) {
      return const SizedBox.shrink();
    }
    return _FooterChip(
      key: const ValueKey('footer-chip-acp'),
      text: 'acp ${acp.liveCount}',
      color: CyberpunkColors.active.secondary,
    );
  }
}

/// Active branch of the session, when one is checked out.
class _BranchChip extends ConsumerWidget {
  const _BranchChip({required this.sessionId});

  final String sessionId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final branch = ref.watch(sessionBranchProvider(sessionId)).valueOrNull;
    if (branch == null || branch.isEmpty) return const SizedBox.shrink();
    return _FooterChip(
      key: const ValueKey('footer-chip-branch'),
      text: 'branch ${branch.toLowerCase()}',
      color: CyberpunkColors.active.textMuted,
    );
  }
}

/// Pending-changes chip. GUI-C3/R3: zero reads `secondary` (positive), a
/// non-zero count reads `warning`. Never `info`.
class _ChangesChip extends ConsumerWidget {
  const _ChangesChip({this.sessionId});

  final String? sessionId;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final id = sessionId ?? '';
    final pending = id.isEmpty
        ? 0
        : (ref.watch(sessionPendingChangesProvider(id)).valueOrNull ?? 0);
    return _FooterChip(
      key: const ValueKey('footer-chip-changes'),
      text: '$pending changes',
      color: pending > 0 ? palette.warning : palette.secondary,
    );
  }
}

/// One chip: `surfaceAlt` pill, 1px border, lowercase text.
class _FooterChip extends StatelessWidget {
  const _FooterChip({super.key, required this.text, required this.color});

  final String text;
  final Color color;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      margin: const EdgeInsets.only(left: 6),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        text,
        maxLines: 1,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontSize: 10,
          height: 1.2,
        ),
      ),
    );
  }
}
