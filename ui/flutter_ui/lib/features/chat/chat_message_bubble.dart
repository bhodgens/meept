import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_markdown/flutter_markdown.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import '../../providers/providers.dart';
import '../../features/tasks/tasks_selection.dart' show activeTaskProvider;
import '../../dialogs/fork_session_dialog.dart' show showForkSessionDialog;
import '../../providers/status_message_provider.dart' show showStatusMessage;
import '../../theme/palette_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../theme/markdown_style.dart';
import '../../theme/syntax_highlighter.dart';
import '../../models/api_models.dart';
import '../../services/sdk_client.dart' show SdkApiException;

class ChatMessageBubble extends ConsumerStatefulWidget {
  final ChatMessage message;
  final String? highlightQuery;
  final bool caseSensitive;
  final bool isRegex;
  final List<FindMatch> highlightRanges;
  final int currentRangeAbsIndex;
  final List<int> rangeAbsIndices;
  final String? regexError;

  const ChatMessageBubble({
    super.key,
    required this.message,
    this.highlightQuery,
    this.caseSensitive = false,
    this.isRegex = false,
    this.highlightRanges = const [],
    this.currentRangeAbsIndex = -1,
    this.rangeAbsIndices = const [],
    this.regexError,
  });

  @override
  ConsumerState<ChatMessageBubble> createState() => _ChatMessageBubbleState();
}

class _ChatMessageBubbleState extends ConsumerState<ChatMessageBubble> {
  // 05-navigation T3: lazily-hydrated C4 trace + C5 route evidence,
  // fetched once per expand (never eagerly -- the bubble must not
  // issue an RPC storm while scrolling transcripts).
  bool _traceExpanded = false;
  List<ToolCallRecord>? _traceRows;
  bool _traceLoading = false;

  /// Cause of the last failed trace/route load, kept so the panel can say WHY
  /// it is unavailable and offer a retry (D-05, 2026-12-27). A 401, a 404 on
  /// an older daemon and a dropped connection used to render the same
  /// "trace unavailable" with no cause and no way to retry.
  String? _traceError;
  bool _routeExpanded = false;
  List<Map<String, dynamic>>? _routeRows;
  bool _routeLoading = false;
  String? _routeError;

  ChatMessage get message => widget.message;
  String? get highlightQuery => widget.highlightQuery;
  List<FindMatch> get highlightRanges => widget.highlightRanges;
  List<int> get rangeAbsIndices => widget.rangeAbsIndices;
  int get currentRangeAbsIndex => widget.currentRangeAbsIndex;

  /// A reply is "correlated" when the terminal's C1 identity rode it --
  /// the seam that unlocks the trace expand + route popover affordances.
  bool get _correlated =>
      message.role == 'assistant' &&
      message.taskId.isNotEmpty &&
      message.sessionId != null &&
      message.sessionId!.isNotEmpty;

  void _toggleTrace() {
    setState(() => _traceExpanded = !_traceExpanded);
    if (_traceExpanded && _traceRows == null && !_traceLoading) {
      _loadTrace();
    }
  }

  Future<void> _loadTrace() async {
    setState(() {
      _traceLoading = true;
      _traceError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final page = await client.getMessagesPage(
        message.sessionId!,
        limit: 200,
        includeToolCalls: true,
      );
      final rows = <ToolCallRecord>[];
      for (final raw in page.messages) {
        final calls = raw['tool_calls'];
        if (calls is! List) continue;
        // Correlate on the reply content when the message carries it;
        // otherwise surface every persisted call on the page (bounded).
        for (final entry in calls.whereType<Object>()) {
          rows.add(ToolCallRecord.fromLegacy(entry));
        }
      }
      if (!mounted) return;
      setState(() {
        _traceLoading = false;
        _traceError = null;
        _traceRows = rows;
      });
    } catch (e) {
      debugPrint('[chat_message_bubble] trace load failed: $e');
      if (!mounted) return;
      // D-05 (2026-12-27): keep the cause so the panel names it instead of a
      // bare "unavailable", and leave the retry armed.
      setState(() {
        _traceLoading = false;
        _traceError = _failureText(e);
      });
    }
  }

  void _toggleRoute() {
    setState(() => _routeExpanded = !_routeExpanded);
    if (_routeExpanded && _routeRows == null && !_routeLoading) {
      _loadRoute();
    }
  }

  Future<void> _loadRoute() async {
    setState(() {
      _routeLoading = true;
      _routeError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getDispatchTrace(message.sessionId!);
      final entries = (raw['entries'] as List?)?.whereType<Map>() ?? [];
      final rows = entries.map((e) => Map<String, dynamic>.from(e)).toList();
      if (!mounted) return;
      setState(() {
        _routeLoading = false;
        _routeError = null;
        _routeRows = rows;
      });
    } catch (e) {
      debugPrint('[chat_message_bubble] dispatch trace load failed: $e');
      if (!mounted) return;
      setState(() {
        _routeLoading = false;
        _routeError = _failureText(e);
      });
    }
  }

  /// One-line cause for a failed evidence load: the SDK's message when the
  /// throw is an [SdkApiException], otherwise the error's own text.
  String _failureText(Object error) =>
      error is SdkApiException ? error.message : '$error';

  /// Compact retry control rendered inside an unavailable evidence panel
  /// (D-05, 2026-12-27).
  Widget _retryButton(Future<void> Function() load) => TextButton(
    onPressed: () => unawaited(load()),
    style: TextButton.styleFrom(
      minimumSize: Size.zero,
      padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
      foregroundColor: CyberpunkColors.orangePrimary,
    ),
    child: const Text('retry', style: TextStyle(fontSize: 11)),
  );

  void _openTaskDetail() {
    // Reply task chip -> task detail (gate tasks_detail_test chip seam:
    // the same activeTaskProvider the list tap writes). Navigation is
    // best-effort: outside a GoRouter context the selection still lands.
    ref.read(activeTaskProvider.notifier).state = Task(
      id: message.taskId,
      title: message.taskId,
      description: '',
      status: 'pending',
      createdAt: message.timestamp,
    );
    final router = GoRouter.maybeOf(context);
    if (router != null) {
      router.goNamed('tasks');
    }
  }

  @override
  Widget build(BuildContext context) {
    final isUser = message.role == 'user';
    final isSystem = message.role == 'system';
    final isNotice = message.role == ChatMessage.noticeRole;
    // Live rendering prefs: markdown on/off + word wrap toggle.
    final prefs = ref.watch(renderingPrefsProvider);
    final roles = CyberpunkColors.active;

    // Snapshot of image parts for this message, computed once per build.
    final imageParts = message.parts
        .where((p) => p.type == 'image_url')
        .toList(growable: false);

    // Notice entries (issue #282): a control event the transcript must keep
    // showing — e.g. 'turn cancelled'. Same non-message row shape as the
    // system entries below, muted instead of alarming: the turn ending is not
    // an error.
    if (isNotice) {
      return Container(
        width: double.infinity,
        margin: const EdgeInsets.symmetric(vertical: 6, horizontal: 12),
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        decoration: BoxDecoration(
          color: CyberpunkColors.midGray.withValues(alpha: 0.35),
          border: Border.all(color: CyberpunkColors.lightGray, width: 1),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Row(
          children: [
            Icon(Icons.stop_circle_outlined, color: roles.textMuted, size: 14),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                message.content,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: roles.textMuted,
                ),
              ),
            ),
          ],
        ),
      );
    }

    // System messages have distinct styling for errors and notifications
    if (isSystem) {
      return Container(
        width: double.infinity,
        margin: const EdgeInsets.symmetric(vertical: 8, horizontal: 12),
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: CyberpunkColors.redAlert.withValues(alpha: 0.15),
          border: Border.all(color: CyberpunkColors.redAlert, width: 1),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Icon(
                  Icons.error_outline,
                  color: CyberpunkColors.redAlert,
                  size: 16,
                ),
                const SizedBox(width: 8),
                Text(
                  'system',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                    fontWeight: FontWeight.bold,
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            highlightQuery == null
                ? Text(
                    message.content,
                    style: CyberpunkTypography.bodyMedium.copyWith(
                      color: CyberpunkColors.redAlert,
                    ),
                  )
                : _highlightedText(
                    content: message.content,
                    baseStyle: CyberpunkTypography.bodyMedium.copyWith(
                      color: CyberpunkColors.redAlert,
                    ),
                  ),
          ],
        ),
      );
    }

    // GUI-C2 / R2 reading measure: the bubble cap is derived from the
    // reading column the bubble is laid out in, never from the window.
    // A bubble is a row inside [ChatMessageList]'s column, so
    // [constraints.maxWidth] is the column's content width (the list
    // gutter is already removed by the list's padding). The user bubble
    // takes 92% of that measure and stays right-aligned; the assistant
    // bubble may use the whole measure because it carries the content.
    // Bubble context menu (fork contract C5, ruling 3a): secondary tap or
    // long-press opens a one-item menu. `fork session` is enabled only when
    // the message carries a persisted (int-parseable) backend id; live turn
    // bubbles with synthetic ids show it disabled rather than hidden.
    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onSecondaryTapDown: (details) =>
          unawaited(_showMessageMenu(details.globalPosition)),
      onLongPressStart: (details) =>
          unawaited(_showMessageMenu(details.globalPosition)),
      child: LayoutBuilder(
        builder: (context, constraints) {
          final columnWidth = constraints.maxWidth;
          final measure = isUser ? columnWidth * 0.92 : columnWidth;
          return Align(
            alignment: isUser ? Alignment.centerRight : Alignment.centerLeft,
            child: Container(
              constraints: BoxConstraints(maxWidth: measure),
              margin: const EdgeInsets.only(bottom: 12),
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: isUser
                    ? CyberpunkColors.orangePrimary.withValues(alpha: 0.6)
                    : CyberpunkColors.midGray.withValues(alpha: 0.6),
                border: Border.all(
                  color: isUser
                      ? CyberpunkColors.orangePrimary
                      : CyberpunkColors.lightGray,
                  width: 1,
                ),
                borderRadius: BorderRadius.only(
                  topLeft: const Radius.circular(8),
                  topRight: const Radius.circular(8),
                  bottomLeft: Radius.circular(isUser ? 8 : 2),
                  bottomRight: Radius.circular(isUser ? 2 : 8),
                ),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  // Highlight overlay: when a find query is active we render a
                  // RichText-on-plaintext below the markdown rendering so matches
                  // stay visible. MarkdownBody keeps selectable text intact, but
                  // highlighting inside MarkdownBody requires a custom builder
                  // delegate which is out of scope for the MVP.
                  //
                  if (prefs.markdown)
                    // GUI-C2 task 3: an unbroken 300-character URL must wrap or
                    // scroll inside the column, never paint past it. word_wrap on
                    // (the default) soft-wraps; word_wrap off keeps long tokens on
                    // one line, so it gets the horizontal scroll that mode has
                    // always promised instead of overflowing.
                    LayoutBuilder(
                      builder: (context, constraints) {
                        final body = _markdownBody(
                          isUser: isUser,
                          softLineBreak: prefs.wordWrap,
                        );
                        if (prefs.wordWrap) return body;
                        return SingleChildScrollView(
                          scrollDirection: Axis.horizontal,
                          child: ConstrainedBox(
                            constraints: BoxConstraints(
                              minWidth: constraints.maxWidth,
                            ),
                            child: body,
                          ),
                        );
                      },
                    )
                  else
                    SelectableText(
                      message.content,
                      style: isUser
                          ? CyberpunkTypography.bodyMedium.copyWith(
                              color: CyberpunkColors.orangeGlow,
                            )
                          : CyberpunkTypography.bodyMedium,
                    ),
                  if (highlightQuery != null && highlightRanges.isNotEmpty) ...[
                    const SizedBox(height: 4),
                    _highlightedText(
                      content: message.content,
                      baseStyle: CyberpunkTypography.bodySmall.copyWith(
                        color: isUser ? CyberpunkColors.orangeGlow : null,
                      ),
                      maxLines: 3,
                    ),
                  ],
                  // Inline persisted tool-call evidence carried directly on
                  // the message (history payloads like the mock dataset's
                  // smoke-test reply). Rendered compactly here so a
                  // tool-call bubble actually shows its calls without
                  // requiring the correlated trace-expand affordance.
                  if (message.role == 'assistant' &&
                      (message.toolCalls?.isNotEmpty ?? false)) ...[
                    const SizedBox(height: 6),
                    _inlineToolCalls(message.toolCalls!),
                  ],
                  // Multimodal image attachment chips.  The backend sends the
                  // user's message content as plain text plus structured `parts`
                  // for images; render the image parts here as removable chips.
                  if (imageParts.isNotEmpty) ...[
                    const SizedBox(height: 4),
                    Wrap(
                      spacing: 4,
                      runSpacing: 2,
                      children: [
                        for (final part in imageParts)
                          Text(
                            '[${_labelForImagePart(part)}]',
                            style: CyberpunkTypography.bodySmall.copyWith(
                              color: isUser
                                  ? CyberpunkColors.orangeGlow
                                  : CyberpunkColors.greenSuccess,
                              fontSize: 11,
                            ),
                          ),
                      ],
                    ),
                  ],
                  const SizedBox(height: 4),
                  Text(
                    _formatTime(message.timestamp),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.active.textMuted,
                      fontSize: 10,
                    ),
                  ),
                  // C1 correlation chips + C4/C5 expand affordances (rendered
                  // below the timestamp so long transcripts keep scanning).
                  if (!isUser && _hasCorrelationSurface)
                    _correlationChips(context),
                  // Degraded-classifier footer (leaf 05, degraded-signals): a
                  // reply routed by a fallback classification lane discloses the
                  // method in the bubble footer instead of silently downgrading.
                  if (!isUser && _degradedMethodLabel != null)
                    Text(
                      'routed by $_degradedMethodLabel',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.orangeGlow,
                        fontSize: 10,
                      ),
                    ),
                  if (_traceExpanded) _tracePanel(),
                  if (_routeExpanded) _routePanel(),
                ],
              ),
            ),
          );
        },
      ),
    );
  }

  /// Open the bubble context menu at [globalPosition] and fork the session
  /// when `fork session` is chosen.
  Future<void> _showMessageMenu(Offset globalPosition) async {
    final fromMessageId = int.tryParse(message.id);
    var position = RelativeRect.fromLTRB(
      globalPosition.dx,
      globalPosition.dy,
      globalPosition.dx,
      globalPosition.dy,
    );
    final overlay = Overlay.maybeOf(context)?.context.findRenderObject();
    if (overlay is RenderBox && overlay.hasSize) {
      final local = overlay.globalToLocal(globalPosition);
      final size = overlay.size;
      position = RelativeRect.fromLTRB(
        local.dx,
        local.dy,
        (size.width - local.dx).clamp(0.0, size.width),
        (size.height - local.dy).clamp(0.0, size.height),
      );
    }
    final palette = ref.read(paletteProvider);
    final selected = await showMenu<String>(
      context: context,
      position: position,
      color: palette.surfaceAlt,
      items: [
        PopupMenuItem<String>(
          value: 'fork-session',
          enabled: fromMessageId != null,
          height: 32,
          child: const Text('fork session'),
        ),
      ],
    );
    if (selected != 'fork-session' || fromMessageId == null || !mounted) return;
    await _forkFromMessage(fromMessageId);
  }

  /// Fork the message's session at [fromMessageId] and make the fork active.
  /// Failure shows a status message and never navigates.
  Future<void> _forkFromMessage(int fromMessageId) async {
    final messageSession = message.sessionId;
    final sessionId = (messageSession != null && messageSession.isNotEmpty)
        ? messageSession
        : ref.read(activeSessionProvider)?.id;
    if (sessionId == null || sessionId.isEmpty) {
      showStatusMessage(ref, 'fork failed: no session');
      return;
    }
    var title = '';
    for (final s in ref.read(sessionProvider).sessions) {
      if (s.id == sessionId) {
        title = s.title;
        break;
      }
    }
    if (title.isEmpty) {
      final active = ref.read(activeSessionProvider);
      if (active != null && active.id == sessionId) title = active.title;
    }
    if (title.isEmpty) title = 'session';
    final name = await showForkSessionDialog(
      context,
      defaultName: 'fork of $title',
    );
    if (name == null || name.trim().isEmpty || !mounted) return;
    final forked = await ref
        .read(sessionProvider.notifier)
        .forkSession(sessionId, fromMessageId, name: name.trim());
    if (!mounted) return;
    if (forked == null) {
      final error = ref.read(sessionProvider).error;
      showStatusMessage(ref, 'fork failed: ${error ?? 'unknown'}');
      return;
    }
    ref.read(activeSessionProvider.notifier).state = forked;
    showStatusMessage(ref, 'forked: ${forked.title.toLowerCase()}');
  }

  /// The markdown render of this message's content.
  ///
  /// [softLineBreak] is the word-wrap preference: true soft-wraps prose,
  /// false keeps a long token (a URL) on one line so the caller can supply
  /// a horizontal scroll rather than let it overflow the column.
  Widget _markdownBody({required bool isUser, required bool softLineBreak}) {
    return MarkdownBody(
      data: message.content,
      styleSheet: buildCyberpunkMarkdownStyle(context).copyWith(
        p: isUser
            ? CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.orangeGlow,
              )
            : null,
      ),
      syntaxHighlighter: CyberpunkSyntaxHighlighter(),
      softLineBreak: softLineBreak,
      // UAC finding C1 (qa-uac-findings.md, confirmed 2026-12-24): without an
      // imageBuilder, flutter_markdown's DEFAULT fetches http(s) images and
      // opens file:// images straight out of message.content — LLM/tool output
      // an attacker can inject — turning every rendered reply into a beacon
      // fetch and a local-file existence oracle. This builder is inert: it
      // renders a muted placeholder chip and NEVER fetches, opens, or decodes
      // the referenced resource (no Image.network / Image.file / data: decode).
      imageBuilder: (Uri uri, String? title, String? alt) {
        final label = (alt != null && alt.isNotEmpty)
            ? alt
            : (uri.hasScheme && uri.host.isNotEmpty
                  ? uri.host
                  : uri.toString());
        return Padding(
          padding: const EdgeInsets.symmetric(vertical: 2),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
            decoration: BoxDecoration(
              color: CyberpunkColors.midGray.withValues(alpha: 0.2),
              border: Border.all(color: CyberpunkColors.midGray, width: 1),
              borderRadius: BorderRadius.circular(4),
            ),
            child: Text(
              '[image: $label]',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 10,
              ),
            ),
          ),
        );
      },
    );
  }

  bool get _hasCorrelationSurface =>
      message.taskId.isNotEmpty ||
      message.handlerCase.isNotEmpty ||
      message.suggestedMode.isNotEmpty;

  /// Degraded-classifier footer label (leaf 05, degraded-signals): the
  /// classification_method provenance (classified_by) when the reply was
  /// routed by a degraded (non-llm) lane; null when absent or llm-served,
  /// so healthy replies render no footer line.
  String? get _degradedMethodLabel {
    if (message.role != 'assistant') return null;
    final method = message.classifiedBy;
    if (method.isEmpty || method == 'llm') return null;
    return method;
  }

  /// Map a raw suggested_mode / handler_case token to its user-facing
  /// chip label. Never leaks the raw underscored enum for the mode
  /// signal (06-planning gate T4); the dispatch-evidence chip keeps the
  /// handler_case verbatim because it IS the evidence string the C1
  /// correlation gate pins (chat_correlation_test).
  static String _modeLabel(String mode) {
    switch (mode) {
      case 'plan':
        return 'plan';
      case 'quick_plan':
        return 'quick';
      case 'direct':
        return 'direct';
      case 'recall':
        return 'recall';
      default:
        return mode.replaceAll('_', ' ');
    }
  }

  Widget _chip({
    required String label,
    Color? color,
    VoidCallback? onTap,
    String? tooltip,
  }) {
    final tint = color ?? CyberpunkColors.active.textMuted;
    final chip = Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: tint.withValues(alpha: 0.15),
        border: Border.all(color: tint, width: 1),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: tint,
          fontSize: 10,
          fontFamily: 'SourceCodePro',
        ),
      ),
    );
    Widget result = chip;
    if (onTap != null) {
      result = InkWell(onTap: onTap, child: chip);
    }
    if (tooltip != null) {
      result = Tooltip(message: tooltip, child: result);
    }
    return result;
  }

  /// Compact inline list of persisted tool calls carried on this message.
  Widget _inlineToolCalls(List<ToolCallRecord> calls) {
    return Container(
      key: const ValueKey('bubble-tool-calls'),
      width: double.infinity,
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray.withValues(alpha: 0.5),
        border: Border.all(color: CyberpunkColors.lightGray, width: 1),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'tool calls',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
          const SizedBox(height: 4),
          for (var i = 0; i < calls.length; i++)
            Padding(
              key: ValueKey('bubble-tool-call-$i'),
              padding: const EdgeInsets.only(bottom: 2),
              child: Text(
                '${calls[i].name}'
                '${calls[i].argsSummary.isEmpty ? '' : '  ${calls[i].argsSummary}'}'
                '${calls[i].resultSummary.isEmpty ? '' : ' -> ${calls[i].resultSummary}'}',
                style: TextStyle(
                  color: CyberpunkColors.greenSuccess,
                  fontSize: 11,
                  fontFamily: 'SourceCodePro',
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _correlationChips(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(top: 6),
      child: Wrap(
        spacing: 6,
        runSpacing: 4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          if (message.taskId.isNotEmpty)
            _chip(
              label: 'task ${message.taskId}',
              color: CyberpunkColors.greenSuccess,
              onTap: _openTaskDetail,
              tooltip: 'open task detail',
            ),
          if (message.suggestedMode.isNotEmpty)
            _chip(
              label: _modeLabel(message.suggestedMode),
              color: CyberpunkColors.active.secondary,
              tooltip: 'dispatch mode',
            ),
          if (message.handlerCase.isNotEmpty)
            _chip(
              label: message.handlerCase,
              color: CyberpunkColors.yellowWarning,
              tooltip: 'handler case (dispatch evidence)',
            ),
          if (_correlated)
            _chip(
              label: _traceExpanded ? 'trace (hide)' : 'trace',
              color: CyberpunkColors.orangePrimary,
              onTap: _toggleTrace,
              tooltip: 'show persisted tool calls (C4)',
            ),
          if (_correlated)
            _chip(
              label: _routeExpanded ? 'route (hide)' : 'route',
              color: CyberpunkColors.orangePrimary,
              onTap: _toggleRoute,
              tooltip: 'why this route (dispatch trace, C5)',
            ),
        ],
      ),
    );
  }

  Widget _tracePanel() {
    final rows = _traceRows;
    return Container(
      margin: const EdgeInsets.only(top: 8),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray.withValues(alpha: 0.5),
        border: Border.all(color: CyberpunkColors.lightGray, width: 1),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'tool trace',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
          const SizedBox(height: 4),
          if (_traceLoading)
            Text(
              'loading trace...',
              style: TextStyle(
                color: CyberpunkColors.active.textPrimary.withValues(
                  alpha: 0.7,
                ),
                fontSize: 11,
              ),
            )
          else if (rows == null)
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  _traceError == null
                      ? 'trace unavailable'
                      : 'trace unavailable: $_traceError',
                  style: TextStyle(
                    color: CyberpunkColors.active.textPrimary.withValues(
                      alpha: 0.7,
                    ),
                    fontSize: 11,
                  ),
                ),
                // D-05 (2026-12-27): a retry sits on the error state itself,
                // so a transient daemon failure no longer needs a chat
                // round-trip to re-arm.
                if (_traceError != null) _retryButton(_loadTrace),
              ],
            )
          else if (rows.isEmpty)
            Text(
              'no persisted tool calls',
              style: TextStyle(
                color: CyberpunkColors.active.textPrimary.withValues(
                  alpha: 0.7,
                ),
                fontSize: 11,
              ),
            )
          else
            for (final call in rows)
              Padding(
                padding: const EdgeInsets.only(bottom: 2),
                child: Text(
                  '${call.name}  ${call.argsSummary}'
                  '${call.resultSummary.isEmpty ? '' : ' -> ${call.resultSummary}'}',
                  style: TextStyle(
                    color: CyberpunkColors.greenSuccess,
                    fontSize: 11,
                    fontFamily: 'SourceCodePro',
                  ),
                ),
              ),
        ],
      ),
    );
  }

  Widget _routePanel() {
    final rows = _routeRows;
    return Container(
      margin: const EdgeInsets.only(top: 8),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray.withValues(alpha: 0.5),
        border: Border.all(color: CyberpunkColors.lightGray, width: 1),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'why this route',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
          const SizedBox(height: 4),
          if (_routeLoading)
            Text(
              'loading dispatch trace...',
              style: TextStyle(
                color: CyberpunkColors.active.textPrimary.withValues(
                  alpha: 0.7,
                ),
                fontSize: 11,
              ),
            )
          else if (rows == null)
            Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  _routeError == null
                      ? 'dispatch trace unavailable'
                      : 'dispatch trace unavailable: $_routeError',
                  style: TextStyle(
                    color: CyberpunkColors.active.textPrimary.withValues(
                      alpha: 0.7,
                    ),
                    fontSize: 11,
                  ),
                ),
                if (_routeError != null) _retryButton(_loadRoute),
              ],
            )
          else if (rows.isEmpty)
            Text(
              'no dispatch evidence recorded',
              style: TextStyle(
                color: CyberpunkColors.active.textPrimary.withValues(
                  alpha: 0.7,
                ),
                fontSize: 11,
              ),
            )
          else
            for (final row in rows)
              Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if ((row['input_summary'] as String? ?? '').isNotEmpty)
                      Text(
                        row['input_summary'] as String,
                        style: TextStyle(
                          color: CyberpunkColors.active.textPrimary.withValues(
                            alpha: 0.7,
                          ),
                          fontSize: 11,
                        ),
                      ),
                    Text(
                      'intent: ${row['intent_type'] ?? ''}  '
                      'method: ${row['classifier_method'] ?? ''}  '
                      'confidence: ${row['confidence'] ?? ''}',
                      style: TextStyle(
                        color: CyberpunkColors.greenSuccess,
                        fontSize: 11,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                    Text(
                      'handler: ${row['handler_case'] ?? ''}  '
                      'task: ${row['task_id'] ?? ''}  '
                      'turn: ${row['turn_id'] ?? ''}',
                      style: TextStyle(
                        color: CyberpunkColors.active.textMuted,
                        fontSize: 11,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ],
                ),
              ),
        ],
      ),
    );
  }

  /// Builds a Text.rich with matched spans highlighted (orange for current
  /// match, semi-transparent orange for other matches).
  Widget _highlightedText({
    required String content,
    required TextStyle baseStyle,
    int? maxLines,
  }) {
    if (highlightRanges.isEmpty) {
      return Text(
        content,
        style: baseStyle,
        maxLines: maxLines,
        overflow: maxLines == null ? null : TextOverflow.ellipsis,
      );
    }

    final spans = <TextSpan>[];
    var prev = 0;
    for (var i = 0; i < highlightRanges.length; i++) {
      final range = highlightRanges[i];
      final absIdx = rangeAbsIndices.isEmpty ? i : rangeAbsIndices[i];
      final start = range.start.clamp(0, content.length);
      final end = range.end.clamp(start, content.length);
      if (start > prev) {
        spans.add(
          TextSpan(text: content.substring(prev, start), style: baseStyle),
        );
      }
      final isCurrent = absIdx == currentRangeAbsIndex;
      spans.add(
        TextSpan(
          text: content.substring(start, end),
          style: baseStyle.copyWith(
            background: Paint()
              ..color = isCurrent
                  ? CyberpunkColors.orangePrimary
                  : CyberpunkColors.orangePrimary.withValues(alpha: 0.3),
            color: isCurrent ? CyberpunkColors.black : null,
          ),
        ),
      );
      prev = end;
    }
    if (prev < content.length) {
      spans.add(TextSpan(text: content.substring(prev), style: baseStyle));
    }
    return Text.rich(
      TextSpan(children: spans, style: baseStyle),
      maxLines: maxLines,
      overflow: maxLines == null ? null : TextOverflow.ellipsis,
    );
  }

  String _formatTime(DateTime time) {
    final local = time.toLocal();
    final hour = local.hour.toString().padLeft(2, '0');
    final minute = local.minute.toString().padLeft(2, '0');
    return '$hour:$minute';
  }

  /// Derive a display label for an image attachment chip from its URL.
  /// Falls back to 'image' when the URL is empty or unparseable.
  String _labelForImagePart(ChatMessagePart part) {
    final url = part.imageUrl?.url ?? '';
    if (url.isEmpty) return 'image';
    final withoutQuery = url.split('?').first;
    final segs = withoutQuery.split('/');
    final candidate = segs.isEmpty ? '' : segs.last;
    if (candidate.isEmpty) return 'image';
    // strip the 'file://' prefix when present so we show the upload id only.
    if (candidate.startsWith('file://')) {
      final rest = candidate.substring('file://'.length);
      return rest.isEmpty ? 'image' : rest;
    }
    return candidate;
  }
}
