import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/loading.dart' show LoadingNote;
import '../../../widgets/error_banner.dart' show ErrorText;

/// Wave B (2026-12-26, session-consolidation ruling): the drawer's trace tab
/// — the ACTIVE session's dispatch trace, promoted from a session-sub-tab to
/// a top drawer tab (owner ruling: no nesting inside a session detail body).
///
/// Same C5 route and row shape as sessions_detail.dart's trace panel and the
/// chat bubble's route popover (GET /api/v1/sessions/{id}/dispatch-trace),
/// with the C-3 race guard: the session id is captured at await entry and
/// the result is discarded when the active session changed while in flight.
///
/// No mount-time HTTP (POL-05): the fetch rides the drawer's existing 1s
/// activation-timer posture — armed on mount, cancelled in dispose.
class DrawerTraceTabBody extends ConsumerStatefulWidget {
  const DrawerTraceTabBody({super.key});

  @override
  ConsumerState<DrawerTraceTabBody> createState() => _DrawerTraceTabBodyState();
}

class _DrawerTraceTabBodyState extends ConsumerState<DrawerTraceTabBody> {
  bool _loading = false;
  String? _error;
  List<Map<String, dynamic>>? _rows;

  /// The session id the current (or next) fetch targets. Null means no
  /// active session — the tab renders its empty state.
  String? get _activeSessionId => ref.read(activeSessionProvider)?.id;

  /// C-3 guard: set inside the timer callback before the await; the apply
  /// paths compare it against [_activeSessionId] afterwards.
  Timer? _fetchTimer;

  /// Generation token so two queued fetches cannot both apply: each load
  /// bumps it and captures its own value; a stale continuation discards.
  int _generation = 0;

  /// The session id the current (or most recent) fetch targets. Null before
  /// the first fetch. Comparing this against the watched session is what
  /// detects a session switch — comparing against [_activeSessionId] could
  /// never differ because both read the same provider.
  String? _targetSessionId;

  @override
  void initState() {
    super.initState();
    // POL-05: never an RPC at mount. One deferred read per tab open; the
    // 1s one-shot timer is the documented activation shape (same as the
    // changes tab's feed read). dispose() cancels it.
    _fetchTimer = Timer(const Duration(seconds: 1), () {
      _fetchTimer = null;
      if (!mounted) return;
      unawaited(_loadTrace());
    });
  }

  @override
  void dispose() {
    _fetchTimer?.cancel();
    _fetchTimer = null;
    _generation++; // in-flight continuation must not apply after teardown
    super.dispose();
  }

  /// One dispatch-trace fetch for the active session (C5). Failures render
  /// ErrorText — the tab never invents routing evidence.
  ///
  /// C-3 guard: the session id is captured at await entry; after the await,
  /// both apply paths discard the result when the captured id no longer
  /// matches the active session (a fetch for session A resolving after a
  /// switch to session B must leave B's tab empty). The loading flag is
  /// cleared on the discard path too, so a race with a reset cannot leave a
  /// stuck spinner.
  Future<void> _loadTrace() async {
    final sessionId = _activeSessionId;
    if (sessionId == null || sessionId.isEmpty) return;
    final gen = ++_generation;
    _targetSessionId = sessionId;
    setState(() {
      _loading = true;
      _error = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getDispatchTrace(sessionId);
      final entries = (raw['entries'] as List?)?.whereType<Map>() ?? const [];
      final rows = entries.map((e) => Map<String, dynamic>.from(e)).toList();
      if (!mounted || gen != _generation || sessionId != _activeSessionId) {
        return;
      }
      setState(() {
        _loading = false;
        _rows = rows;
      });
    } catch (e) {
      if (!mounted || gen != _generation || sessionId != _activeSessionId) {
        return;
      }
      setState(() {
        _loading = false;
        _error = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    // Re-render when the active session changes; the body's state resets so
    // the previous session's routing evidence never leaks into the new one.
    final session = ref.watch(activeSessionProvider);
    if (session == null) {
      return Text(
        'no active session',
        key: const ValueKey('drawer-trace-empty'),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.active.textMuted,
          fontSize: 11,
        ),
      );
    }
    if (_targetSessionId != null && _targetSessionId != session.id) {
      // Session switched while this tab stayed mounted under a new id:
      // schedule one reset so stale rows clear before the next paint's
      // user-visible frame (microtask, not a timer — no HTTP here).
      _scheduleResetFor(session.id);
    }

    // ignore: prefer_const_constructors
    if (_loading) return LoadingNote('loading dispatch trace');
    if (_error != null) {
      return ErrorText(
        key: const ValueKey('drawer-trace-error'),
        message: _oneLine(_error!),
      );
    }
    final rows = _rows;
    if (rows == null || rows.isEmpty) {
      return Text(
        'no dispatch evidence recorded',
        key: const ValueKey('drawer-trace-empty'),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.active.textMuted,
          fontSize: 11,
        ),
      );
    }

    return Column(
      key: const ValueKey('drawer-trace-body'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final row in rows)
          Padding(
            padding: const EdgeInsets.only(bottom: 4),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if ((row['input_summary'] as String? ?? '').isNotEmpty)
                  Text(
                    row['input_summary'] as String,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.active.textPrimary,
                      fontSize: 11,
                    ),
                  ),
                Text(
                  'intent: ${row['intent_type'] ?? ''}  '
                  'method: ${row['classifier_method'] ?? ''}  '
                  'confidence: ${row['confidence'] ?? ''}',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.secondary,
                    fontFamily: 'monospace',
                    fontSize: 10,
                  ),
                ),
                Text(
                  'handler: ${row['handler_case'] ?? ''}  '
                  'task: ${row['task_id'] ?? ''}  '
                  'turn: ${row['turn_id'] ?? ''}',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.textMuted,
                    fontFamily: 'monospace',
                    fontSize: 10,
                  ),
                ),
              ],
            ),
          ),
      ],
    );
  }

  bool _resetScheduled = false;

  /// Clear per-session state exactly once per session switch and fetch the
  /// new session's trace. Runs in a post-frame callback: setState during build
  /// is illegal, and by the next frame the (already-rebuilt) body shows the
  /// loading shape. Without the fetch the tab stayed on "no dispatch evidence
  /// recorded" for the newly selected session until it was remounted.
  void _scheduleResetFor(String sessionId) {
    if (_resetScheduled) return;
    _resetScheduled = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _resetScheduled = false;
      if (!mounted) return;
      if (_activeSessionId != sessionId) return; // switched again mid-flight
      setState(() {
        _loading = false;
        _error = null;
        _rows = null;
        _targetSessionId = null;
      });
      unawaited(_loadTrace());
    });
  }

  /// One-line error: Dio's 429/timeout essays wrap the useful first line.
  static String _oneLine(String raw) {
    var s = raw.trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 160) s = '${s.substring(0, 157)}…';
    return s;
  }
}
