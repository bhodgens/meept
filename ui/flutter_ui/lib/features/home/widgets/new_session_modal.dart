// The session column's `+ new` modal (owner decision 2026-12-26, mockup
// 203-modal-browser).
//
// REPLACES new_session_menu.dart (dropdown, deleted): `+ new` now opens this
// centered modal instead of the anchored dropdown. Order of entries:
//
//   1. `auto`      — the DEFAULT/TOP option, distinct styling + `recommended`
//                    tag. Creates the session with NO explicit project (null
//                    projectId, null cwd) so the daemon's detection path
//                    decides. When the daemon's auto-mint lands (parallel
//                    wave) these sessions auto-bind; until then `auto` and
//                    `no project` carry the identical wire payload and differ
//                    only in intent.
//   2. RECENT      — daemon recents (project.readdir `recents`, top 5)
//                    matched against the project list, pinned above
//                    ALL PROJECTS. Best-effort: a readdir failure just hides
//                    the section.
//   3. ALL PROJECTS
//   4. `no project` — dashed-border card, unbound scratch session.
//   5. `+ new project…` — flips the modal into the directory browser.
//
// The browser rides the daemon's GET /api/v1/filesystem/browse RPC
// ([SdkApiClient.browseDirectories]) — the same listing the settings
// DirectoryBrowserDialog uses. NOTE: the parent brief said "built on the
// readdir client method", but `project.readdir` is a typeahead-shaped RPC
// (prefix matches, no parent navigation, recents-biased);
// filesystem/browse is the daemon's purpose-built browser endpoint
// (path -> {path, parent, entries}) and was already in the client, so it is
// the one used. It is READ-ONLY (GET only, no mkdir route): the browser is
// select-only, no create-subfolder input.
//
// Start directory = the daemon's `projects.base_dir`, best-effort parsed out
// of GET /api/v1/config/main (the only config GET that exposes it; the
// content is JSON5, so a tolerant regex over the projects block — never a
// strict jsonDecode). When the config fetch or the parse fails, the browser
// still opens from the daemon's home directory and the WHY renders as a note.
//
// Keyboard: the search field auto-focuses; Shortcuts+Actions sit INSIDE the
// dialog (nearer the focus than WidgetsApp's DefaultTextEditingShortcuts, so
// they win the arrow keys) for arrows = move highlight, Enter = create, Esc =
// cancel. Scrim tap and the ✕ button cancel too. Semantics on every control.
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart';
import '../../../providers/providers.dart';
import '../../../providers/status_message_provider.dart'
    show StatusMessageReader, showStatusMessage;
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';

/// Selection highlight used by the arrows+Enter keyboard contract.
enum _PickKind { auto, project, noProject, newProject }

class _Pickable {
  const _Pickable(this.kind, {this.project});
  final _PickKind kind;
  final Map<String, dynamic>? project;
}

/// Open the modal. Resolves when the modal closes (create or cancel).
Future<void> showNewSessionModal(BuildContext context, WidgetRef ref) {
  final palette = ref.read(paletteProvider);
  return showDialog<void>(
    context: context,
    barrierDismissible: true,
    barrierColor: palette.background.withValues(alpha: 0.62),
    builder: (_) => const NewSessionModal(),
  );
}

class NewSessionModal extends ConsumerStatefulWidget {
  const NewSessionModal({super.key});

  @override
  ConsumerState<NewSessionModal> createState() => _NewSessionModalState();
}

class _NewSessionModalState extends ConsumerState<NewSessionModal> {
  final _searchController = TextEditingController();
  final _searchFocus = FocusNode(debugLabel: 'new-session-search');
  int _highlight = 0;

  List<Map<String, dynamic>>? _projects;
  String? _projectsError;

  /// Daemon recents (project.readdir), matched against [_projects] by
  /// normalised path. Empty on any failure — the section just hides.
  List<Map<String, dynamic>> _recent = const [];

  // --- browse mode (`+ new project…`) ---
  bool _browsing = false;
  bool _browseLoading = false;
  String? _browsePath;
  String? _browseParent;
  List<Map<String, dynamic>> _browseEntries = const [];
  String? _browseError;

  /// Why the browser did not start at projects.base_dir (config fetch or
  /// parse failure) — rendered as a note above the listing.
  String? _baseDirNote;
  int _browseHighlight = 0;

  @override
  void initState() {
    super.initState();
    _searchController.addListener(() => setState(() => _highlight = 0));
    unawaited(_fetchProjects());
  }

  @override
  void dispose() {
    _searchController.dispose();
    _searchFocus.dispose();
    super.dispose();
  }

  Future<void> _fetchProjects() async {
    List<Map<String, dynamic>>? projects;
    String? error;
    List<Map<String, dynamic>> recent = const [];
    try {
      projects = await ref.read(sdkClientProvider).listProjects();
    } catch (e) {
      error = _shortError(e.toString());
    }
    if (projects != null) {
      // Best-effort recents: `project.readdir` with no prefix returns the
      // top-5 recently-used project paths. A failure here never blocks the
      // modal — the RECENT section just stays hidden.
      try {
        final raw = await ref
            .read(sdkClientProvider)
            .readdirProject(prefix: null);
        final recents = (raw['recents'] as List?) ?? const [];
        final byPath = <String, Map<String, dynamic>>{};
        for (final p in projects) {
          final lp = p['local_path'];
          if (lp is String && lp.isNotEmpty) {
            byPath[_normalise(lp)] = p;
          }
        }
        recent = [
          for (final r in recents)
            if (r is String && byPath.containsKey(_normalise(r)))
              byPath[_normalise(r)]!,
        ];
      } catch (_) {}
    }
    if (!mounted) return;
    setState(() {
      _projects = projects;
      _projectsError = error;
      _recent = recent;
    });
  }

  /// Trim a failure to one status-line-sized sentence (same shape as
  /// SessionsList._shortCreateError).
  static String _shortError(String raw) {
    var s = raw.replaceFirst('Exception: ', '').trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 120) s = '${s.substring(0, 117)}…';
    return s;
  }

  static String _normalise(String p) {
    var n = p.trim();
    while (n.length > 1 && n.endsWith('/')) {
      n = n.substring(0, n.length - 1);
    }
    return n.toLowerCase();
  }

  // -------------------------------------------------------------------------
  // Pickables + filtering
  // -------------------------------------------------------------------------

  List<_Pickable> get _pickables {
    final q = _searchController.text.trim().toLowerCase();
    final result = <_Pickable>[
      // `auto` is ALWAYS visible — it is the default and never filters out.
      const _Pickable(_PickKind.auto),
    ];
    final projects = _projects ?? const <Map<String, dynamic>>[];
    bool matches(Map<String, dynamic> p) {
      if (q.isEmpty) return true;
      final name = (p['name'] as String?) ?? '';
      final path = (p['local_path'] as String?) ?? '';
      return name.toLowerCase().contains(q) || path.toLowerCase().contains(q);
    }

    final recent = _recent.where(matches).toList();
    final all = projects.where(matches).toList();
    final noProjectMatches =
        q.isEmpty || 'no project unbound none scratch'.contains(q);
    if (recent.isEmpty && all.isEmpty && !noProjectMatches) {
      // Everything below `auto` filtered out — the empty state renders and
      // the keyboard highlight stays parked on `auto`.
      return result;
    }
    if (recent.isNotEmpty) {
      for (final p in recent) {
        result.add(_Pickable(_PickKind.project, project: p));
      }
    }
    if (all.isNotEmpty) {
      for (final p in all) {
        // Skip projects already shown as recent, keeping list order stable.
        if (recent.contains(p)) continue;
        result.add(_Pickable(_PickKind.project, project: p));
      }
    }
    if (noProjectMatches) {
      result.add(const _Pickable(_PickKind.noProject));
    }
    if (q.isEmpty) {
      // `+ new project…` only in the unfiltered view: it is an escape hatch,
      // not a search result.
      result.add(const _Pickable(_PickKind.newProject));
    }
    return result;
  }

  bool get _showEmptyState {
    final q = _searchController.text.trim().toLowerCase();
    if (q.isEmpty || _projects == null) return false;
    return _pickables.length == 1; // only `auto` survived
  }

  // -------------------------------------------------------------------------
  // Creation
  // -------------------------------------------------------------------------

  Future<void> _create({_Pickable? pick, String? projectPath}) async {
    // Capture the container-bound providers BEFORE Navigator.pop: the modal
    // unmounts, and showStatusMessage's auto-clear Timer (plus the awaited
    // create below) would otherwise touch a disposed element's ref.
    // uncontrolledProviderContainer resolves the app's root scope.
    final container = ProviderScope.containerOf(context, listen: false);
    Navigator.of(context).pop();
    String? projectId;
    String? cwd;
    if (projectPath != null) {
      // Directory-browser select: the daemon's session create resolves the
      // client CWD through ProjectManager.CreateOrResolve, minting or
      // loading the project for that path (internal/services/
      // session_service.go — ProjectID empty -> CWD-based resolution).
      cwd = projectPath;
    } else if (pick != null) {
      switch (pick.kind) {
        case _PickKind.project:
          projectId = pick.project?['id'] as String?;
          if (projectId == null || projectId.isEmpty) {
            // Malformed project entry (no id in the list payload) — never
            // POST an empty binding the daemon would resolve as "no
            // project" silently.
            showStatusMessage(
              _ContainerRef(container),
              'create failed: project has no id',
            );
            return;
          }
        case _PickKind.auto:
        case _PickKind.noProject:
          // NO explicit project: null projectId, null cwd, so the daemon's
          // detection path decides. When the daemon auto-mint lands, `auto`
          // sessions bind to the minted project automatically.
          break;
        case _PickKind.newProject:
          return; // handled through the browser path
      }
    }
    final session = await container
        .read(sessionProvider.notifier)
        .createSession('new session', projectId: projectId, cwd: cwd);
    if (session == null) {
      final error =
          container.read(sessionProvider).error ?? 'failed to create session';
      showStatusMessage(
        _ContainerRef(container),
        'create failed: ${_shortError(error)}',
      );
      return;
    }
    container.read(activeSessionProvider.notifier).state = session;
    // NO navigation and NO success status: activation IS the feedback (the
    // chat pane follows [activeSessionProvider]).
  }

  // -------------------------------------------------------------------------
  // Directory browser
  // -------------------------------------------------------------------------

  Future<void> _enterBrowse() async {
    setState(() {
      _browsing = true;
      _browseLoading = true;
      _browseError = null;
      _baseDirNote = null;
      _browseHighlight = 0;
    });
    String? start;
    try {
      final cfg = await ref.read(sdkClientProvider).getMainConfig();
      final base = _parseBaseDir(cfg.content);
      if (base != null) {
        start = await _expandTilde(base);
        if (!mounted) return;
      } else {
        if (!mounted) return;
        setState(() {
          _baseDirNote =
              "projects.base_dir not found in the daemon's main config — "
              'starting at the daemon home';
        });
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _baseDirNote =
            'projects.base_dir unavailable (${_shortError(e.toString())}) — '
            'starting at the daemon home';
      });
    }
    await _loadBrowse(start);
  }

  /// Best-effort `projects.base_dir` extraction from the JSON5 main config:
  /// a tolerant regex over the text (never a strict jsonDecode — JSON5
  /// allows comments, unquoted keys and trailing commas). Prefers the match
  /// inside the projects block, falls back to the first `base_dir` anywhere.
  static String? _parseBaseDir(String content) {
    final projectsAt = content.indexOf('projects');
    final window = projectsAt >= 0 ? content.substring(projectsAt) : content;
    for (final re in [
      RegExp(r'base_dir"\s*:\s*"([^"]+)"'),
      RegExp(r'base_dir\s*:\s*"([^"]+)"'),
    ]) {
      final m = re.firstMatch(window) ?? re.firstMatch(content);
      if (m != null && m.group(1) != null && m.group(1)!.isNotEmpty) {
        return m.group(1);
      }
    }
    return null;
  }

  /// `~` in a daemon config is the DAEMON's home, not the client's: resolve
  /// it via filesystem/browse's implicit default (empty path = daemon home,
  /// answered with the absolute path).
  Future<String?> _expandTilde(String base) async {
    if (!base.startsWith('~')) return base;
    final home = await ref.read(sdkClientProvider).browseDirectories();
    if (!mounted) return null;
    final homePath = home['path'];
    if (homePath is! String || homePath.isEmpty) return null;
    final rest = base.length > 1 ? base.substring(1) : '';
    return '$homePath$rest';
  }

  Future<void> _loadBrowse(String? path) async {
    setState(() {
      _browseLoading = true;
      _browseError = null;
      _browseHighlight = 0;
    });
    try {
      final result = await ref
          .read(sdkClientProvider)
          .browseDirectories(path: path);
      if (!mounted) return;
      setState(() {
        _browsePath = result['path'] as String?;
        _browseParent = result['parent'] as String?;
        _browseEntries = ((result['entries'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => Map<String, dynamic>.from(e))
            .toList();
        _browseLoading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _browseError = _shortError(e.toString());
        _browseLoading = false;
      });
    }
  }

  // -------------------------------------------------------------------------
  // Keyboard (arrows + Enter + Escape), winning over text-editing shortcuts
  // -------------------------------------------------------------------------

  void _moveHighlight(int delta) {
    setState(() {
      if (_browsing) {
        final max = _browseEntries.length - 1;
        _browseHighlight = (_browseHighlight + delta).clamp(
          0,
          max < 0 ? 0 : max,
        );
      } else {
        final max = _pickables.length - 1;
        _highlight = (_highlight + delta).clamp(0, max < 0 ? 0 : max);
      }
    });
  }

  void _activateHighlighted() {
    if (_browsing) {
      if (_browseHighlight < _browseEntries.length) {
        _loadBrowse(_browseEntries[_browseHighlight]['path'] as String?);
      }
      return;
    }
    final picks = _pickables;
    if (_highlight < picks.length) {
      unawaited(_create(pick: picks[_highlight]));
    }
  }

  // -------------------------------------------------------------------------
  // Build
  // -------------------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    return Dialog(
      backgroundColor: palette.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: palette.border),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 480, maxHeight: 600),
        child: Shortcuts(
          shortcuts: const <ShortcutActivator, Intent>{
            SingleActivator(LogicalKeyboardKey.arrowDown): _ModalKeyIntent(
              _ModalKey.moveDown,
            ),
            SingleActivator(LogicalKeyboardKey.arrowUp): _ModalKeyIntent(
              _ModalKey.moveUp,
            ),
            SingleActivator(LogicalKeyboardKey.enter): _ModalKeyIntent(
              _ModalKey.activate,
            ),
            SingleActivator(LogicalKeyboardKey.numpadEnter): _ModalKeyIntent(
              _ModalKey.activate,
            ),
            SingleActivator(LogicalKeyboardKey.escape): _ModalKeyIntent(
              _ModalKey.cancel,
            ),
          },
          child: Actions(
            actions: <Type, Action<Intent>>{
              _ModalKeyIntent: CallbackAction<_ModalKeyIntent>(
                onInvoke: (intent) {
                  switch (intent.key) {
                    case _ModalKey.moveDown:
                      _moveHighlight(1);
                    case _ModalKey.moveUp:
                      _moveHighlight(-1);
                    case _ModalKey.activate:
                      _activateHighlighted();
                    case _ModalKey.cancel:
                      Navigator.of(context).pop();
                  }
                  return null;
                },
              ),
            },
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _head(palette),
                if (!_browsing) _searchField(palette),
                Flexible(
                  child: _browsing
                      ? _browseBody(palette)
                      : _pickerBody(palette),
                ),
                _foot(palette),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _head(AppPalette palette) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Row(
        children: [
          Text(
            _browsing ? 'new project directory' : 'new session',
            style: TextStyle(
              fontSize: 13,
              fontWeight: FontWeight.w700,
              color: palette.textPrimary,
            ),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              _browsing
                  ? 'pick a directory to mint or load'
                  : 'pick a project corpus',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 10, color: palette.textMuted),
            ),
          ),
          Semantics(
            button: true,
            label: 'cancel new session',
            child: InkWell(
              key: const ValueKey('new-session-close'),
              onTap: () => Navigator.of(context).pop(),
              child: Padding(
                padding: const EdgeInsets.all(4),
                child: Icon(Icons.close, size: 16, color: palette.textMuted),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _searchField(AppPalette palette) {
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 10, 14, 8),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: TextField(
        controller: _searchController,
        focusNode: _searchFocus,
        autofocus: true,
        style: TextStyle(fontSize: 13, color: palette.textPrimary),
        decoration: InputDecoration(
          isDense: true,
          hintText: 'filter projects…',
          hintStyle: TextStyle(fontSize: 13, color: palette.textMuted),
          border: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.border),
          ),
          enabledBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.border),
          ),
          focusedBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.primary),
          ),
          contentPadding: const EdgeInsets.symmetric(
            horizontal: 10,
            vertical: 8,
          ),
        ),
      ),
    );
  }

  Widget _pickerBody(AppPalette palette) {
    final picks = _pickables;
    final sessions = ref.watch(sessionProvider).sessions;
    final children = <Widget>[];

    if (_projects == null && _projectsError == null) {
      children.add(
        const Padding(
          padding: EdgeInsets.all(18),
          child: Center(
            child: SizedBox(
              width: 16,
              height: 16,
              child: CircularProgressIndicator(strokeWidth: 2),
            ),
          ),
        ),
      );
    } else if (_projectsError != null) {
      children.add(
        Padding(
          padding: const EdgeInsets.fromLTRB(14, 12, 14, 4),
          child: Text(
            'projects unavailable: $_projectsError',
            style: TextStyle(fontSize: 11, color: palette.error),
          ),
        ),
      );
    }

    String? lastSection;
    for (var i = 0; i < picks.length; i++) {
      final pick = picks[i];
      final section = switch (pick.kind) {
        _PickKind.auto => null,
        _PickKind.project =>
          _recent.contains(pick.project) ? 'recent' : 'all projects',
        _PickKind.noProject => 'other',
        _PickKind.newProject => null,
      };
      if (section != null && section != lastSection) {
        lastSection = section;
        children.add(
          _sectionHeader(palette, section, starred: section == 'recent'),
        );
      }
      children.add(
        _pickRow(
          palette,
          pick: pick,
          highlighted: i == _highlight,
          sessionCount: _sessionCountFor(pick, sessions),
        ),
      );
    }

    if (_showEmptyState) {
      children.add(
        Padding(
          padding: const EdgeInsets.symmetric(vertical: 18),
          child: Text(
            'no projects match',
            key: const ValueKey('new-session-no-match'),
            textAlign: TextAlign.center,
            style: TextStyle(fontSize: 12, color: palette.textMuted),
          ),
        ),
      );
    }

    return ListView(
      padding: const EdgeInsets.fromLTRB(8, 6, 8, 10),
      shrinkWrap: true,
      children: children,
    );
  }

  int _sessionCountFor(_Pickable pick, List<Session> sessions) {
    if (pick.kind != _PickKind.project) return 0;
    final id = pick.project?['id'] as String?;
    final path = pick.project?['local_path'] as String? ?? '';
    return sessions
        .where(
          (s) =>
              s.projectId == id ||
              (path.isNotEmpty &&
                  (s.projectPath ?? '').toLowerCase() == _normalise(path)),
        )
        .length;
  }

  Widget _sectionHeader(
    AppPalette palette,
    String label, {
    bool starred = false,
  }) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(7, 8, 7, 3),
      child: Row(
        children: [
          if (starred)
            Padding(
              padding: const EdgeInsets.only(right: 5),
              child: Icon(Icons.star, size: 10, color: palette.warning),
            ),
          Text(
            label.toUpperCase(),
            style: TextStyle(
              fontSize: 10,
              letterSpacing: 0.7,
              color: palette.textMuted,
            ),
          ),
        ],
      ),
    );
  }

  Widget _pickRow(
    AppPalette palette, {
    required _Pickable pick,
    required bool highlighted,
    required int sessionCount,
  }) {
    final VoidCallback onTap;
    String keyName;
    String semantics;
    Widget row;
    switch (pick.kind) {
      case _PickKind.auto:
        keyName = 'new-session-auto';
        semantics = 'auto project, recommended default';
        onTap = () => _create(pick: pick);
        row = _autoRow(palette);
      case _PickKind.project:
        final name =
            (pick.project?['name'] as String?) ??
            pick.project?['id'] as String? ??
            '';
        final path = (pick.project?['local_path'] as String?) ?? '';
        final recent = _recent.contains(pick.project);
        keyName = 'new-session-project-$name';
        semantics = 'create session in project $name';
        onTap = () => _create(pick: pick);
        row = _projectRow(
          palette,
          name: name,
          path: path,
          recent: recent,
          sessionCount: sessionCount,
        );
      case _PickKind.noProject:
        keyName = 'new-session-no-project';
        semantics = 'no project, unbound scratch session';
        onTap = () => _create(pick: pick);
        row = _noProjectRow(palette);
      case _PickKind.newProject:
        keyName = 'new-session-new-project';
        semantics = 'browse for a new project directory';
        onTap = _enterBrowse;
        row = _newProjectRow(palette);
    }
    return Semantics(
      button: true,
      label: semantics,
      selected: highlighted,
      child: InkWell(
        key: ValueKey(keyName),
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 7),
          decoration: BoxDecoration(
            color: highlighted ? palette.surfaceAlt : null,
            border: Border.all(
              color: highlighted
                  ? palette.primary
                  : palette.border.withValues(alpha: 0),
            ),
            borderRadius: BorderRadius.circular(6),
          ),
          child: row,
        ),
      ),
    );
  }

  /// The `auto` default: distinct filled styling + `recommended` tag +
  /// self-explanatory sub-line.
  Widget _autoRow(AppPalette palette) {
    return Row(
      children: [
        Container(
          width: 24,
          height: 24,
          decoration: BoxDecoration(
            color: palette.primary.withValues(alpha: 0.14),
            border: Border.all(color: palette.primary),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Icon(Icons.auto_awesome, size: 13, color: palette.primary),
        ),
        const SizedBox(width: 9),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Text(
                    'auto',
                    style: TextStyle(
                      fontSize: 12.5,
                      fontWeight: FontWeight.w700,
                      color: palette.primary,
                    ),
                  ),
                  const SizedBox(width: 6),
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 4,
                      vertical: 1,
                    ),
                    decoration: BoxDecoration(
                      color: palette.primary,
                      borderRadius: BorderRadius.circular(3),
                    ),
                    child: Text(
                      'recommended',
                      style: TextStyle(
                        fontSize: 8.5,
                        fontWeight: FontWeight.w700,
                        color: palette.background,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 1),
              Text(
                'let meept pick or mint the project',
                style: TextStyle(fontSize: 10, color: palette.textMuted),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _projectRow(
    AppPalette palette, {
    required String name,
    required String path,
    required bool recent,
    required int sessionCount,
  }) {
    return Row(
      children: [
        Container(
          width: 24,
          height: 24,
          decoration: BoxDecoration(
            border: Border.all(color: palette.border),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Icon(Icons.folder, size: 13, color: palette.textMuted),
        ),
        const SizedBox(width: 9),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Flexible(
                    child: Text(
                      name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12.5,
                        fontWeight: FontWeight.w600,
                        color: palette.textPrimary,
                      ),
                    ),
                  ),
                  if (recent) ...[
                    const SizedBox(width: 6),
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 3,
                        vertical: 0,
                      ),
                      decoration: BoxDecoration(
                        border: Border.all(color: palette.warning),
                        borderRadius: BorderRadius.circular(3),
                      ),
                      child: Text(
                        'recent',
                        style: TextStyle(
                          fontSize: 8.5,
                          fontWeight: FontWeight.w700,
                          color: palette.warning,
                        ),
                      ),
                    ),
                  ],
                ],
              ),
              const SizedBox(height: 1),
              Text(
                path,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 10,
                  fontFamily: 'SourceCodePro',
                  color: palette.textMuted,
                ),
              ),
            ],
          ),
        ),
        Text(
          '$sessionCount sessions',
          style: TextStyle(fontSize: 10, color: palette.textMuted),
        ),
      ],
    );
  }

  /// Dashed-border `no project` card (mockup `.p-none`).
  Widget _noProjectRow(AppPalette palette) {
    return Row(
      children: [
        _DashedBox(
          borderColor: palette.border,
          highlightColor: palette.primary,
          child: Icon(
            Icons.remove_circle_outline,
            size: 13,
            color: palette.textMuted,
          ),
        ),
        const SizedBox(width: 10),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'no project',
                style: TextStyle(
                  fontSize: 12.5,
                  fontWeight: FontWeight.w600,
                  color: palette.textPrimary,
                ),
              ),
              const SizedBox(height: 1),
              Text(
                'unbound scratch session — nothing to tie it to',
                style: TextStyle(fontSize: 10.5, color: palette.textMuted),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _newProjectRow(AppPalette palette) {
    return Row(
      children: [
        Container(
          width: 24,
          height: 24,
          decoration: BoxDecoration(
            border: Border.all(color: palette.border),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Icon(
            Icons.create_new_folder,
            size: 13,
            color: palette.textMuted,
          ),
        ),
        const SizedBox(width: 9),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                '+ new project…',
                style: TextStyle(
                  fontSize: 12.5,
                  fontWeight: FontWeight.w600,
                  color: palette.textPrimary,
                ),
              ),
              const SizedBox(height: 1),
              Text(
                'browse the daemon filesystem and pick the project root',
                style: TextStyle(fontSize: 10, color: palette.textMuted),
              ),
            ],
          ),
        ),
      ],
    );
  }

  // -------------------------------------------------------------------------
  // Browse body
  // -------------------------------------------------------------------------

  Widget _browseBody(AppPalette palette) {
    final children = <Widget>[];
    if (_baseDirNote != null) {
      children.add(
        Padding(
          padding: const EdgeInsets.fromLTRB(14, 10, 14, 4),
          child: Text(
            _baseDirNote!,
            key: const ValueKey('new-session-basedir-note'),
            style: TextStyle(fontSize: 10.5, color: palette.warning),
          ),
        ),
      );
    }
    // Path bar: parent link + current path (mono).
    children.add(
      Padding(
        padding: const EdgeInsets.fromLTRB(10, 8, 10, 4),
        child: Row(
          children: [
            if (_browseParent != null && _browseParent!.isNotEmpty)
              Semantics(
                button: true,
                label: 'parent directory',
                child: InkWell(
                  key: const ValueKey('browse-parent'),
                  onTap: () => _loadBrowse(_browseParent),
                  child: Padding(
                    padding: const EdgeInsets.all(4),
                    child: Icon(
                      Icons.arrow_upward,
                      size: 16,
                      color: palette.textMuted,
                    ),
                  ),
                ),
              ),
            const SizedBox(width: 8),
            Expanded(
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                decoration: BoxDecoration(
                  border: Border.all(color: palette.border),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Text(
                  _browsePath ?? '…',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 11,
                    fontFamily: 'SourceCodePro',
                    color: palette.textMuted,
                  ),
                ),
              ),
            ),
          ],
        ),
      ),
    );

    if (_browseLoading) {
      children.add(
        const Padding(
          padding: EdgeInsets.all(18),
          child: Center(
            child: SizedBox(
              width: 16,
              height: 16,
              child: CircularProgressIndicator(strokeWidth: 2),
            ),
          ),
        ),
      );
    } else if (_browseError != null) {
      children.add(
        Padding(
          padding: const EdgeInsets.all(14),
          child: Text(
            'directory unavailable: $_browseError',
            style: TextStyle(fontSize: 11, color: palette.error),
          ),
        ),
      );
    } else if (_browseEntries.isEmpty) {
      children.add(
        Padding(
          padding: const EdgeInsets.all(14),
          child: Text(
            'no subdirectories',
            style: TextStyle(fontSize: 11, color: palette.textMuted),
          ),
        ),
      );
    } else {
      for (var i = 0; i < _browseEntries.length; i++) {
        final e = _browseEntries[i];
        final name = e['name'] as String? ?? '';
        children.add(
          Semantics(
            button: true,
            label: 'open directory $name',
            child: InkWell(
              key: ValueKey('browse-entry-$name'),
              onTap: () => _loadBrowse(e['path'] as String?),
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 6),
                margin: const EdgeInsets.symmetric(horizontal: 8),
                decoration: BoxDecoration(
                  color: i == _browseHighlight ? palette.surfaceAlt : null,
                  border: Border.all(
                    color: i == _browseHighlight
                        ? palette.primary
                        : palette.border.withValues(alpha: 0),
                  ),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Row(
                  children: [
                    Icon(Icons.folder, size: 13, color: palette.textMuted),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 12,
                          color: palette.textPrimary,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        );
      }
    }

    // `use this directory` select. The filesystem/browse RPC is READ-ONLY
    // (GET, no mkdir route) — select-only, no create-subfolder input.
    children.add(
      Padding(
        padding: const EdgeInsets.fromLTRB(10, 10, 10, 8),
        child: Semantics(
          button: true,
          label: 'use this directory as the new project',
          child: InkWell(
            key: const ValueKey('browse-use-directory'),
            onTap: (_browsePath != null && !_browseLoading)
                ? () => _create(projectPath: _browsePath)
                : null,
            child: Container(
              padding: const EdgeInsets.symmetric(vertical: 8),
              decoration: BoxDecoration(
                color: palette.primary.withValues(alpha: 0.14),
                border: Border.all(color: palette.primary),
                borderRadius: BorderRadius.circular(6),
              ),
              child: Center(
                child: Text(
                  'use this directory',
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w700,
                    color: palette.primary,
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );

    return ListView(
      padding: const EdgeInsets.only(bottom: 4),
      shrinkWrap: true,
      children: children,
    );
  }

  Widget _foot(AppPalette palette) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 7),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border(top: BorderSide(color: palette.border)),
      ),
      child: Text(
        _browsing
            ? '↑↓ navigate · ↵ open · esc cancel · read-only select'
            : '↑↓ navigate · ↵ create · esc cancel',
        style: TextStyle(fontSize: 10, color: palette.textMuted),
      ),
    );
  }
}

/// Internal shortcut intent for the modal's keyboard contract.
enum _ModalKey { moveDown, moveUp, activate, cancel }

class _ModalKeyIntent extends Intent {
  const _ModalKeyIntent(this.key);
  final _ModalKey key;
}

/// A `WidgetRef`-shaped shim over a raw [ProviderContainer], so
/// [showStatusMessage] (which captures the ref across its 2.5 s auto-clear
/// Timer) stays valid after the modal has been popped and unmounted — a real
/// WidgetRef would throw "cannot use ref after dispose" when the timer
/// fires. Read-only: only `read` is used.
class _ContainerRef implements StatusMessageReader {
  _ContainerRef(this._container);
  final ProviderContainer _container;

  @override
  T read<T>(ProviderListenable<T> provider) => _container.read(provider);
}

/// Small dashed-border icon box (Flutter has no native dashed Border; the
/// mockup's `.p-none .ic` is a dashed box).
class _DashedBox extends StatelessWidget {
  const _DashedBox({
    required this.borderColor,
    required this.highlightColor,
    required this.child,
  });

  final Color borderColor;
  final Color highlightColor;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return CustomPaint(
      painter: _DashedRectPainter(color: borderColor),
      child: Container(
        width: 26,
        height: 26,
        alignment: Alignment.center,
        child: child,
      ),
    );
  }
}

class _DashedRectPainter extends CustomPainter {
  const _DashedRectPainter({required this.color});
  final Color color;

  @override
  void paint(Canvas canvas, Size size) {
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1;
    const dash = 3.0;
    const gap = 3.0;
    final rrect = RRect.fromRectAndRadius(
      Offset.zero & size,
      const Radius.circular(6),
    );
    final path = Path()..addRRect(rrect);
    for (final metric in path.computeMetrics()) {
      var dist = 0.0;
      while (dist < metric.length) {
        canvas.drawPath(
          metric.extractPath(dist, (dist + dash).clamp(0.0, metric.length)),
          paint,
        );
        dist += dash + gap;
      }
    }
  }

  @override
  bool shouldRepaint(_DashedRectPainter oldDelegate) =>
      oldDelegate.color != color;
}
