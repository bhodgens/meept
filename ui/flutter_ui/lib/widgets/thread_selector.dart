import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../providers/providers.dart';
import '../services/thread_service.dart';
import '../theme/palette_provider.dart';

/// Provider for the [ThreadService]. Derives the [SdkApiClient] from the
/// app-wide [sdkClientProvider] so no ProviderScope override is needed.
final threadServiceProvider = Provider<ThreadService>((ref) {
  final client = ref.watch(sdkClientProvider);
  return ThreadService(client);
});

/// State for the thread selector widget.
class ThreadSelectorState {
  final List<Thread> threads;
  final String? activeThreadId;
  final bool isLoading;

  /// ERR-08 (2026-12-25): true when the last listThreads call failed. The
  /// selector renders "threads unavailable" + retry instead of the create
  /// affordance, so a failed load can't masquerade as "no threads exist".
  final bool loadFailed;

  const ThreadSelectorState({
    this.threads = const [],
    this.activeThreadId,
    this.isLoading = false,
    this.loadFailed = false,
  });

  ThreadSelectorState copyWith({
    List<Thread>? threads,
    String? activeThreadId,
    bool? isLoading,
    bool? loadFailed,
  }) {
    return ThreadSelectorState(
      threads: threads ?? this.threads,
      activeThreadId: activeThreadId ?? this.activeThreadId,
      isLoading: isLoading ?? this.isLoading,
      loadFailed: loadFailed ?? this.loadFailed,
    );
  }
}

/// Notifier that loads and manages threads for a session.
///
/// Every request it starts passes [cancelToken] into [ThreadService], and
/// [dispose] cancels it: a selector that goes away mid-load aborts the
/// request instead of leaving dio's timeout timer armed after the widget
/// tree is gone (issue #285). Post-await state writes are guarded on
/// [mounted] so a late reply can never touch a disposed notifier.
class ThreadSelectorNotifier extends StateNotifier<ThreadSelectorState> {
  ThreadSelectorNotifier(
    this._service,
    this._sessionId, {
    CancelToken? cancelToken,
  }) : _cancel = cancelToken ?? CancelToken(),
       super(const ThreadSelectorState());

  final ThreadService _service;
  final String _sessionId;
  final CancelToken _cancel;

  @override
  void dispose() {
    _cancel.cancel();
    super.dispose();
  }

  /// Load threads from the server.
  Future<void> load() async {
    state = state.copyWith(isLoading: true);
    final result = await _service.listThreads(_sessionId, cancelToken: _cancel);
    if (!mounted) return;
    final active = result.threads.where((t) => t.isActive).firstOrNull;
    state = ThreadSelectorState(
      threads: result.threads,
      activeThreadId: active?.id,
      isLoading: false,
      loadFailed: result.failed,
    );
  }

  /// Switch to a different thread.
  Future<void> switchThread(String threadId) async {
    final result = await _service.setActiveThread(
      _sessionId,
      threadId,
      cancelToken: _cancel,
    );
    if (!mounted) return;
    if (result != null) {
      state = state.copyWith(activeThreadId: threadId);
    }
  }

  /// Create a new thread with the given topic label.
  Future<void> createThread(String topicLabel) async {
    final result = await _service.createThread(
      _sessionId,
      topicLabel: topicLabel,
      cancelToken: _cancel,
    );
    if (!mounted) return;
    if (result != null) {
      await load();
    }
  }

  /// Delete a thread by ID.
  Future<void> deleteThread(String threadId) async {
    final success = await _service.deleteThread(
      _sessionId,
      threadId,
      cancelToken: _cancel,
    );
    if (!mounted) return;
    if (success) {
      await load();
    }
  }
}

/// Provider family for [ThreadSelectorNotifier], keyed by session ID.
final threadSelectorProvider =
    StateNotifierProvider.family<
      ThreadSelectorNotifier,
      ThreadSelectorState,
      String
    >((ref, sessionId) {
      final service = ref.watch(threadServiceProvider);
      return ThreadSelectorNotifier(service, sessionId);
    });

/// A compact dropdown widget for selecting the active thread.
class ThreadSelector extends ConsumerStatefulWidget {
  final String sessionId;

  const ThreadSelector({super.key, required this.sessionId});

  @override
  ConsumerState<ThreadSelector> createState() => _ThreadSelectorState();
}

class _ThreadSelectorState extends ConsumerState<ThreadSelector> {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      ref.read(threadSelectorProvider(widget.sessionId).notifier).load();
    });
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(threadSelectorProvider(widget.sessionId));
    final palette = ref.watch(paletteProvider);

    if (state.isLoading) {
      return const SizedBox(
        width: 16,
        height: 16,
        child: CircularProgressIndicator(strokeWidth: 2),
      );
    }

    if (state.loadFailed) {
      // ERR-08 (2026-12-25): a failed load must not render the create
      // affordance — the user would read it as "no threads exist".
      // UX-2 (2026-12-28): error text uses the palette `error` role, not raw
      // Material `Colors.redAccent` (off-palette, ~2.6:1 on light variants).
      return Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            'threads unavailable',
            style: Theme.of(
              context,
            ).textTheme.labelSmall?.copyWith(color: palette.error),
          ),
          const SizedBox(width: 4),
          IconButton(
            onPressed: () => ref
                .read(threadSelectorProvider(widget.sessionId).notifier)
                .load(),
            icon: const Icon(Icons.refresh, size: 16),
            tooltip: 'retry',
            padding: EdgeInsets.zero,
            // UX-4 #517: retry was a 24x24 hit target; pin the 44px floor.
            constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
          ),
        ],
      );
    }

    if (state.threads.isEmpty) {
      return TextButton.icon(
        onPressed: () => _showCreateDialog(context),
        icon: const Icon(Icons.add, size: 16),
        label: const Text('new thread'),
      );
    }

    return PopupMenuButton<String>(
      onSelected: (threadId) {
        ref
            .read(threadSelectorProvider(widget.sessionId).notifier)
            .switchThread(threadId);
      },
      itemBuilder: (context) {
        return [
          ...state.threads.map(
            (t) => PopupMenuItem<String>(
              value: t.id,
              child: Row(
                children: [
                  if (t.id == state.activeThreadId)
                    const Padding(
                      padding: EdgeInsets.only(right: 8),
                      child: Icon(Icons.check, size: 16),
                    ),
                  Text(t.topicLabel),
                ],
              ),
            ),
          ),
          const PopupMenuDivider(),
          const PopupMenuItem<String>(
            value: '__new__',
            child: Row(
              children: [
                Icon(Icons.add, size: 16),
                SizedBox(width: 8),
                Text('new thread'),
              ],
            ),
          ),
        ];
      },
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(
          border: Border.all(
            color: Theme.of(context).colorScheme.outlineVariant,
          ),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            const Icon(Icons.forum_outlined, size: 14),
            const SizedBox(width: 4),
            Text(
              state.threads
                      .where((t) => t.id == state.activeThreadId)
                      .firstOrNull
                      ?.topicLabel ??
                  'general',
              style: Theme.of(context).textTheme.labelSmall,
            ),
            const Icon(Icons.arrow_drop_down, size: 16),
          ],
        ),
      ),
    );
  }

  void _showCreateDialog(BuildContext context) {
    final controller = TextEditingController();
    showDialog(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('new thread'),
        content: TextField(
          controller: controller,
          decoration: const InputDecoration(
            labelText: 'topic',
            hintText: 'e.g. debugging, research, planning',
          ),
          autofocus: true,
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(context).pop(),
            child: const Text('cancel'),
          ),
          FilledButton(
            onPressed: () {
              final topic = controller.text.trim();
              ref
                  .read(threadSelectorProvider(widget.sessionId).notifier)
                  .createThread(topic.isEmpty ? 'general' : topic);
              Navigator.of(context).pop();
            },
            child: const Text('create'),
          ),
        ],
      ),
    );
  }
}
