import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/gui_section.dart';
import '../../models/api_models.dart';
import '../../providers/providers.dart';
import '../../providers/status_message_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../agents/agents_surface.dart';
import '../automations/automations_tab.dart' as automations;
import '../chat/chat_tab.dart';
import '../overwatch/overwatch_tab.dart';
import '../plans/plans_tab.dart';
import '../queue/queue_tab.dart' as queue;
import '../tasks/tasks_section.dart';

/// Section body router — the single place a [GuiSection] turns into a body.
///
/// Leaf 01-02 of the 20261219-gui-rail-shell tree: the shell owns the chrome
/// and the route, and this widget only answers "what fills the centre pane for
/// this section". The switch is exhaustive and ordered like
/// [GuiSection.values] — adding a section must fail to compile here rather
/// than fall through to a `default:` body.
class SectionContent extends ConsumerWidget {
  final GuiSection section;
  final Session? activeSession;

  const SectionContent({super.key, required this.section, this.activeSession});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    switch (section) {
      case GuiSection.chat:
        // When no session is active yet (e.g. before auto-create completes or
        // if it failed), render a placeholder instead of fabricating a
        // 'default' session ID that would 404 on every API call. [ChatTab]
        // only ever receives a real server-side id.
        final session = activeSession;
        if (session == null) {
          return const _NoSessionPlaceholder();
        }
        return ChatTab(sessionId: session.id);
      // GuiSection's retired sessions member (stages 6-8, 2026-12-27): the
      // sessions TAB is
      // retired — chat IS the sessions home, `/sessions` redirects to the
      // chat shell with the column open, and the enum no longer carries a
      // `sessions` member. No case here any more.
      case GuiSection.plans:
        return const PlansTab();
      case GuiSection.tasks:
        // Owner-decided 302 tree-outline surface (the retired drawer Tasks
        // tab's replacement): full-width tree + inspector, project-scoped.
        return const TasksSection();
      case GuiSection.agents:
        return const AgentsSurface();
      case GuiSection.overwatch:
        return const OverwatchTab();
      case GuiSection.queue:
        return const queue.QueueTab();
      case GuiSection.automations:
        return const automations.AutomationsTab();
    }
  }
}

/// Rendered in the chat section when no session is active.  Avoids fabricating
/// a `'default'` session ID just to give [ChatTab] a non-null string, which
/// would otherwise cause noise from `GET /sessions/default/messages` 404s.
///
/// The placeholder is itself the entry point for session creation from the
/// chat section: tapping the action text calls [SessionNotifier.createSession]
/// directly (mirroring `SessionsList._createQuickSession`) so the user never
/// has to leave the chat section to recover from "no session".
class _NoSessionPlaceholder extends ConsumerStatefulWidget {
  const _NoSessionPlaceholder();

  @override
  ConsumerState<_NoSessionPlaceholder> createState() =>
      _NoSessionPlaceholderState();
}

class _NoSessionPlaceholderState extends ConsumerState<_NoSessionPlaceholder> {
  bool _creating = false;

  Future<void> _createSession() async {
    if (_creating) return;
    setState(() => _creating = true);
    final notifier = ref.read(sessionProvider.notifier);
    final session = await notifier.createSession('new session');
    if (!mounted) {
      // Widget disposed while the RPC was in flight; nothing to update.
      return;
    }
    if (session == null) {
      setState(() => _creating = false);
      final error =
          ref.read(sessionProvider).error ?? 'failed to create session';
      showStatusMessage(ref, 'create failed: $error');
      return;
    }
    ref.read(activeSessionProvider.notifier).state = session;
    // No setState needed: setting activeSessionProvider re-renders
    // SectionContent, which swaps this placeholder out for ChatTab.
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    // Owner ruling 2026-12-25: the background image is a WHOLE-APP surface
    // mounted once at the shell root. Section bodies (including this landing
    // state) render transparent on top of it — never a nested second mount.
    return Center(
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            'no session',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: palette.textMuted,
            ),
          ),
          const SizedBox(height: 8),
          Semantics(
            button: true,
            label: _creating ? 'creating a session' : 'tap to create one',
            onTap: _creating ? null : _createSession,
            child: ExcludeSemantics(
              child: Material(
                type: MaterialType.transparency,
                child: InkWell(
                  key: const ValueKey('section-no-session-create'),
                  onTap: _creating ? null : _createSession,
                  excludeFromSemantics: true,
                  borderRadius: BorderRadius.circular(4),
                  focusColor: palette.primary.withValues(alpha: 0.12),
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(minHeight: 44),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        if (_creating)
                          Padding(
                            padding: const EdgeInsets.only(right: 6),
                            child: SizedBox(
                              width: 12,
                              height: 12,
                              child: CircularProgressIndicator(
                                strokeWidth: 2,
                                valueColor: AlwaysStoppedAnimation<Color>(
                                  palette.primary,
                                ),
                              ),
                            ),
                          ),
                        Text(
                          _creating ? 'creating...' : 'tap to create one',
                          style: CyberpunkTypography.bodyMedium.copyWith(
                            color: palette.primary,
                            decoration: TextDecoration.underline,
                            decorationColor: palette.primary,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}
