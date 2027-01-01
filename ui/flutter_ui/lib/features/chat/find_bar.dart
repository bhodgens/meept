import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'find_state.dart';

/// A compact horizontal bar for in-session find.
///
/// Sits at the top of the chat content area, below the session header.
/// Renders a text input, match count, case/regex toggles, and a close button.
/// On any change, callers recompute matches via [computeFindMatches] and
/// update [findMatchesProvider] / [findCursorProvider].
class FindBar extends ConsumerStatefulWidget {
  final String sessionId;
  final int matchCount;
  final String? regexError;

  const FindBar({
    super.key,
    required this.sessionId,
    required this.matchCount,
    this.regexError,
  });

  @override
  ConsumerState<FindBar> createState() => _FindBarState();
}

class _FindBarState extends ConsumerState<FindBar> {
  late final TextEditingController _controller;
  late final FocusNode _focusNode;

  @override
  void initState() {
    super.initState();
    final initial = ref.read(findQueryProvider(widget.sessionId));
    _controller = TextEditingController(text: initial);
    _controller.addListener(() {
      ref.read(findQueryProvider(widget.sessionId).notifier).state =
          _controller.text;
      ref.read(findCursorProvider(widget.sessionId).notifier).state = 0;
    });
    _focusNode = FocusNode(onKeyEvent: _onKey);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) {
        _focusNode.requestFocus();
      }
    });
  }

  @override
  void dispose() {
    _controller.dispose();
    _focusNode.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final sessionId = widget.sessionId;
    final cursor = ref.watch(findCursorProvider(sessionId));
    final caseSensitive = ref.watch(findCaseSensitiveProvider(sessionId));
    final regex = ref.watch(findRegexProvider(sessionId));

    final countText = widget.matchCount == 0
        ? '0/0'
        : '${(cursor % widget.matchCount) + 1}/${widget.matchCount}';

    return CallbackShortcuts(
      bindings: <ShortcutActivator, VoidCallback>{
        const SingleActivator(LogicalKeyboardKey.keyC, alt: true): () {
          final cur = ref.read(findCaseSensitiveProvider(sessionId));
          ref.read(findCaseSensitiveProvider(sessionId).notifier).state = !cur;
        },
        const SingleActivator(LogicalKeyboardKey.keyR, alt: true): () {
          final cur = ref.read(findRegexProvider(sessionId));
          ref.read(findRegexProvider(sessionId).notifier).state = !cur;
        },
      },
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        color: CyberpunkColors.surfaceAlt,
        child: Row(
          children: [
            Expanded(
              child: TextField(
                controller: _controller,
                focusNode: _focusNode,
                style: CyberpunkTypography.bodyMedium.copyWith(
                  color: CyberpunkColors
                      .veryLightGray, // TX-1: input text -> textPrimary
                ),
                cursorColor: CyberpunkColors.orangePrimary,
                decoration: InputDecoration(
                  isDense: true,
                  contentPadding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 6,
                  ),
                  hintText: 'find...',
                  hintStyle: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.textMuted,
                  ),
                  filled: true,
                  fillColor: CyberpunkColors.black,
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(4),
                    borderSide: BorderSide(
                      color: regex
                          ? CyberpunkColors.orangePrimary
                          : CyberpunkColors.midGray,
                    ),
                  ),
                  focusedBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(4),
                    borderSide: BorderSide(
                      color: CyberpunkColors.orangePrimary,
                    ),
                  ),
                ),
                onSubmitted: (_) => _next(widget.matchCount, sessionId),
              ),
            ),
            const SizedBox(width: 8),
            SizedBox(
              width: 56,
              child: Text(
                countText,
                textAlign: TextAlign.center,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                ),
              ),
            ),
            _toggleButton(
              toggleKey: const ValueKey('find-toggle-case'),
              label: 'Aa',
              active: caseSensitive,
              tooltip: 'case sensitive (alt+c)',
              onTap: () {
                ref.read(findCaseSensitiveProvider(sessionId).notifier).state =
                    !caseSensitive;
              },
            ),
            _toggleButton(
              toggleKey: const ValueKey('find-toggle-regex'),
              label: '.*',
              active: regex,
              tooltip: 'regex mode (alt+r)',
              onTap: () {
                ref.read(findRegexProvider(sessionId).notifier).state = !regex;
              },
            ),
            IconButton(
              key: const ValueKey('find-close'),
              icon: const Icon(Icons.close, size: 16),
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
              color: CyberpunkColors.active.textMuted,
              tooltip: 'close (esc)',
              onPressed: () => _close(sessionId),
            ),
            if (widget.regexError != null)
              Padding(
                padding: const EdgeInsets.only(left: 8),
                child: Text(
                  'regex error',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }

  Widget _toggleButton({
    Key? toggleKey,
    required String label,
    required bool active,
    required String tooltip,
    required VoidCallback onTap,
  }) {
    return Semantics(
      button: true,
      toggled: active,
      label: tooltip,
      onTap: onTap,
      child: ExcludeSemantics(
        child: Tooltip(
          message: tooltip,
          excludeFromSemantics: true,
          child: Material(
            type: MaterialType.transparency,
            child: InkWell(
              key: toggleKey,
              onTap: onTap,
              excludeFromSemantics: true,
              borderRadius: BorderRadius.circular(4),
              focusColor: CyberpunkColors.orangePrimary.withValues(alpha: 0.18),
              // UX-4: 44px hit target; the bordered box keeps its compact
              // visual size centred inside it.
              child: ConstrainedBox(
                constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
                child: Center(
                  child: Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 8,
                      vertical: 4,
                    ),
                    margin: const EdgeInsets.symmetric(horizontal: 2),
                    decoration: BoxDecoration(
                      color: active
                          ? CyberpunkColors.orangePrimary
                          : CyberpunkColors.blackTransparent(0.0),
                      border: Border.all(
                        color: active
                            ? CyberpunkColors.orangePrimary
                            : CyberpunkColors.midGray,
                      ),
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: Text(
                      label,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: active
                            ? CyberpunkColors.black
                            : CyberpunkColors.active.textMuted,
                        fontWeight: FontWeight.bold,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  void _next(int count, String sessionId) {
    if (count == 0) return;
    final cur = ref.read(findCursorProvider(sessionId));
    ref.read(findCursorProvider(sessionId).notifier).state = (cur + 1) % count;
  }

  /// Handle Escape on the find bar's own FocusNode. Returning
  /// [KeyEventResult.handled] prevents the key event from bubbling to
  /// [ChatInput]'s handler (which would otherwise unfocus the input
  /// without clearing the find bar).
  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent) return KeyEventResult.ignored;
    if (event.logicalKey != LogicalKeyboardKey.escape) {
      return KeyEventResult.ignored;
    }
    _close(widget.sessionId);
    return KeyEventResult.handled;
  }

  void _close(String sessionId) {
    ref.read(findBarVisibleProvider(sessionId).notifier).state = false;
    ref.read(findQueryProvider(sessionId).notifier).state = '';
    ref.read(findCursorProvider(sessionId).notifier).state = 0;
  }
}
