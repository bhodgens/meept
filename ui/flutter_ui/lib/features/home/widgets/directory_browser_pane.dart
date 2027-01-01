// Reusable daemon-side directory browser PANE (owner spec, 2026-12-26):
// extracted from new_session_modal.dart's browse body so the project info
// dialog's `change directory...` action reuses the SAME browser widget
// instead of a divergent copy.
//
// The pane rides GET /api/v1/filesystem/browse ([SdkApiClient
// .browseDirectories]) — daemon-side listing, {path, parent, entries}.
// Start directory = projects.base_dir best-effort parsed from the main
// config (JSON5-tolerant regex); on failure the pane starts at the daemon
// home and renders the WHY as a note.
//
// Optional create-folder input (browser spec): a small text field + create
// button POSTs /api/v1/projects/mkdir ([SdkApiClient
// .createDirectoryUnderProjects]) — daemon-side containment under
// projects.base_dir (traversal rejected there), idempotent. The pane
// refreshes on success and surfaces failures inline.
//
// Selection: `use this directory` resolves Navigator.pop(context, path).
//
// Theme: AppPalette roles only; every string lowercase.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';

/// The embedded browser pane: path bar + entries + create-folder input +
/// `use this directory`. Used inside new_session_modal's browse mode AND
/// the standalone dialog (project info `change directory...`).
class DirectoryBrowserPane extends ConsumerStatefulWidget {
  const DirectoryBrowserPane({
    super.key,
    this.initialPath,
    this.allowCreateFolder = false,
    this.cancellable = false,
    this.onSelect,
  });

  /// Explicit start path. Null = resolve projects.base_dir from the main
  /// config (best-effort), falling back to the daemon home.
  final String? initialPath;

  /// Show the optional create-folder input (browser spec: mkdir under the
  /// daemon's projects.base_dir).
  final bool allowCreateFolder;

  /// Render the close affordance (standalone dialog mode).
  final bool cancellable;

  /// Selection callback. When set, `use this directory` hands the path to
  /// [onSelect] instead of Navigator.pop (the embedded mode — the modal
  /// stays mounted and consumes the path itself). Null = pop (dialog mode).
  final ValueChanged<String>? onSelect;

  @override
  ConsumerState<DirectoryBrowserPane> createState() =>
      _DirectoryBrowserPaneState();
}

class _DirectoryBrowserPaneState extends ConsumerState<DirectoryBrowserPane> {
  final _mkdirController = TextEditingController();

  bool _loading = false;
  String? _path;
  String? _parent;
  List<Map<String, dynamic>> _entries = const [];
  String? _error;

  /// Why the browser did not start at projects.base_dir — rendered as a
  /// note above the listing.
  String? _baseDirNote;
  String? _mkdirError;
  bool _creating = false;
  int _highlight = 0;

  @override
  void initState() {
    super.initState();
    if (widget.initialPath != null) {
      unawaited(_load(widget.initialPath));
    } else {
      unawaited(_resolveStart());
    }
  }

  @override
  void dispose() {
    _mkdirController.dispose();
    super.dispose();
  }

  Future<void> _resolveStart() async {
    setState(() {
      _loading = true;
      _baseDirNote = null;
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
              "projects.base_dir not found in the daemon's main config - "
              'starting at the daemon home';
        });
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _baseDirNote =
            'projects.base_dir unavailable (${_shortError(e.toString())}) - '
            'starting at the daemon home';
      });
    }
    await _load(start);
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

  Future<void> _load(String? path) async {
    setState(() {
      _loading = true;
      _error = null;
      _highlight = 0;
    });
    try {
      final result = await ref
          .read(sdkClientProvider)
          .browseDirectories(path: path);
      if (!mounted) return;
      setState(() {
        _path = result['path'] as String?;
        _parent = result['parent'] as String?;
        _entries = ((result['entries'] as List?) ?? const [])
            .whereType<Map>()
            .map((e) => Map<String, dynamic>.from(e))
            .toList();
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = _shortError(e.toString());
        _loading = false;
      });
    }
  }

  Future<void> _createFolder() async {
    final name = _mkdirController.text.trim();
    if (name.isEmpty || _path == null || _creating) return;
    setState(() {
      _creating = true;
      _mkdirError = null;
    });
    try {
      await ref
          .read(sdkClientProvider)
          .createDirectoryUnderProjects(path: name);
      if (!mounted) return;
      setState(() {
        _creating = false;
        _mkdirController.clear();
      });
      await _load(_path);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _creating = false;
        _mkdirError = _shortError(e.toString());
      });
    }
  }

  void _moveHighlight(int delta) {
    setState(() {
      final max = _entries.length - 1;
      _highlight = (_highlight + delta).clamp(0, max < 0 ? 0 : max);
    });
  }

  static String _shortError(String raw) {
    var s = raw.replaceFirst('Exception: ', '').trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 120) s = '${s.substring(0, 117)}…';
    return s;
  }

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    return Shortcuts(
      shortcuts: const <ShortcutActivator, Intent>{
        SingleActivator(LogicalKeyboardKey.arrowDown): _BrowserKeyIntent(
          _BrowserKey.moveDown,
        ),
        SingleActivator(LogicalKeyboardKey.arrowUp): _BrowserKeyIntent(
          _BrowserKey.moveUp,
        ),
        SingleActivator(LogicalKeyboardKey.enter): _BrowserKeyIntent(
          _BrowserKey.activate,
        ),
        SingleActivator(LogicalKeyboardKey.numpadEnter): _BrowserKeyIntent(
          _BrowserKey.activate,
        ),
      },
      child: Actions(
        actions: <Type, Action<Intent>>{
          _BrowserKeyIntent: CallbackAction<_BrowserKeyIntent>(
            onInvoke: (intent) {
              switch (intent.key) {
                case _BrowserKey.moveDown:
                  _moveHighlight(1);
                case _BrowserKey.moveUp:
                  _moveHighlight(-1);
                case _BrowserKey.activate:
                  if (_highlight < _entries.length) {
                    unawaited(_load(_entries[_highlight]['path'] as String?));
                  }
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
            Flexible(child: _body(palette)),
            _foot(palette),
          ],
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
            'directories',
            style: TextStyle(
              fontSize: 13,
              fontWeight: FontWeight.w700,
              color: palette.textPrimary,
            ),
          ),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              'pick a directory',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 10, color: palette.textMuted),
            ),
          ),
          if (widget.cancellable)
            Semantics(
              button: true,
              label: 'cancel directory browse',
              child: InkWell(
                key: const ValueKey('browser-cancel'),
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

  Widget _body(AppPalette palette) {
    final children = <Widget>[];
    if (_baseDirNote != null) {
      children.add(
        Padding(
          padding: const EdgeInsets.fromLTRB(14, 10, 14, 4),
          child: Text(
            _baseDirNote!,
            key: const ValueKey('browser-basedir-note'),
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
            if (_parent != null && _parent!.isNotEmpty)
              Semantics(
                button: true,
                label: 'parent directory',
                child: InkWell(
                  key: const ValueKey('browse-parent'),
                  onTap: () => _load(_parent),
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
                  _path ?? '…',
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

    if (_loading) {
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
    } else if (_error != null) {
      children.add(
        Padding(
          padding: const EdgeInsets.all(14),
          child: Text(
            'directory unavailable: $_error',
            style: TextStyle(fontSize: 11, color: palette.error),
          ),
        ),
      );
    } else if (_entries.isEmpty) {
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
      for (var i = 0; i < _entries.length; i++) {
        final e = _entries[i];
        final name = e['name'] as String? ?? '';
        children.add(
          Semantics(
            button: true,
            label: 'open directory $name',
            child: InkWell(
              key: ValueKey('browse-entry-$name'),
              onTap: () => _load(e['path'] as String?),
              child: Container(
                padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 6),
                margin: const EdgeInsets.symmetric(horizontal: 8),
                decoration: BoxDecoration(
                  color: i == _highlight ? palette.surfaceAlt : null,
                  border: Border.all(
                    color: i == _highlight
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

    // Optional create-folder input (browser spec): mkdir under the
    // daemon's projects.base_dir, containment enforced daemon-side.
    if (widget.allowCreateFolder && _path != null && !_loading) {
      children.add(
        Padding(
          padding: const EdgeInsets.fromLTRB(10, 8, 10, 0),
          child: Row(
            children: [
              Expanded(
                child: TextField(
                  key: const ValueKey('browser-mkdir-input'),
                  controller: _mkdirController,
                  style: TextStyle(fontSize: 12, color: palette.textPrimary),
                  decoration: InputDecoration(
                    isDense: true,
                    hintText: 'create folder under projects.base_dir…',
                    hintStyle: TextStyle(
                      fontSize: 11,
                      color: palette.textMuted,
                    ),
                    errorText: _mkdirError,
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
                  onSubmitted: (_) => unawaited(_createFolder()),
                ),
              ),
              const SizedBox(width: 8),
              Semantics(
                button: true,
                label: 'create folder',
                child: InkWell(
                  key: const ValueKey('browser-mkdir-create'),
                  onTap: _creating ? null : () => unawaited(_createFolder()),
                  child: Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 10,
                      vertical: 8,
                    ),
                    decoration: BoxDecoration(
                      border: Border.all(color: palette.border),
                      borderRadius: BorderRadius.circular(6),
                    ),
                    child: _creating
                        ? const SizedBox(
                            width: 12,
                            height: 12,
                            child: CircularProgressIndicator(strokeWidth: 2),
                          )
                        : Icon(
                            Icons.create_new_folder,
                            size: 15,
                            color: palette.textMuted,
                          ),
                  ),
                ),
              ),
            ],
          ),
        ),
      );
    }

    // `use this directory` select.
    children.add(
      Padding(
        padding: const EdgeInsets.fromLTRB(10, 10, 10, 8),
        child: Semantics(
          button: true,
          label: 'use this directory as the project',
          child: InkWell(
            key: const ValueKey('browse-use-directory'),
            onTap: (_path != null && !_loading)
                ? () {
                    if (widget.onSelect != null) {
                      widget.onSelect!(_path!);
                    } else {
                      Navigator.of(context).pop(_path);
                    }
                  }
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
        '↑↓ navigate · ↵ open · esc close',
        style: TextStyle(fontSize: 10, color: palette.textMuted),
      ),
    );
  }
}

/// Internal shortcut intent for the browser's keyboard contract.
enum _BrowserKey { moveDown, moveUp, activate }

class _BrowserKeyIntent extends Intent {
  const _BrowserKeyIntent(this.key);
  final _BrowserKey key;
}
