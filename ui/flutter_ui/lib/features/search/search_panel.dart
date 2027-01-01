import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:go_router/go_router.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../models/api_models.dart';
import '../../services/sdk_client.dart';
import '../../providers/providers.dart';
import '../../providers/plans_surface_providers.dart';
import '../../providers/session_project_provider.dart';
import '../../providers/status_message_provider.dart';
import '../tasks/tasks_selection.dart' show activeTaskProvider;
import '../../widgets/tool_panel_shell.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;

/// SearchPanel provides full-text search across sessions, tasks, memories, and plans.
///
/// Features debounced input and grouped results by type.
class SearchPanel extends ConsumerStatefulWidget {
  /// Optional initial search scope. Callers that open search from a specific
  /// surface (e.g. the sessions tree) can pre-filter with [initialScope]; the
  /// user can still change it via the scope selector.
  final SearchScope initialScope;

  const SearchPanel({super.key, this.initialScope = SearchScope.all});

  @override
  ConsumerState<SearchPanel> createState() => _SearchPanelState();
}

class _SearchPanelState extends ConsumerState<SearchPanel> {
  final _searchController = TextEditingController();
  final _debouncer = _Debouncer(delay: const Duration(milliseconds: 300));

  late final SdkApiClient _sdkClient;
  late final VoidCallback _searchListener;

  List<SearchResultItem> _results = [];
  bool _isSearching = false;
  String _lastQuery = '';
  SearchScope _scope = SearchScope.all;
  String? _error;
  bool _showClear = false;

  /// Semantic search toggle (default on per spec).
  bool _semanticEnabled = true;

  /// Mode returned by the last search response (`'semantic'` or
  /// `'keyword'`).  Displayed as a small muted label below the input.
  String _mode = 'semantic';

  @override
  void initState() {
    super.initState();
    _scope = widget.initialScope;
    _sdkClient = ref.read(sdkClientProvider);
    _searchListener = () {
      final hasText = _searchController.text.isNotEmpty;
      if (hasText != _showClear) {
        setState(() => _showClear = hasText);
      }
    };
    _searchController.addListener(_searchListener);
  }

  @override
  void dispose() {
    _searchController.removeListener(_searchListener);
    _searchController.dispose();
    _debouncer.dispose();
    super.dispose();
  }

  Future<void> _search(String query) async {
    if (query.isEmpty) {
      setState(() {
        _results = [];
        _lastQuery = '';
        _error = null;
      });
      return;
    }

    setState(() {
      _isSearching = true;
      _lastQuery = query;
      _error = null;
    });

    try {
      List<SearchResultItem> parsed;
      String mode = _semanticEnabled ? 'semantic' : 'keyword';

      // Contract (2026-12-28, #530): the panel intentionally does NOT send
      // the daemon `mode` parameter (`substring` selects the FTS5 trigram
      // message index). The mode switch here selects semantic vs keyword
      // *routes* only; keyword stays on the daemon default word index.
      // Pinned by search_panel_test.dart and the e2e search flow.
      if (_semanticEnabled) {
        final semantic = await _sdkClient.searchSemantic(
          query: query,
          scope: _scope,
        );
        parsed = semantic.results;
        mode = semantic.mode.isNotEmpty ? semantic.mode : 'semantic';
        if (semantic.err.isNotEmpty && parsed.isEmpty) {
          if (!mounted) return;
          setState(() {
            _isSearching = false;
            _error = semantic.err;
          });
          return;
        }
      } else {
        final keyword = await _sdkClient.searchWithScope(
          query: query,
          scope: _scope,
        );
        parsed = keyword.results;
      }

      if (!mounted) return;

      setState(() {
        _isSearching = false;
        _results = parsed;
        _mode = mode;
      });
    } on SdkApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _isSearching = false;
        _error = surfaceErrorLine(e);
        // Keep previous results on network failure
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _isSearching = false;
        _error = 'search failed: ${surfaceErrorLine(e)}';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Material(
      color: CyberpunkColors.darkGray,
      child: ToolPanelShell(
        title: 'search',
        icon: Icons.search,
        header: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            // Search input
            Container(
              decoration: BoxDecoration(
                border: Border.all(
                  color: CyberpunkColors.orangePrimary.withValues(alpha: 0.3),
                  width: 1,
                ),
                borderRadius: BorderRadius.circular(4),
              ),
              child: TextField(
                controller: _searchController,
                style: CyberpunkTypography.bodyMedium,
                decoration: InputDecoration(
                  hintText: 'search query...',
                  hintStyle: CyberpunkTypography.bodyMedium.copyWith(
                    color: CyberpunkColors.orangeDark,
                  ),
                  border: InputBorder.none,
                  contentPadding: const EdgeInsets.symmetric(
                    horizontal: 12,
                    vertical: 8,
                  ),
                  suffixIcon: _showClear
                      ? IconButton(
                          icon: Icon(
                            Icons.clear,
                            size: 18,
                            color: CyberpunkColors.orangeDark,
                          ),
                          tooltip: 'clear search',
                          onPressed: () {
                            _searchController.clear();
                            _search('');
                          },
                        )
                      : null,
                ),
                onChanged: (value) {
                  _debouncer.run(() => _search(value));
                },
                onSubmitted: _search,
              ),
            ),
            const SizedBox(height: 8),
            // Scope selector: one dropdown with all six SearchScope values.
            Row(
              children: [
                Text(
                  'scope:',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.orangeDark,
                  ),
                ),
                const SizedBox(width: 8),
                Semantics(
                  label: 'search scope, currently ${_scope.displayName}',
                  child: Tooltip(
                    message:
                        'limit results to one area, or keep all to search every area at once',
                    child: DropdownButtonHideUnderline(
                      child: DropdownButton<SearchScope>(
                        value: _scope,
                        isDense: true,
                        dropdownColor: CyberpunkColors.darkGray,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: CyberpunkColors.orangePrimary,
                        ),
                        items: SearchScope.values.map((scope) {
                          return DropdownMenuItem<SearchScope>(
                            value: scope,
                            child: Text(
                              scope.displayName,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: CyberpunkColors.orangePrimary,
                              ),
                            ),
                          );
                        }).toList(),
                        onChanged: (scope) {
                          if (scope == null) return;
                          setState(() => _scope = scope);
                          if (_lastQuery.isNotEmpty) {
                            _search(_lastQuery);
                          }
                        },
                      ),
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            // Semantic toggle: switch between vector search and keyword match.
            Row(
              children: [
                Text(
                  'mode:',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.orangeDark,
                  ),
                ),
                const SizedBox(width: 8),
                Tooltip(
                  message:
                      'turn on to search by meaning with embeddings; turn off to match exact words only',
                  child: Semantics(
                    label: 'semantic search',
                    toggled: _semanticEnabled,
                    child: Switch(
                      value: _semanticEnabled,
                      onChanged: (selected) {
                        setState(() {
                          _semanticEnabled = selected;
                          _mode = selected ? 'semantic' : 'keyword';
                        });
                        if (_lastQuery.isNotEmpty) {
                          _search(_lastQuery);
                        }
                      },
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                Text(
                  _semanticEnabled ? 'semantic' : 'keyword',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: _semanticEnabled
                        ? CyberpunkColors.cyanAccent
                        : CyberpunkColors.orangePrimary,
                  ),
                ),
                const SizedBox(width: 12),
                // Mode indicator showing last response mode
                if (_results.isNotEmpty || _lastQuery.isNotEmpty)
                  Text(
                    'mode: $_mode',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.active.textMuted,
                      fontStyle: FontStyle.italic,
                    ),
                  ),
              ],
            ),
          ],
        ),
        child: _isSearching
            ? Center(
                child: CircularProgressIndicator(
                  color: CyberpunkColors.orangePrimary,
                ),
              )
            : _error != null && _results.isEmpty
            ? _buildErrorState()
            : _results.isEmpty && _lastQuery.isNotEmpty
            ? _buildNoResults()
            : _results.isEmpty
            ? _buildEmptyState()
            : _buildResults(),
      ),
    );
  }

  Widget _buildEmptyState() {
    return Center(
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Icon(
            Icons.search_outlined,
            size: 64,
            color: CyberpunkColors.orangeDark,
          ),
          const SizedBox(height: 16),
          Text(
            'search across sessions, tasks, memories, and plans',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangeDark,
            ),
            textAlign: TextAlign.center,
          ),
        ],
      ),
    );
  }

  Widget _buildNoResults() {
    return Center(
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Icon(Icons.search_off, size: 48, color: CyberpunkColors.orangeDark),
          const SizedBox(height: 16),
          Text(
            'no results for "$_lastQuery"',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangeDark,
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildErrorState() {
    return Center(
      child: Column(
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Icon(
            Icons.error_outline,
            size: 48,
            color: CyberpunkColors.orangeDark,
          ),
          const SizedBox(height: 16),
          Text(
            _error!,
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangeDark,
            ),
            textAlign: TextAlign.center,
          ),
        ],
      ),
    );
  }

  Widget _buildResults() {
    // Group results by type
    final grouped = <SearchResultType, List<SearchResultItem>>{};
    for (final result in _results) {
      grouped.putIfAbsent(result.type, () => []).add(result);
    }

    return ListView.builder(
      itemCount: grouped.length,
      itemBuilder: (context, index) {
        final type = grouped.keys.elementAt(index);
        final results = grouped[type]!;

        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            // Type header
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
              child: Text(
                type.displayName,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.orangePrimary,
                  fontWeight: FontWeight.bold,
                ),
              ),
            ),
            // Results of this type
            ...results.map((result) => _buildResultTile(result)),
          ],
        );
      },
    );
  }

  Widget _buildResultTile(SearchResultItem result) {
    final hasRelevance = result.relevance > 0.0;
    return ListTile(
      title: Text(
        result.title,
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangeBright,
        ),
      ),
      subtitle: result.snippet.isNotEmpty
          ? Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                if (result.snippet.isNotEmpty)
                  Text(
                    result.snippet,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.active.textMuted,
                    ),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                  ),
                if (hasRelevance)
                  Padding(
                    padding: const EdgeInsets.only(top: 2),
                    child: Text(
                      'relevance: ${(result.relevance * 100).toStringAsFixed(0)}%',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.active.textMuted,
                        fontStyle: FontStyle.italic,
                      ),
                    ),
                  ),
              ],
            )
          : null,
      onTap: () => _navigateToResult(result),
    );
  }

  /// Navigate to the appropriate view based on result type.
  ///
  /// - session: fetch raw session JSON, construct a [Session], set as
  ///   active, load messages, navigate to chat.
  /// - message: parse `sessionID:msgID` from [result.id], navigate to
  ///   the parent session and scroll to the specific message.
  /// - task: select the matching task (activeTaskProvider), then navigate
  ///   to the tasks tab so the detail pane opens on it.
  /// - memory: navigate to the memory tool panel.
  /// - plan: select the matching plan (selectedPlanIdProvider), then
  ///   navigate to the plans tab so its row/detail show as selected.
  Future<void> _navigateToResult(SearchResultItem result) async {
    switch (result.type) {
      case SearchResultType.session:
        await _navigateToSession(result.id);
        break;
      case SearchResultType.message:
        // Prefer the explicit session_id field (server-provided);
        // fall back to parsing the legacy "sessionID:msgID" id format.
        var sessionId = result.sessionId;
        var messageId = '';
        if (sessionId.isNotEmpty) {
          // id remains "sessionID:msgID"; take the message part.
          final parts = result.id.split(':');
          messageId = parts.length >= 2 ? parts[1] : result.id;
        } else {
          final parts = result.id.split(':');
          if (parts.length >= 2) {
            sessionId = parts.first;
            messageId = parts[1];
          } else {
            // Fallback: treat the whole id as a session id.
            sessionId = result.id;
          }
        }
        await _navigateToSession(sessionId, messageId: messageId);
        break;
      case SearchResultType.task:
        await _selectTask(result.id);
        if (!mounted) return;
        context.go('/tasks');
        break;
      case SearchResultType.memory:
        context.go('/tools/memory');
        break;
      case SearchResultType.plan:
        // The plans surface reads selection from the app-scope provider, and
        // its rows are scoped to the effective project. Resolve the target
        // plan's project first so a cross-project result is visible on
        // arrival (#356, #444), then select it and navigate.
        String? projectId;
        try {
          final raw = await _sdkClient.getPlan(result.id);
          final value = raw['project_id'];
          if (value is String && value.isNotEmpty) projectId = value;
        } catch (e) {
          debugPrint(
            '[search_panel] plan project lookup failed for ${result.id}: $e',
          );
        }
        if (!mounted) return;
        if (projectId != null) {
          // One app-wide project context: adopt the target plan's project as
          // the active project so the shell top bar, plans, tasks, overwatch
          // and sessions all agree on arrival.
          Project? project;
          try {
            final projects = await ref.read(projectsListProvider.future);
            for (final p in projects) {
              if (p.id == projectId) {
                project = p;
                break;
              }
            }
          } catch (e) {
            debugPrint(
              '[search_panel] project catalog lookup failed for $projectId: $e',
            );
          }
          if (!mounted) return;
          ref.read(activeProjectProvider.notifier).state =
              project ?? Project(id: projectId, name: projectId);
        }
        ref.read(selectedPlanIdProvider.notifier).state = result.id;
        context.go('/plans');
        break;
    }
  }

  /// Select a task result's target in [activeTaskProvider].
  ///
  /// Prefers an already-loaded task row; otherwise fetches the task document
  /// so the detail pane receives the authoritative shape. A failed fetch
  /// leaves the tasks surface unselected but still navigates.
  Future<void> _selectTask(String id) async {
    for (final task in ref.read(taskProvider).tasks) {
      if (task.id == id) {
        ref.read(activeTaskProvider.notifier).state = task;
        return;
      }
    }
    try {
      final raw = await _sdkClient.getTask(id);
      if (!mounted) return;
      ref.read(activeTaskProvider.notifier).state = Task.fromJson(raw);
    } catch (e) {
      debugPrint('[search_panel] task selection failed for $id: $e');
      if (!mounted) return;
      showStatusMessage(ref, 'failed to select task: ${surfaceErrorLine(e)}');
    }
  }

  /// Fetch a session by ID, set it as active, and navigate to chat.
  /// If [messageId] is provided, requests ChatMessageList to scroll to
  /// that message once messages have loaded.
  /// Prompts for project binding if the session has no project context.
  Future<void> _navigateToSession(String sessionId, {String? messageId}) async {
    try {
      final raw = await _sdkClient.getSession(sessionId);
      if (!mounted) return;
      final session = Session.fromJson(raw);
      // Set the pending scroll target before loadMessages so ChatMessageList
      // sees it on its first build with the new session's messages.
      if (messageId != null && messageId.isNotEmpty) {
        ref.read(pendingScrollMessageProvider(session.id).notifier).state =
            messageId;
      }

      // Check project binding and prompt if needed. The callbacks mirror
      // sessions_list: onSkip proceeds with the session unbound, and
      // onProjectBound re-reads the session so the chat tab's status bar
      // shows the freshly bound project instead of a stale copy.
      final proceed = await SessionProjectChecker.checkAndPrompt(
        context: context,
        ref: ref,
        session: session,
        onSkip: () {},
        onProjectBound: (cwd) async {
          // project.set resolved server-side; refresh the local copy so
          // the activated session carries the new binding.
          try {
            final fresh = await _sdkClient.getSession(session.id);
            if (!mounted) return;
            ref.read(activeSessionProvider.notifier).state = Session.fromJson(
              fresh,
            );
          } catch (_) {
            // Refresh is best-effort; the daemon-side bind stands either way.
          }
        },
      );
      if (!proceed || !mounted) return;

      ref.read(activeSessionProvider.notifier).state = session;
      ref.read(chatProvider(session.id).notifier);
      context.go('/');
    } catch (e) {
      // If the session fetch fails, fall back to the sessions list rather
      // than stranding the user on the search panel. ERR-09 (2026-12-25):
      // say WHY before bouncing — the silent redirect looked like search
      // had simply decided to navigate.
      if (!mounted) return;
      showStatusMessage(ref, 'failed to open session: ${surfaceErrorLine(e)}');
      context.go('/sessions');
    }
  }
}

/// Private debounce helper — file-local to avoid polluting the public API.
class _Debouncer {
  final Duration delay;
  Timer? _timer;

  _Debouncer({required this.delay});

  void run(VoidCallback action) {
    _timer?.cancel();
    _timer = Timer(delay, action);
  }

  void dispose() {
    _timer?.cancel();
    _timer = null;
  }
}
