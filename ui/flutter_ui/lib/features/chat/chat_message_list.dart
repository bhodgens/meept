import 'dart:async' show Timer, unawaited;
import 'dart:math' show max, min;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/error_banner.dart';
import '../../providers/chat_provider.dart';
import '../../services/storage_service.dart';
import 'agent_progress_indicator.dart';
import 'chat_message_bubble.dart';
import 'plan_notification_bubble.dart';
import 'find_bar.dart';
import 'find_state.dart';
import 'scroll_state.dart';

/// Horizontal inset applied to the transcript column on each side.
///
/// Matches the composer's 16px side inset (`_kComposerPadH` in
/// chat_input.dart) so the conversation text lines up with the message entry
/// below it. The column itself (C1) fills the centre pane; the inset lives on
/// the list padding.
const double _kChatColumnInset = 16.0;

/// Thickness of the transcript's scrollbar track and thumb.
const double _kChatScrollbarThickness = 8.0;

/// Breathing room held between the transcript scrollbar and the centre pane's
/// right edge.
///
/// The scrollbar used to sit flush on the pane's right border, which made the
/// right side read tighter than the 16px left inset. This gap gives the thumb
/// its own trailing margin instead of letting it hug the pane edge.
///
/// The transcript's right reservation is therefore [_kChatColumnInset] (text
/// gutter) + [_kChatScrollbarThickness] (thumb) + this gap = 30px: the
/// [ListView]'s right padding carries the 16px text gutter plus the thumb
/// width, and the `Padding` wrapped around the [Scrollbar] carries this gap.
/// The left inset stays [_kChatColumnInset].
const double _kChatScrollbarGap = 6.0;

/// Chat message list - displays chat messages as a reversed, bottom-anchored
/// transcript with a visible scrollbar, a scroll-to-latest arrow, and a
/// persistent per-session scroll position.
///
/// The list is rendered with `reverse: true`: offset 0 is the newest message
/// at the bottom, and older messages sit at higher offsets toward the top.
/// That makes the initial paint start at the latest message with no scroll
/// animation, keeps the viewport pinned when new messages/streaming text grow
/// the bottom slot, and leaves scroll-back pagination anchored when older
/// pages are prepended.
class ChatMessageList extends ConsumerStatefulWidget {
  final String sessionId;

  const ChatMessageList({super.key, required this.sessionId});

  @override
  ConsumerState<ChatMessageList> createState() => _ChatMessageListState();
}

/// ScrollController whose first position can be seeded per session.
///
/// A ListView creates its ScrollPosition from [initialScrollOffset] when it
/// attaches, so overriding the getter lets the transcript mount directly at
/// the remembered offset on its first frame. The previous design jumped to
/// the offset after the first layout while the list was painted at
/// `Opacity(0)`, which showed a blank pane for a frame on every switch to a
/// session that had been scrolled.
class _SeededScrollController extends ScrollController {
  _SeededScrollController() : super(keepScrollOffset: false);

  /// Offset the next attached scroll position starts at.
  ///
  /// Written only by [_ChatMessageListState._seedForSession] (and zeroed
  /// when the transcript empties) — never by scroll handlers: a seed updated
  /// on every scroll outlives the transcript it described, and a later
  /// remount (e.g. the first message after `/clear`) would start the fresh
  /// ListView at that stale offset, which Flutter does not clamp against the
  /// new content extent.
  double seed = 0;

  @override
  double get initialScrollOffset => seed;
}

class _ChatMessageListState extends ConsumerState<ChatMessageList> {
  final _SeededScrollController _scrollController = _SeededScrollController();
  final Map<String, GlobalKey> _messageKeys = {};
  final Map<String, int> _messageIndexById = {};
  bool _isAtBottom = true;

  /// Guards against re-entrant scroll-back fetches from _onScroll.
  bool _loadingOlder = false;

  /// Reactive mirror of [!_isAtBottom]; drives the scroll-to-bottom
  /// button visibility. _isAtBottom alone is a plain field the build
  /// method cannot observe.
  bool _showScrollToBottom = false;

  /// True while the pointer is inside the transcript column.
  ///
  /// Drives the scrollbar: the thumb and track are only painted while the
  /// pointer is over this part of the display (or while the list is actually
  /// scrolling, which RawScrollbar handles on its own when
  /// `thumbVisibility` is false). Kept out of the scroll math: hovering must
  /// never change `_isAtBottom`.
  bool _pointerOverTranscript = false;

  void _setPointerOverTranscript(bool value) {
    if (!mounted || _pointerOverTranscript == value) return;
    setState(() => _pointerOverTranscript = value);
  }

  /// Message count seen on the previous build for the current session, used
  /// to detect growth for follow mode. [_previousMessageSessionId] guards the
  /// first build after a session swap so history arrival is never mistaken
  /// for a new message.
  int _previousMessageCount = 0;
  String _previousMessageSessionId = '';

  /// Bumped on every session swap. Async scroll callbacks (animations, refine
  /// loops, find/pending-scroll post-frame callbacks) capture the epoch they
  /// were scheduled under so a callback from the departed session can never
  /// move the new session's list.
  int _scrollEpoch = 0;

  /// True from didUpdateWidget (session swap) until the end of that frame's
  /// post-frame callbacks: the departed ListView's position can still emit
  /// during the swap and its pixels must never be recorded under the new
  /// session.
  bool _swappingSession = false;

  /// True while a restored (non-zero) seed has not yet been reconciled with
  /// the mounted list's real content extent. A ListView starts at its
  /// `initialScrollOffset` verbatim on first layout, so a remembered offset
  /// from a longer transcript can sit beyond `maxScrollExtent` until a
  /// post-frame clamp pulls it back in range.
  bool _seedNeedsClamp = false;
  bool _seedClampScheduled = false;

  bool _persistScheduled = false;
  bool _pendingScrollScheduled = false;
  bool _findScrollScheduled = false;
  String? _lastFindScrollTarget;

  /// Distance from the newest message within which the view counts as
  /// "at the bottom" (keeps follow mode across small content growth).
  static const double _atBottomThreshold = 48.0;

  /// Distance from the oldest loaded message (top of the reversed list) that
  /// triggers loading the next older page.
  static const double _loadOlderThreshold = 240.0;

  @override
  void initState() {
    super.initState();
    _scrollController.addListener(_onScroll);
    _seedForSession(widget.sessionId);
    WidgetsBinding.instance.addPostFrameCallback((_) => _loadMessages());
  }

  /// Seed the scroll position for [sessionId] from its remembered offset so
  /// the first painted frame already sits at the restored reading position.
  void _seedForSession(String sessionId) {
    final offset = _savedOffsetFor(sessionId);
    _scrollController.seed = offset;
    _seedNeedsClamp = offset > 0;
    _seedClampScheduled = false;
    _isAtBottom = offset <= _atBottomThreshold;
    _showScrollToBottom = !_isAtBottom;
    _previousMessageSessionId = '';
    _previousMessageCount = 0;
    // Publish the seed to the session's in-memory offset slot so readers see
    // the same remembered position the list mounted at (deferred: this runs
    // inside the build lifecycle during a session swap).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || widget.sessionId != sessionId) return;
      final provider = chatScrollOffsetProvider(sessionId);
      if (ref.read(provider) == null) {
        ref.read(provider.notifier).state = offset;
      }
    });
  }

  @override
  void didUpdateWidget(ChatMessageList oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.sessionId != oldWidget.sessionId) {
      // didUpdateWidget runs inside the build lifecycle: a provider write here
      // throws "Tried to modify a provider while the widget tree was building".
      // Remember the departed session's offset in storage now and publish it
      // to its provider slot after the frame.
      final oldSessionId = oldWidget.sessionId;
      final oldOffset = _scrollController.hasClients
          ? _scrollController.position.pixels.clamp(0.0, double.infinity)
          : null;
      if (oldOffset != null) {
        unawaited(
          StorageService.instance.setChatScrollOffset(oldSessionId, oldOffset),
        );
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted) return;
          ref.read(chatScrollOffsetProvider(oldSessionId).notifier).state =
              oldOffset;
        });
      }
      _swappingSession = true;
      _resetForSession();
      _seedForSession(widget.sessionId);
      // Defer to next frame so we don't modify providers during the build
      // phase (didUpdateWidget runs inside the build lifecycle).
      WidgetsBinding.instance.addPostFrameCallback((_) {
        _swappingSession = false;
        if (mounted) _loadMessages();
      });
    }
  }

  Future<void> _loadMessages() async {
    // Watching the provider in build creates the notifier, which auto-loads
    // the history. Reading here keeps the mount-time trigger explicit.
    ref.read(chatProvider(widget.sessionId).notifier);
  }

  void _resetForSession() {
    _scrollEpoch++;
    _pendingScrollScheduled = false;
    _findScrollScheduled = false;
    _lastFindScrollTarget = null;
    _isAtBottom = true;
    _loadingOlder = false;
    _showScrollToBottom = false;
    _seedNeedsClamp = false;
    _seedClampScheduled = false;
    _messageKeys.clear();
    _messageIndexById.clear();
  }

  /// The transcript has just gone empty (e.g. `/clear`).
  ///
  /// The list either unmounts (no pending turn) and remounts when the next
  /// message lands, or stays mounted on its trailing slot (mid-turn clear).
  /// Either way the remembered offset and the controller seed describe a
  /// transcript that no longer exists: a stale non-zero seed makes the next
  /// mount start a fresh ListView at that offset — Flutter uses
  /// `initialScrollOffset` verbatim on first layout, so with little or no
  /// content the pane paints blank and follow mode stays suppressed — and a
  /// still-mounted list is left past its new `maxScrollExtent`. Reset the
  /// seed to the bottom, clear the arrow, and pin the live position to 0.
  void _resetScrollForEmptyTranscript(String sessionId) {
    // Invalidate any in-flight scroll animation/refine loop from before the
    // clear so it cannot move the list back off the bottom.
    _scrollEpoch++;
    final epoch = _scrollEpoch;
    _scrollController.seed = 0;
    _seedNeedsClamp = false;
    _seedClampScheduled = false;
    _isAtBottom = true;
    _showScrollToBottom = false;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || epoch != _scrollEpoch || widget.sessionId != sessionId) {
        return;
      }
      ref.read(chatScrollOffsetProvider(sessionId).notifier).state = 0;
      unawaited(StorageService.instance.setChatScrollOffset(sessionId, 0));
      if (_scrollController.hasClients &&
          _scrollController.position.pixels > 0.5) {
        _scrollController.jumpTo(0);
      }
    });
  }

  @override
  void dispose() {
    if (_scrollController.hasClients) {
      final offset = _scrollController.offset.clamp(0.0, double.infinity);
      unawaited(
        StorageService.instance.setChatScrollOffset(widget.sessionId, offset),
      );
    }
    _scrollController.removeListener(_onScroll);
    _scrollController.dispose();
    super.dispose();
  }

  double _savedOffsetFor(String sessionId) {
    final inMemory = ref.read(chatScrollOffsetProvider(sessionId));
    if (inMemory != null) return inMemory;
    return StorageService.instance.getChatScrollOffset(sessionId) ?? 0;
  }

  void _schedulePersist() {
    if (_persistScheduled) return;
    _persistScheduled = true;
    final sessionId = widget.sessionId;
    Future<void>.microtask(() {
      _persistScheduled = false;
      if (!mounted) return;
      final offset = ref.read(chatScrollOffsetProvider(sessionId)) ?? 0;
      unawaited(StorageService.instance.setChatScrollOffset(sessionId, offset));
    });
  }

  void _onScroll() {
    // A session swap can still receive notifications from the departed
    // list's position; never record those pixels under the new session.
    if (_swappingSession) return;
    if (!_scrollController.hasClients) return;
    final position = _scrollController.position;
    final offset = position.pixels.clamp(0.0, double.infinity);
    final atBottom = offset <= _atBottomThreshold;
    ref.read(chatScrollOffsetProvider(widget.sessionId).notifier).state =
        offset;
    _isAtBottom = atBottom;
    _updateScrollButton();
    // Scroll-back pagination: near the top of history (maxScrollExtent in the
    // reversed list), fetch the next older page. Prepending older messages
    // extends the far end of the reversed list, so the current viewport stays
    // anchored without an offset correction.
    if (position.maxScrollExtent > 0 &&
        offset >= position.maxScrollExtent - _loadOlderThreshold) {
      _loadOlder();
    }
  }

  Future<void> _loadOlder() async {
    if (_loadingOlder) return;
    final notifier = ref.read(chatProvider(widget.sessionId).notifier);
    if (!notifier.hasMoreHistory || notifier.isLoadingOlder) return;
    _loadingOlder = true;
    try {
      await notifier.loadOlderMessages();
    } finally {
      _loadingOlder = false;
    }
  }

  void _updateScrollButton() {
    final show = !_isAtBottom;
    if (show != _showScrollToBottom && mounted) {
      setState(() => _showScrollToBottom = show);
    }
  }

  Future<void> _scrollToBottom() async {
    if (!_scrollController.hasClients) return;
    if (_scrollController.position.pixels <= 0.5) {
      _markAtBottom();
      return;
    }
    try {
      await _scrollController.animateTo(
        0,
        duration: const Duration(milliseconds: 220),
        curve: Curves.easeOutCubic,
      );
    } catch (_) {
      // The animation can be interrupted by a user drag; fall through to the
      // settled-position check below rather than assuming we reached 0.
    }
    if (!mounted || !_scrollController.hasClients) return;
    final atBottom = _scrollController.position.pixels <= _atBottomThreshold;
    if (atBottom) {
      _markAtBottom();
      return;
    }
    // The animation was interrupted short of the bottom: keep the arrow up
    // and remember the real settled offset instead of claiming bottom.
    _isAtBottom = false;
    final offset = _scrollController.position.pixels.clamp(
      0.0,
      double.infinity,
    );
    ref.read(chatScrollOffsetProvider(widget.sessionId).notifier).state =
        offset;
    if (mounted && !_showScrollToBottom) {
      setState(() => _showScrollToBottom = true);
    }
  }

  void _markAtBottom() {
    final changed = !_isAtBottom || _showScrollToBottom;
    _isAtBottom = true;
    ref.read(chatScrollOffsetProvider(widget.sessionId).notifier).state = 0;
    if (changed && mounted) {
      setState(() {
        _showScrollToBottom = false;
      });
    }
    _schedulePersist();
  }

  @override
  Widget build(BuildContext context) {
    final chatState = ref.watch(chatProvider(widget.sessionId));
    final sessionId = widget.sessionId;
    final findVisible = ref.watch(findBarVisibleProvider(sessionId));
    final findQuery = ref.watch(findQueryProvider(sessionId));
    final findCase = ref.watch(findCaseSensitiveProvider(sessionId));
    final findRegex = ref.watch(findRegexProvider(sessionId));
    final findCursor = ref.watch(findCursorProvider(sessionId));

    // Compute matches whenever query/toggles/messages change.
    final findResult = computeFindMatches(
      contents: chatState.messages.map((m) => m.content).toList(),
      query: findQuery,
      caseSensitive: findCase,
      regex: findRegex,
    );

    final trailing = chatState.isLoading || chatState.isAgentProcessing ? 1 : 0;
    final showList =
        !(chatState.messages.isEmpty &&
            !chatState.isAgentProcessing &&
            chatState.pendingTurns.isEmpty);

    // Position is restored by [_SeededScrollController]: the list mounts at
    // its remembered offset on the first frame, so there is no hidden-frame
    // jump and no blank flash on a session switch.

    // A restored offset is handed to the ListView verbatim as its initial
    // scroll offset, and Flutter does not clamp that against the content
    // extent on first layout. Once the list has laid out, pull an
    // out-of-range seed back inside [0, maxScrollExtent] so the pane never
    // paints blank after restoring a session that has since shrunk.
    if (showList && _seedNeedsClamp && !_seedClampScheduled) {
      _seedClampScheduled = true;
      final epoch = _scrollEpoch;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        _seedClampScheduled = false;
        if (!mounted ||
            epoch != _scrollEpoch ||
            widget.sessionId != sessionId) {
          return;
        }
        if (!_seedNeedsClamp || !_scrollController.hasClients) return;
        _seedNeedsClamp = false;
        final position = _scrollController.position;
        if (position.pixels > position.maxScrollExtent) {
          _scrollController.jumpTo(position.maxScrollExtent);
        }
      });
    }

    // Follow mode: when new messages land while the user is at the bottom,
    // keep the reversed list pinned to offset 0. The first build of a session
    // only records the count: history arrival and session switches are never
    // mistaken for new messages (which would yank a restored reader).
    if (_previousMessageSessionId != sessionId) {
      _previousMessageSessionId = sessionId;
      _previousMessageCount = chatState.messages.length;
    } else if (chatState.messages.length != _previousMessageCount) {
      final previousCount = _previousMessageCount;
      final messageCount = chatState.messages.length;
      _previousMessageCount = messageCount;
      if (messageCount == 0 && previousCount > 0) {
        // Transcript emptied (`/clear`): reset the seed and pin the live
        // list so the next mount/new message cannot land on a stale offset.
        _resetScrollForEmptyTranscript(sessionId);
      } else if (messageCount > previousCount &&
          previousCount > 0 &&
          _isAtBottom) {
        final epoch = _scrollEpoch;
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted || !_scrollController.hasClients) return;
          if (epoch != _scrollEpoch || widget.sessionId != sessionId) return;
          if (_isAtBottom && _scrollController.position.pixels > 0.5) {
            _scrollController.jumpTo(0);
          }
        });
      }
    }

    // Pending scroll from search-result navigation. Consume once the target
    // message is present in the list. The provider write is deferred to the
    // post-frame callback — mutating a provider inside build throws.
    final pendingScrollId = ref.read(pendingScrollMessageProvider(sessionId));
    if (pendingScrollId.isNotEmpty && !_pendingScrollScheduled) {
      final targetIdx = chatState.messages.indexWhere(
        (m) => m.id == pendingScrollId,
      );
      if (targetIdx >= 0) {
        _pendingScrollScheduled = true;
        final messageCount = chatState.messages.length;
        final epoch = _scrollEpoch;
        WidgetsBinding.instance.addPostFrameCallback((_) {
          _pendingScrollScheduled = false;
          if (!mounted || widget.sessionId != sessionId) return;
          if (epoch != _scrollEpoch) return;
          if (ref.read(pendingScrollMessageProvider(sessionId)) !=
              pendingScrollId) {
            return;
          }
          ref.read(pendingScrollMessageProvider(sessionId).notifier).state = '';
          _scrollToMessage(pendingScrollId, targetIdx, messageCount);
        });
      }
    }

    // Auto-scroll to the current find match, once per distinct target (a
    // manual scroll away must not be snapped back by unrelated rebuilds).
    final effectiveFindCursor = findResult.matches.isEmpty
        ? 0
        : findCursor % findResult.matches.length;
    if (findVisible && findResult.matches.isNotEmpty) {
      final target = findResult.matches[effectiveFindCursor];
      if (target.messageIndex >= 0 &&
          target.messageIndex < chatState.messages.length) {
        final targetMessage = chatState.messages[target.messageIndex];
        final scrollKey =
            '${widget.sessionId}|${targetMessage.id}|${target.start}|'
            '${target.end}|$effectiveFindCursor|${findResult.matches.length}';
        if (scrollKey != _lastFindScrollTarget && !_findScrollScheduled) {
          _lastFindScrollTarget = scrollKey;
          _findScrollScheduled = true;
          final messageCount = chatState.messages.length;
          final epoch = _scrollEpoch;
          WidgetsBinding.instance.addPostFrameCallback((_) {
            _findScrollScheduled = false;
            if (!mounted) return;
            if (epoch != _scrollEpoch || widget.sessionId != sessionId) return;
            _scrollToFindMatch(
              findResult.matches,
              effectiveFindCursor,
              messageCount,
              targetMessage.id,
            );
          });
        }
      }
    } else {
      _lastFindScrollTarget = null;
    }

    return SelectionArea(
      child: NotificationListener<ScrollNotification>(
        onNotification: (notification) {
          if (notification is ScrollEndNotification) {
            if (_scrollController.hasClients) {
              _isAtBottom =
                  _scrollController.position.pixels <= _atBottomThreshold;
              _updateScrollButton();
              _schedulePersist();
            }
          }
          return false;
        },
        child: Stack(
          children: [
            Positioned.fill(
              // C1: the transcript column fills the centre pane. The key
              // `gui-conversation-column` is the frozen handle the shell
              // contract names; `conversation-column` is the alias the
              // gui_conversation gate test measures. Both wrap the same
              // full-width box; the 16px inset matching the composer lives
              // on the list padding, not on the column.
              child: MouseRegion(
                onEnter: (_) => _setPointerOverTranscript(true),
                onExit: (_) => _setPointerOverTranscript(false),
                opaque: false,
                child: KeyedSubtree(
                  key: const ValueKey('gui-conversation-column'),
                  child: KeyedSubtree(
                    key: const ValueKey('conversation-column'),
                    child: showList
                        ? ScrollbarTheme(
                            data: ScrollbarThemeData(
                              thumbColor: WidgetStatePropertyAll(
                                CyberpunkColors.active.primary,
                              ),
                              trackColor: WidgetStatePropertyAll(
                                CyberpunkColors.active.border.withValues(
                                  alpha: 0.55,
                                ),
                              ),
                              trackBorderColor: WidgetStatePropertyAll(
                                CyberpunkColors.active.border,
                              ),
                              thickness: const WidgetStatePropertyAll(
                                _kChatScrollbarThickness,
                              ),
                              radius: const Radius.circular(4),
                              interactive: true,
                            ),
                            // Give the scrollbar its own trailing margin so its
                            // thumb does not sit flush on the pane's right
                            // border. Only the right side is padded: padding on
                            // the left would shift the ListView's box and break
                            // the transcript's 16px left alignment with the
                            // composer.
                            child: Padding(
                              padding: const EdgeInsets.only(
                                right: _kChatScrollbarGap,
                              ),
                              child: Scrollbar(
                                controller: _scrollController,
                                // Hidden until the pointer is over the
                                // transcript: with `thumbVisibility` false,
                                // RawScrollbar still fades the thumb in while
                                // the list is actually scrolling, which is the
                                // native macOS behaviour.
                                thumbVisibility: _pointerOverTranscript,
                                trackVisibility: _pointerOverTranscript,
                                interactive: true,
                                thickness: _kChatScrollbarThickness,
                                radius: const Radius.circular(4),
                                child: ListView.builder(
                                  key: ValueKey('chat-list-$sessionId'),
                                  controller: _scrollController,
                                  // Right padding = 16px text gutter +
                                  // scrollbar thickness so message content keeps
                                  // the same gutter as the left inset and never
                                  // sits under the thumb. The trailing
                                  // _kChatScrollbarGap comes from the Padding
                                  // wrapped around this scrollbar.
                                  padding: EdgeInsets.fromLTRB(
                                    _kChatColumnInset,
                                    findVisible ? 56 : 16,
                                    _kChatColumnInset +
                                        _kChatScrollbarThickness,
                                    chatState.error != null ? 100 : 16,
                                  ),
                                  reverse: true,
                                  physics: const ClampingScrollPhysics(),
                                  itemCount:
                                      chatState.messages.length + trailing,
                                  itemBuilder: (context, index) {
                                    if (trailing == 1 && index == 0) {
                                      return _buildTrailingSlot(chatState);
                                    }
                                    final messageIndex =
                                        chatState.messages.length -
                                        1 -
                                        (index - trailing);
                                    final message =
                                        chatState.messages[messageIndex];
                                    _messageIndexById[message.id] =
                                        messageIndex;
                                    // Find matches belonging to this
                                    // message, with their absolute index so
                                    // we can mark the current one.
                                    final localMatches = <int>[];
                                    for (
                                      var i = 0;
                                      i < findResult.matches.length;
                                      i++
                                    ) {
                                      if (findResult.matches[i].messageIndex ==
                                          messageIndex) {
                                        localMatches.add(i);
                                      }
                                    }
                                    // Assign a GlobalKey so scroll-to-
                                    // message can measure this bubble's
                                    // actual rendered position.
                                    final key = _messageKeys.putIfAbsent(
                                      message.id,
                                      () => GlobalKey(),
                                    );
                                    // Leaf 03: plan lifecycle
                                    // notifications render as structured
                                    // bubbles, not plain text (TUI parity
                                    // with the plan cards). The parsed data
                                    // lives in chatState.planNotifications
                                    // keyed by message id.
                                    final planData =
                                        chatState.planNotifications[message.id];
                                    if (planData != null) {
                                      return KeyedSubtree(
                                        key: key,
                                        child: PlanNotificationBubble(
                                          data: planData,
                                        ),
                                      );
                                    }
                                    return KeyedSubtree(
                                      key: key,
                                      child: ChatMessageBubble(
                                        message: message,
                                        highlightQuery:
                                            findVisible && findQuery.isNotEmpty
                                            ? findQuery
                                            : null,
                                        caseSensitive: findCase,
                                        isRegex: findRegex,
                                        highlightRanges: localMatches
                                            .map(
                                              (absIdx) =>
                                                  findResult.matches[absIdx],
                                            )
                                            .toList(),
                                        currentRangeAbsIndex:
                                            effectiveFindCursor,
                                        rangeAbsIndices: localMatches,
                                        regexError: findResult.regexError,
                                      ),
                                    );
                                  },
                                ),
                              ),
                            ),
                          )
                        : (chatState.isLoading
                              // ignore: prefer_const_constructors
                              ? _SessionLoadingPlaceholder()
                              : chatState.error != null
                              // ignore: prefer_const_constructors
                              ? _TranscriptUnavailablePlaceholder()
                              // ignore: prefer_const_constructors
                              : MessagePlaceholder()),
                  ),
                ),
              ),
            ),
            if (chatState.error != null)
              Positioned(
                bottom: 70, // Just above the chat input
                left: 0,
                right: 0,
                child: Padding(
                  padding: const EdgeInsets.all(8),
                  child: ErrorBanner(
                    // Keep the daemon's status text for the banner contract
                    // (the operator reads what broke + HTTP status); only the
                    // SDK class-name prefix and multi-line essay are dropped.
                    // surfaceErrorLine would also strip '(HTTP 500)'.
                    message: chatState.error!
                        .split('\n')
                        .first
                        .replaceFirst('SdkApiException: ', '')
                        .trim(),
                    onRetry: () => ref
                        .read(chatProvider(widget.sessionId).notifier)
                        .retryLastSend(),
                    onDismiss: () => ref
                        .read(chatProvider(widget.sessionId).notifier)
                        .clearError(),
                  ),
                ),
              ),
            if (_showScrollToBottom)
              Positioned(
                bottom: 70, // Above the chat input
                right: 16,
                child: Material(
                  color: CyberpunkColors.darkGray,
                  shape: const CircleBorder(),
                  elevation: 4,
                  child: IconButton(
                    key: const ValueKey('scroll-to-latest'),
                    tooltip: 'scroll to latest',
                    icon: Icon(
                      Icons.arrow_downward,
                      size: 20,
                      color: CyberpunkColors.orangePrimary,
                    ),
                    onPressed: () {
                      unawaited(_scrollToBottom());
                    },
                  ),
                ),
              ),
            if (findVisible)
              Positioned(
                top: 0,
                left: 0,
                right: 0,
                child: FindBar(
                  sessionId: sessionId,
                  matchCount: findResult.matches.length,
                  regexError: findResult.regexError,
                ),
              ),
          ],
        ),
      ), // NotificationListener
    ); // SelectionArea
  }

  Widget _buildTrailingSlot(ChatState chatState) {
    // Streaming stage: render the growing assistant text as a live preview
    // bubble instead of a bare progress line.
    final progress = chatState.currentProgress;
    // Async pending-turn states (leaf 05): one row per tracked turn —
    // running / stalled / parked.
    if (chatState.pendingTurns.isNotEmpty) {
      final progress = chatState.currentProgress;
      final streamingText =
          progress != null &&
              progress.stage == 'streaming' &&
              (progress.textSoFar?.isNotEmpty ?? false)
          ? progress.textSoFar!
          : null;
      return AnimatedSwitcher(
        duration: const Duration(milliseconds: 150),
        switchInCurve: Curves.easeIn,
        switchOutCurve: Curves.easeOut,
        child: Column(
          key: const ValueKey('pending-turns'),
          children: [
            for (final turn in chatState.pendingTurns.values)
              PendingTurnIndicator(
                key: ValueKey('pending-${turn.turnId}'),
                turn: turn,
              ),
            // A live streaming preview must stay visible alongside the
            // pending-turn row — async turns always hold a pending turn
            // while text streams, so checking pendingTurns first alone
            // hid the growing reply behind the row.
            if (streamingText != null)
              _StreamingPreview(
                key: const ValueKey('streaming-preview'),
                text: streamingText,
              ),
          ],
        ),
      );
    }
    if (progress != null &&
        progress.stage == 'streaming' &&
        (progress.textSoFar?.isNotEmpty ?? false)) {
      return AnimatedSwitcher(
        duration: const Duration(milliseconds: 150),
        switchInCurve: Curves.easeIn,
        switchOutCurve: Curves.easeOut,
        child: _StreamingPreview(
          key: const ValueKey('streaming-preview'),
          text: progress.textSoFar!,
        ),
      );
    }
    if (progress != null) {
      return AnimatedSwitcher(
        duration: const Duration(milliseconds: 150),
        switchInCurve: Curves.easeIn,
        switchOutCurve: Curves.easeOut,
        child: AgentProgressIndicator(
          key: ValueKey(
            '${progress.message}-${progress.timestamp.millisecondsSinceEpoch}',
          ),
          progress: progress,
        ),
      );
    }
    return _ThinkingIndicator(startedAt: chatState.thinkingStartedAt);
  }

  /// Scrolls so the current find match is visible.
  void _scrollToFindMatch(
    List<FindMatch> matches,
    int cursor,
    int messageCount,
    String messageId,
  ) {
    if (!_scrollController.hasClients) return;
    if (matches.isEmpty || cursor < 0 || cursor >= matches.length) return;
    final target = matches[cursor];
    if (target.messageIndex < 0 || target.messageIndex >= messageCount) return;
    _scrollToMessage(
      messageId,
      target.messageIndex,
      messageCount,
      duration: const Duration(milliseconds: 150),
    );
  }

  /// Scrolls so the message with [messageId] is visible and centered.
  ///
  /// Uses the GlobalKey assigned to each message bubble to measure its
  /// actual rendered position relative to the scroll viewport (which works
  /// in a reversed list). When the bubble is far offscreen and not built
  /// yet, estimates an offset from the average item height, then refines
  /// against the nearest built message's real on-screen position until the
  /// target materialises (variable-height histories make a single estimate
  /// unreliable).
  void _scrollToMessage(
    String messageId,
    int messageIndex,
    int messageCount, {
    Duration duration = const Duration(milliseconds: 250),
  }) {
    if (!_scrollController.hasClients) return;
    final epoch = _scrollEpoch;
    final key = _messageKeys[messageId];
    final ctx = key?.currentContext;
    if (ctx != null) {
      unawaited(
        Scrollable.ensureVisible(
          ctx,
          alignment: 0.5,
          duration: duration,
          curve: Curves.easeOut,
        ),
      );
      return;
    }
    final position = _scrollController.position;
    final count = max(1, messageCount);
    final avgHeight = position.maxScrollExtent > 0
        ? (position.maxScrollExtent + position.viewportDimension) / count
        : 64.0;
    final viewport = position.viewportDimension;
    final distanceFromNewest = (messageCount - 1 - messageIndex) * avgHeight;
    final centered =
        distanceFromNewest - (viewport - min(avgHeight, viewport * 0.7)) / 2;
    final clamped = centered.clamp(0.0, position.maxScrollExtent);
    unawaited(
      _scrollController
          .animateTo(clamped, duration: duration, curve: Curves.easeOut)
          .whenComplete(() {
            if (!mounted || epoch != _scrollEpoch) return;
            WidgetsBinding.instance.addPostFrameCallback((_) {
              if (!mounted || epoch != _scrollEpoch) return;
              _refineMessageScroll(
                messageId,
                messageIndex,
                messageCount,
                avgHeight,
                0,
                epoch,
              );
            });
          }),
    );
  }

  /// After an estimated scroll, snap to the real bubble if it is built;
  /// otherwise nudge the offset using a nearby built bubble's measured
  /// position (up to a few frames) so deep targets still land on screen.
  void _refineMessageScroll(
    String messageId,
    int messageIndex,
    int messageCount,
    double fallbackAvg,
    int attempt,
    int epoch,
  ) {
    // A refine loop scheduled for one session must never move the list of
    // the session the user switched to meanwhile.
    if (!mounted || epoch != _scrollEpoch || !_scrollController.hasClients) {
      return;
    }
    final targetCtx = _messageKeys[messageId]?.currentContext;
    if (targetCtx != null) {
      unawaited(
        Scrollable.ensureVisible(
          targetCtx,
          alignment: 0.5,
          duration: const Duration(milliseconds: 120),
          curve: Curves.easeOut,
        ),
      );
      return;
    }
    if (attempt >= 4) return;
    final position = _scrollController.position;
    final count = max(1, messageCount);
    final avgHeight = position.maxScrollExtent > 0
        ? (position.maxScrollExtent + position.viewportDimension) / count
        : fallbackAvg;

    // Find the built message closest in index to the target to measure how
    // far the current offset is from the target position.
    String? nearestId;
    var nearestDelta = 1 << 30;
    RenderBox? viewportBox;
    for (final entry in _messageKeys.entries) {
      final idx = _messageIndexById[entry.key];
      if (idx == null) continue;
      final ctx = entry.value.currentContext;
      if (ctx == null) continue;
      final delta = (idx - messageIndex).abs();
      if (delta < nearestDelta) {
        nearestDelta = delta;
        nearestId = entry.key;
        final scrollable = Scrollable.maybeOf(ctx);
        viewportBox = scrollable?.context.findRenderObject() as RenderBox?;
      }
    }
    final nearestCtx = nearestId == null
        ? null
        : _messageKeys[nearestId]?.currentContext;
    final nearestBox = nearestCtx?.findRenderObject() as RenderBox?;
    if (nearestCtx == null ||
        nearestBox == null ||
        viewportBox == null ||
        !nearestBox.hasSize ||
        !viewportBox.hasSize) {
      return;
    }
    final nearestIndex = _messageIndexById[nearestId]!;
    final viewportCenterY = viewportBox
        .localToGlobal(Offset(0, viewportBox.size.height / 2))
        .dy;
    final nearestCenterY = nearestBox
        .localToGlobal(Offset(0, nearestBox.size.height / 2))
        .dy;
    // In the reversed list a larger array index is older and sits higher
    // (smaller y) at a fixed offset; increasing offset moves content down.
    final reversedIndexDelta =
        (messageCount - 1 - messageIndex) - (messageCount - 1 - nearestIndex);
    final adjust =
        (viewportCenterY - nearestCenterY) + reversedIndexDelta * avgHeight;
    final next = (position.pixels + adjust).clamp(
      0.0,
      position.maxScrollExtent,
    );
    if ((next - position.pixels).abs() > 0.5) {
      _scrollController.jumpTo(next);
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _refineMessageScroll(
        messageId,
        messageIndex,
        messageCount,
        avgHeight,
        attempt + 1,
        epoch,
      );
    });
  }
}

/// Placeholder widget shown while session messages are being fetched.
///
/// Distinguishes the transient "loading empty" state (during a session swap
/// or initial fetch) from the genuine "no messages yet" state rendered by
/// [MessagePlaceholder].  Without this distinction the UI would briefly
/// flash "no messages yet / start the conversation" while the new session's
/// history is still being fetched from the daemon, making the chat look
/// empty rather than in-flight.
class _SessionLoadingPlaceholder extends StatelessWidget {
  const _SessionLoadingPlaceholder();

  @override
  Widget build(BuildContext context) {
    return Center(
      child: SizedBox(
        width: 24,
        height: 24,
        child: CircularProgressIndicator(
          strokeWidth: 2,
          valueColor: AlwaysStoppedAnimation<Color>(
            CyberpunkColors.orangePrimary,
          ),
        ),
      ),
    );
  }
}

/// Placeholder shown when the history fetch failed for a session whose
/// transcript is empty. Keeps the error banner as the actionable surface and
/// avoids the misleading "no messages yet / start the conversation" copy:
/// the conversation is not empty, it just failed to load.
class _TranscriptUnavailablePlaceholder extends StatelessWidget {
  const _TranscriptUnavailablePlaceholder();

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Text(
        'transcript unavailable',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.active.textMuted,
        ),
      ),
    );
  }
}

/// Placeholder widget when no messages exist
class MessagePlaceholder extends StatelessWidget {
  const MessagePlaceholder({super.key});

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(
            Icons.chat_bubble_outline,
            size: 64,
            color: CyberpunkColors.active.textMuted,
          ),
          const SizedBox(height: 16),
          Text(
            'no messages yet',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.active.textPrimary,
            ),
          ),
          const SizedBox(height: 8),
          Text(
            'start the conversation',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.active.textMuted,
            ),
          ),
        ],
      ),
    );
  }
}

/// A "thinking Xs..." indicator with a live elapsed timer.
///
/// Renders a spinner next to the word "thinking" followed by an elapsed
/// duration. The widget starts a 1-second [Timer.periodic] on mount so the
/// label updates every second. When [startedAt] is null (unknown start),
/// falls back to the static "thinking..." label.
/// Live preview of the assistant's in-flight streaming response. Rendered
/// in the trailing list slot while progress.stage == "streaming"; replaced
/// by the real message bubble when the final chat_message WS event lands.
class _StreamingPreview extends StatelessWidget {
  final String text;

  const _StreamingPreview({super.key, required this.text});

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(top: 8),
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray.withValues(alpha: 0.6),
        border: Border(
          left: BorderSide(
            color: CyberpunkColors.orangePrimary.withValues(alpha: 0.5),
            width: 2,
          ),
        ),
        borderRadius: const BorderRadius.only(
          topLeft: Radius.circular(2),
          topRight: Radius.circular(8),
          bottomLeft: Radius.circular(8),
          bottomRight: Radius.circular(8),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'assistant',
            style: CyberpunkTypography.label.copyWith(
              color: CyberpunkColors.orangePrimary.withValues(alpha: 0.7),
            ),
          ),
          const SizedBox(height: 4),
          SelectableText(
            text,
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.active.textPrimary,
            ),
          ),
        ],
      ),
    );
  }
}

class _ThinkingIndicator extends StatefulWidget {
  final DateTime? startedAt;

  const _ThinkingIndicator({this.startedAt});

  @override
  State<_ThinkingIndicator> createState() => _ThinkingIndicatorState();
}

class _ThinkingIndicatorState extends State<_ThinkingIndicator> {
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _startTimerIfNeeded();
  }

  @override
  void didUpdateWidget(_ThinkingIndicator oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.startedAt != widget.startedAt) {
      _timer?.cancel();
      _startTimerIfNeeded();
    }
  }

  void _startTimerIfNeeded() {
    if (widget.startedAt == null) return;
    _timer = Timer.periodic(const Duration(seconds: 1), (_) {
      if (mounted) setState(() {});
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  String _formatElapsed(Duration elapsed) {
    final s = max(0, elapsed.inSeconds);
    if (s < 60) return '${s}s';
    final m = s ~/ 60;
    final rs = s % 60;
    return '${m}m${rs}s';
  }

  @override
  Widget build(BuildContext context) {
    final startedAt = widget.startedAt;
    final label = startedAt == null
        ? 'thinking...'
        : 'thinking ${_formatElapsed(DateTime.now().difference(startedAt))}...';
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 8),
      child: Row(
        children: [
          SizedBox(
            width: 16,
            height: 16,
            child: CircularProgressIndicator(
              strokeWidth: 2,
              valueColor: AlwaysStoppedAnimation<Color>(
                CyberpunkColors.orangePrimary,
              ),
            ),
          ),
          const SizedBox(width: 8),
          Text(label, style: CyberpunkTypography.bodySmall),
        ],
      ),
    );
  }
}

/// Per-turn async state row (async-turn-migration leaf 05): renders the
/// pending / progress / stalled / parked state of one submitted turn.
/// Lowercase labels; the parked (quota) state deliberately uses progress
/// styling, never error styling — the turn will resume automatically.
class PendingTurnIndicator extends StatelessWidget {
  final PendingTurn turn;

  const PendingTurnIndicator({super.key, required this.turn});

  @override
  Widget build(BuildContext context) {
    final isStalled = turn.status == PendingTurnStatus.stalled;
    final isParked = turn.status == PendingTurnStatus.parked;
    final color = isParked
        ? CyberpunkColors.orangePrimary
        : isStalled
        ? CyberpunkColors.yellowWarning
        : CyberpunkColors.active.textMuted;

    return Padding(
      key: ValueKey('pending-${turn.turnId}'),
      padding: const EdgeInsets.symmetric(vertical: 4, horizontal: 16),
      child: Row(
        children: [
          SizedBox(
            width: 12,
            height: 12,
            child: CircularProgressIndicator(
              strokeWidth: 2,
              valueColor: AlwaysStoppedAnimation<Color>(
                CyberpunkColors.orangePrimary,
              ),
            ),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              _label.toLowerCase(),
              style: CyberpunkTypography.bodySmall.copyWith(color: color),
            ),
          ),
        ],
      ),
    );
  }

  String get _label {
    switch (turn.status) {
      case PendingTurnStatus.pending:
        return 'running turn …';
      case PendingTurnStatus.progress:
        return turn.progressText.isEmpty ? 'running turn …' : turn.progressText;
      case PendingTurnStatus.stalled:
      case PendingTurnStatus.parked:
        return turn.progressText;
      case PendingTurnStatus.terminal:
        return '';
    }
  }
}
