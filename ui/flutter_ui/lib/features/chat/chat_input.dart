import 'dart:async';

import 'package:flutter/foundation.dart' show kIsWeb;

import 'dart:io' show File, FileSystemException; // ignore: web_unsafe_import

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/path_utils.dart' show expandTilde;
import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../core/router.dart' show router;
import '../../core/session_steer.dart' show isReadOnlySession;
import '../../core/slash_commands.dart';
import '../../models/api_models.dart' show Attachment, Session;
import '../../services/sdk_client.dart' show SdkApiClient, SdkApiException;
import '../../services/session_history.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../providers/providers.dart';
import '../../providers/status_message_provider.dart';
import '../../widgets/loading.dart' show TransientStatusLine;
import '../home/surface_kit.dart' show surfaceErrorLine;
import 'slash_autocomplete.dart';

/// Image file extensions that should be uploaded as multimodal image parts
/// rather than appended as plain-text references.
const Set<String> _kImageExtensions = {
  '.png',
  '.jpg',
  '.jpeg',
  '.gif',
  '.webp',
};

/// Returns true if [path] has a recognised image file extension.
bool _isImagePath(String path) {
  final dot = path.lastIndexOf('.');
  if (dot < 0) return false;
  final ext = path.substring(dot).toLowerCase();
  return _kImageExtensions.contains(ext);
}

/// Guess the MIME type from the image file extension.
String _guessImageMime(String path) {
  final dot = path.lastIndexOf('.');
  if (dot < 0) return 'application/octet-stream';
  final ext = path.substring(dot).toLowerCase();
  return switch (ext) {
    '.png' => 'image/png',
    '.jpg' || '.jpeg' => 'image/jpeg',
    '.gif' => 'image/gif',
    '.webp' => 'image/webp',
    _ => 'application/octet-stream',
  };
}

/// Extract the basename from a path string (handles both / and \).
String _basename(String path) {
  final i = path.lastIndexOf(RegExp(r'[/\\]'));
  return i < 0 ? path : path.substring(i + 1);
}

// ---- Composer layout metrics (GUI-C2) -------------------------------------
// The composer spans 100% of the centre pane (R1): horizontal padding only,
// no max-width. Chips and the send control are frozen by the master contract.

/// Horizontal padding of the composer band, each side.
const double _kComposerPadH = 16;

/// Vertical padding above/below the composer band.
const double _kComposerPadV = 8;

/// Icon-rail visual button size (C2: three 30x30 visuals, each inside a
/// [_kRailHitTarget] hit box).
const double _kRailButtonSize = 30;

/// Minimum pointer/touch hit target for an icon-rail button (#349 / UX-4:
/// 44px floor). The 30px visual sits at the top-centre of this box so the
/// rail keeps its top alignment and gains 7px slack on the right/bottom.
const double _kRailHitTarget = 44;

/// Vertical gap between icon-rail hit boxes (C2).
const double _kRailGap = 4;

/// Icon-rail glyph size (C2: 14-16px, spec 15px).
const double _kRailIconSize = 15;

/// Send control is frozen at 44 x 44 (GUI-C2).
const double _kSendSize = 44;

/// Whether an Escape press belongs to the composer's esc-stop binding.
///
/// All three must hold (issue #282):
///  * the composer holds focus — Escape pressed anywhere else is not ours;
///  * nothing is stacked above the composer — a dialog or the command palette
///    is a route pushed over the chat route, so that route no longer being
///    current means the press belongs to that surface;
///  * a turn is actually in flight — with no turn to stop, Escape keeps its
///    dismiss/blur meaning.
///
/// Pulled out as a pure predicate so the rule is testable without fighting
/// the focus system for a key delivery into a modal.
bool escapeStopsTurn({
  required bool composerFocused,
  required bool routeIsCurrent,
  required bool turnActive,
}) => composerFocused && routeIsCurrent && turnActive;

/// Chat input widget - terminal-style with blinking cursor, 3 lines, black bg.
class ChatInput extends ConsumerStatefulWidget {
  final String sessionId;

  const ChatInput({super.key, required this.sessionId});

  @override
  ConsumerState<ChatInput> createState() => _ChatInputState();
}

/// TextEditingController that paints a terminal-style underscore cursor
/// by overriding [buildTextSpan] — the Flutter API for custom text rendering
/// inside an EditableText.
///
/// Unlike overriding the `value` getter (which corrupts the text model),
/// `buildTextSpan` only changes what pixels the user sees. The actual
/// text, selection, and composing region in `value` stay untouched.
class _TerminalCursorController extends TextEditingController {
  bool showCursor = false;

  _TerminalCursorController();

  @override
  TextSpan buildTextSpan({
    required BuildContext context,
    TextStyle? style,
    required bool withComposing,
  }) {
    final value = this.value;

    if (!showCursor ||
        !value.selection.isValid ||
        !value.selection.isCollapsed) {
      return TextSpan(text: value.text, style: style);
    }

    final offset = value.selection.baseOffset.clamp(0, value.text.length);
    final before = value.text.substring(0, offset);
    final after = value.text.substring(offset);

    return TextSpan(
      style: style,
      children: [
        TextSpan(text: before),
        TextSpan(
          text: '\u2582', // lower quarter block — thick underscore
          style: style?.copyWith(color: CyberpunkColors.greenSuccess),
        ),
        TextSpan(text: after),
      ],
    );
  }

  /// Trigger a repaint (called by the blink timer).
  void refresh() => notifyListeners();
}

class _ChatInputState extends ConsumerState<ChatInput>
    with SingleTickerProviderStateMixin {
  late final _TerminalCursorController _controller;
  final _focusNode = FocusNode();
  late final AnimationController _blinkController;
  bool _cursorVisible = false;

  // Paste detection state
  String _previousText = '';
  final Map<int, String> _pasteStore = {};
  int _pasteCounter = 0;

  // Double-enter detection
  DateTime? _lastEnterTime;
  Timer? _enterDebounceTimer;
  static const _doubleEnterThresholdMs = 300;

  // Auto-expand height tracking - terminal style: 3 lines min
  static const int _minLines = 3;
  static const int _maxLines = 16;

  // Owner ruling 2026-12-25: expand mode lifts the maxLines cap so the entry
  // grows to the full prompt. The cap is a sane guard for enormous pastes
  // (the {paste:N} chip flow already collapses >2-line pastes, so this only
  // bites on genuinely huge multi-chip drafts).
  static const int _kExpandedMaxLines = 40;

  // Scroll/overflow state for the entry box (expand caret + scrollbar).
  final ScrollController _entryScroll = ScrollController();
  bool _entryOverflowing = false;
  bool _entryExpanded = false;

  // Slash autocomplete state
  bool _showSlashAutocomplete = false;

  /// Session-citizens steer model (decision b, 2026-12-28): read-only origins
  /// (voice/agent) block sending until the user presses `interject`; the flag
  /// is per-session input state, reset on session switch.
  bool _interjectArmed = false;
  String _slashQuery = '';
  int _slashSelectedIndex = 0;

  // Ghost text for single slash match
  String? _ghostText;

  // Slash command registry
  static final _slashRegistry = SlashCommandRegistry();

  // Cached skill names for /skill autocomplete (populated async on init).
  List<String> _skillNames = const [];

  // Project paths for /project autocomplete (populated async on init).
  List<String> _projectPaths = const [];

  // Filesystem readdir paths for /project typeahead fallback.
  List<String> _readdirPaths = const [];
  Timer? _readdirDebounceTimer;

  // ERR-06 (qa-functional-findings 2026-12-25): the slash-autocomplete data
  // loads below used to swallow failures to debugPrint, so a dead daemon made
  // `/skill `/`/project ` look like it simply had no matches. The popup reads
  // these flags to render a one-line "unavailable" hint instead.
  bool _skillNamesLoadFailed = false;
  bool _projectPathsLoadFailed = false;
  bool _readdirLoadFailed = false;

  // File path attachments — typed [Attachment] entries once uploaded,
  // plus raw path strings pending async upload.
  final List<Attachment> _attachments = [];
  final List<String> _pendingFilePaths = [];
  // Paths already dispatched to an in-flight upload, to avoid double-send.
  final Set<String> _inFlightUploads = {};
  // ERR-05 (2026-12-25): basenames of uploads that failed, so the composer
  // can still show the user *something* happened to their image (rendered
  // as a failed chip) even after the pending path is dropped.
  final Set<String> _failedUploadNames = {};
  bool _hasFocused = false;

  /// Per-session input history (Up/Down arrow recall). Singleton so history
  /// survives widget rebuilds and session switches.
  final SessionHistoryStore _history = SessionHistoryStore.instance;

  /// Per-session text drafts. Switching sessions swaps the composer text so a
  /// draft composed for session A never leaks into session B.
  final Map<String, String> _drafts = {};

  @override
  void initState() {
    super.initState();
    _blinkController =
        AnimationController(
          duration: const Duration(milliseconds: 530),
          vsync: this,
        )..addStatusListener((status) {
          final visible = status == AnimationStatus.forward;
          if (visible != _cursorVisible) {
            _cursorVisible = visible;
            _controller.showCursor = visible && _focusNode.hasFocus;
            _controller.refresh();
          }
        });
    _controller = _TerminalCursorController();
    _controller.addListener(_onTextChanged);
    _focusNode.addListener(_onFocusChange);
    // Auto-focus the input field when the chat tab is first shown
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _focusNode.requestFocus();
      _hasFocused = true;
    });
    // Fire-and-forget skill fetch for /skill autocomplete.  Does not block
    // input rendering; on failure the flags above let the popup say the
    // data source is unavailable (ERR-06, 2026-12-25).
    unawaited(_loadSkillNames());
    unawaited(_loadProjectPaths());
    // Fire-and-forget fetch of the daemon's custom slash commands (prompt
    // templates) so they autocomplete — TUI MergeCommands parity.
    unawaited(_loadCustomCommands());
  }

  @override
  void didUpdateWidget(ChatInput oldWidget) {
    super.didUpdateWidget(oldWidget);
    // When the user switches sessions, abandon any in-progress history
    // navigation so Up starts fresh from the new session's most recent entry,
    // and swap the draft text: each session keeps its own draft so text typed
    // in one session is never sent to another.
    if (oldWidget.sessionId != widget.sessionId) {
      _drafts[oldWidget.sessionId] = _controller.text;
      _interjectArmed = false;
      _history.resetCursor(oldWidget.sessionId);
      _history.resetCursor(widget.sessionId);
      final restored = _drafts.remove(widget.sessionId) ?? '';
      _setInputPreservingListener(restored);
      _showSlashAutocomplete = false;
      _slashQuery = '';
      _slashSelectedIndex = 0;
      _ghostText = null;
      _attachments.clear();
      _pendingFilePaths.clear();
      _inFlightUploads.clear();
      _failedUploadNames.clear();
      _entryExpanded = false;
      _entryOverflowing = false;
      _readdirPaths = const [];
      _readdirDebounceTimer?.cancel();
      _enterDebounceTimer?.cancel();
      _lastEnterTime = null;
      _focusNode.requestFocus();
    }
  }

  /// Fetch skill names via [SdkApiClient] so the autocomplete popup can offer
  /// them after `/skill `.
  Future<void> _loadSkillNames() async {
    try {
      // Read the registry straight from the client and let a failure
      // propagate: a caching wrapper that turns an error into an empty list
      // leaves `/skill ` silently empty and makes the availability flag below
      // unreachable (D-08, 2026-12-27).
      final sdk = ref.read(sdkClientProvider);
      final raw = await sdk.getSkillsRaw();
      final names = raw
          .map((skill) => skill['name'] as String? ?? '')
          .where((name) => name.isNotEmpty)
          .toList();
      if (!mounted) return;
      setState(() {
        _skillNames = names;
        _skillNamesLoadFailed = false;
      });
    } catch (e) {
      debugPrint('[chat_input] skill fetch failed: $e');
      if (!mounted) return;
      // ERR-06 (2026-12-25): keep the failure visible in the popup instead
      // of leaving `/skill ` looking like an empty registry.
      setState(() => _skillNamesLoadFailed = true);
    }
  }

  /// Fetch project paths via [SdkApiClient] so the autocomplete popup
  /// can offer them after `/project `.
  Future<void> _loadProjectPaths() async {
    try {
      final sdk = ref.read(sdkClientProvider);
      final projects = await sdk.listProjects();
      if (!mounted) return;
      setState(() {
        _projectPaths = projects
            .map(
              (p) => p['local_path'] as String? ?? p['name'] as String? ?? '',
            )
            .where((p) => p.isNotEmpty)
            .toList();
        // D-08 (2026-12-27): a later successful load clears the availability
        // flag. Without this the project hint latched for the composer's
        // whole life even after the index came back.
        _projectPathsLoadFailed = false;
      });
    } catch (e) {
      debugPrint('[chat_input] project paths fetch failed: $e');
      if (!mounted) return;
      // ERR-06 (2026-12-25): same availability hint contract as skills.
      setState(() => _projectPathsLoadFailed = true);
    }
  }

  /// Re-arms any autocomplete index load that failed earlier (D-08,
  /// 2026-12-27). Before this, a single failed attempt at mount latched the
  /// availability flag for the composer's whole life: the popup said
  /// "skills unavailable" with no way to retry short of leaving the chat.
  void _rearmFailedAutocompleteLoads() {
    if (_skillNamesLoadFailed) {
      setState(() => _skillNamesLoadFailed = false);
      unawaited(_loadSkillNames());
    }
    if (_projectPathsLoadFailed) {
      setState(() => _projectPathsLoadFailed = false);
      unawaited(_loadProjectPaths());
    }
  }

  /// Debounced filesystem readdir for /project typeahead.
  ///
  /// When the user types a path prefix in project-mode that doesn't match any
  /// registered projects, this queries [SdkApiClient.readdirProject] to get
  /// recents (from SQLite) and live filesystem directory matches.  Results are
  /// merged into [_readdirPaths] so the popup picks them up.
  void _fetchReaddirPaths(String prefix) {
    _readdirDebounceTimer?.cancel();
    _readdirDebounceTimer = Timer(const Duration(milliseconds: 150), () async {
      if (prefix.isEmpty) {
        if (!mounted) return;
        setState(() {
          _readdirPaths = const [];
          _readdirLoadFailed = false;
        });
        return;
      }
      try {
        final sdk = ref.read(sdkClientProvider);
        final result = await sdk.readdirProject(prefix: prefix);
        if (!mounted) return;
        final matches =
            (result['matches'] as List<dynamic>?)?.cast<String>().toList() ??
            const [];
        setState(() => _readdirPaths = matches);
      } catch (e) {
        debugPrint('[chat_input] readdir failed: $e');
        if (!mounted) return;
        // ERR-06 (2026-12-25): the /project typeahead fallback failed too —
        // let the popup say so rather than silently offering nothing.
        setState(() => _readdirLoadFailed = true);
      }
    });
  }

  /// Called when the user accepts a project path suggestion in the
  /// `/project <path>` autocomplete.  Inserts `/project <path> ` and dismisses
  /// the popup.
  void _onProjectSelected(String path) {
    final text = '/project $path ';
    setState(() {
      _controller.text = text;
      _controller.selection = TextSelection.collapsed(offset: text.length);
      _showSlashAutocomplete = false;
      _slashQuery = '';
    });
    _focusNode.requestFocus();
  }

  void _onFocusChange() {
    if (_focusNode.hasFocus) {
      _blinkController.repeat(reverse: true);
    } else {
      _blinkController.stop();
      _cursorVisible = false;
      _controller.showCursor = false;
    }
    setState(() {});
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Refocus when the widget is rebuilt and becomes visible
    // This handles the case where user switches back to chat tab
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (_hasFocused && !_focusNode.hasFocus) {
        _focusNode.requestFocus();
      }
    });
  }

  @override
  void dispose() {
    _enterDebounceTimer?.cancel();
    _readdirDebounceTimer?.cancel();
    _blinkController.dispose();
    _controller.removeListener(_onTextChanged);
    _controller.dispose();
    _focusNode.dispose();
    _entryScroll.dispose();
    super.dispose();
  }

  /// Expand the entry box to the whole prompt (lifts the maxLines cap).
  void _expandEntry() {
    setState(() => _entryExpanded = true);
  }

  /// Collapse back to the normal min/max auto-expand behaviour.
  void _collapseEntry() {
    setState(() => _entryExpanded = false);
  }

  void _onTextChanged() {
    final currentText = _controller.text;
    _detectPaste(currentText);
    _detectSlashCommand(currentText);
    _detectFilePaths(currentText);
    _updateGhostText(currentText);
    _previousText = currentText;
  }

  /// Update ghost text for single slash command match.
  void _updateGhostText(String text) {
    if (!text.startsWith('/') || text.contains(' ')) {
      if (_ghostText != null) {
        setState(() => _ghostText = null);
      }
      return;
    }
    final matches = _slashRegistry.match(text);
    if (matches.length == 1) {
      // Ghost text is the full command + space, shown as suffix after cursor
      final ghost = '${matches.first.name} ';
      if (ghost != _ghostText) {
        setState(() => _ghostText = ghost);
      }
    } else {
      if (_ghostText != null) {
        setState(() => _ghostText = null);
      }
    }
  }

  /// Detect file path pastes: absolute paths that look like files.
  ///
  /// Non-image paths are stored as raw strings in [_pendingFilePaths] and
  /// later rendered as text references in [_preparePayload].  Image paths
  /// (.png/.jpg/.jpeg/.gif/.webp) are dispatched to [_uploadDetectedImage]
  /// for asynchronous upload via [SdkApiClient.uploadFile]; on success
  /// they become typed [Attachment] entries which [_buildParts] turns into
  /// multimodal `image_url` parts.
  void _detectFilePaths(String currentText) {
    if (currentText.length < _previousText.length) return;
    final added = currentText.substring(_previousText.length);
    if (added.isEmpty) return;

    // Only trigger on multi-line paste (single keystroke shouldn't count)
    final addedLines = '\n'.allMatches(added).length + 1;
    if (addedLines < 3) return;

    // Scan for lines that look like file paths
    for (final line in added.split('\n')) {
      final candidate = line.trim();
      if (candidate.isEmpty) continue;
      if (!_looksLikeFilePath(candidate)) continue;

      if (_isImagePath(candidate)) {
        // Avoid double-uploading the same path
        if (_inFlightUploads.contains(candidate)) continue;
        if (_attachments.any((a) => a.filename == _basename(candidate))) {
          continue;
        }
        _pendingFilePaths.add(candidate);
        _inFlightUploads.add(candidate);
        // Fire-and-forget — updates state on completion.
        unawaited(_uploadDetectedImage(candidate));
      } else {
        if (!_pendingFilePaths.contains(candidate)) {
          _pendingFilePaths.add(candidate);
        }
      }
    }
  }

  /// Upload a detected image path to the daemon.  Reads the file bytes
  /// via [File].  On success the path is removed from [_pendingFilePaths]
  /// and a typed [Attachment] is added.  On failure the chip is dropped
  /// and a SnackBar names the cause (ERR-05, 2026-12-25 / D-01
  /// 2026-12-27): [SdkApiClient.uploadFile] throws on every daemon-side
  /// rejection, so a 413/401/500 or a timeout lands here instead of
  /// silently sending the message without the image.
  Future<void> _uploadDetectedImage(String path) async {
    // Skip on web - web uses file pickers, not direct filesystem paths
    if (kIsWeb) return;

    try {
      final file = File(path);
      if (!await file.exists()) {
        // The pasted path vanished before the upload started. Throw so the
        // shared failure branch drops the chip and names the cause — a bare
        // return would leave the chip looking like it will attach.
        throw FileSystemException('image file no longer exists', path);
      }
      final bytes = await file.readAsBytes();

      if (!mounted) return;
      final filename = _basename(path);
      final mime = _guessImageMime(path);
      final sdk = ref.read(sdkClientProvider);
      final upload = await sdk.uploadFile(
        Uint8List.fromList(bytes),
        filename,
        mime,
      );
      final uploads = upload['uploads'];
      if (uploads is! List || uploads.isEmpty) {
        // A 2xx that carries no upload record is as broken as an HTTP
        // failure: the message would go out without the image.
        throw SdkApiException(
          message: 'upload response carried no upload record',
          statusCode: 0,
          response: upload,
        );
      }
      final uploadData = uploads.first as Map<String, dynamic>;

      if (!mounted) return;
      setState(() {
        _attachments.add(
          Attachment(
            uploadId: uploadData['id'] as String? ?? '',
            filename: filename,
            mimeType: uploadData['mime_type'] as String? ?? mime,
            sizeBytes:
                (uploadData['size_bytes'] as num?)?.toInt() ?? bytes.length,
          ),
        );
        _pendingFilePaths.remove(path);
      });
    } catch (e) {
      debugPrint('[chat_input] image upload failed for $path: $e');
      if (!mounted) return;
      // ERR-05 (2026-12-25): drop the pending chip — a failed upload must
      // not linger looking like it will attach — and say why loudly,
      // naming the cause so a 413 (too large) reads differently from a
      // dropped connection.
      final cause = surfaceErrorLine(e);
      setState(() {
        _pendingFilePaths.remove(path);
        _failedUploadNames.add(_basename(path));
      });
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('upload of ${_basename(path)} failed: $cause'),
          backgroundColor: CyberpunkColors.redAlert,
        ),
      );
    } finally {
      _inFlightUploads.remove(path);
    }
  }

  bool _looksLikeFilePath(String s) {
    // Absolute path heuristic: starts with / or ~/ or contains / after a word char
    if (s.startsWith('/') || s.startsWith('~/')) return true;
    if (RegExp(r'^[a-zA-Z]:[/\\]').hasMatch(s)) return true; // Windows
    return false;
  }

  void _detectSlashCommand(String text) {
    if (text.startsWith('/')) {
      final spaceIdx = text.indexOf(' ');
      // For `/skill <name>` we keep the full text as the query so the
      // autocomplete can filter skill names by the argument prefix.
      final isSkillArgs =
          spaceIdx != -1 && text.substring(0, spaceIdx) == '/skill';
      // Sync with SlashAutocomplete._projectArg() — mode detected by trailing space.
      final isProjectArgs =
          spaceIdx != -1 && text.substring(0, spaceIdx) == '/project';
      // `/skill <name>` and `/project <path>` pass full text as query so
      // `SlashAutocomplete._skillArg()` / `_projectArg()` can detect mode.
      final query = (isSkillArgs || isProjectArgs)
          ? text
          : (spaceIdx == -1 ? text : text.substring(0, spaceIdx));
      final wasOpen = _showSlashAutocomplete;
      setState(() {
        _showSlashAutocomplete = true;
        _slashQuery = query;
        _slashSelectedIndex = 0;
      });
      // D-08 (2026-12-27): a fresh popup open re-arms any index load that
      // failed earlier, so a daemon that was briefly down at mount heals on
      // the next slash without leaving the chat.
      if (!wasOpen) _rearmFailedAutocompleteLoads();
      // Debounced filesystem readdir for `/project ` typeahead.
      if (isProjectArgs) {
        final prefix = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        _fetchReaddirPaths(prefix);
      }
    } else {
      if (_showSlashAutocomplete) {
        setState(() {
          _showSlashAutocomplete = false;
          _slashQuery = '';
          _slashSelectedIndex = 0;
        });
      }
    }
  }

  void _onSlashSelected(SlashCommand command) {
    // Commands that take no arguments execute immediately on selection.
    if (command.usage == null) {
      setState(() {
        _showSlashAutocomplete = false;
        _slashQuery = '';
      });
      if (!_tryHandleSlashCommand(command.name)) {
        // Not handled locally — send to backend as a chat message.
        _sendNormal(command.name);
      } else {
        _resetInputState();
      }
      return;
    }
    final cmdText = '${command.name} ';
    setState(() {
      _controller.text = cmdText;
      _controller.selection = TextSelection.collapsed(offset: cmdText.length);
      _showSlashAutocomplete = false;
      _slashQuery = '';
    });
    _focusNode.requestFocus();
  }

  /// Called when the user accepts a skill-name suggestion in the
  /// `/skill <name>` autocomplete.  Inserts `/skill <name> ` and dismisses
  /// the popup.
  void _onSkillNameSelected(String name) {
    final text = '/skill $name ';
    setState(() {
      _controller.text = text;
      _controller.selection = TextSelection.collapsed(offset: text.length);
      _showSlashAutocomplete = false;
      _slashQuery = '';
    });
    _focusNode.requestFocus();
  }

  /// Detect paste operations by checking for large line count jumps
  void _detectPaste(String currentText) {
    if (currentText.length < _previousText.length) return;
    // Only detect pure appends — skip if previous text is not a prefix
    if (!currentText.startsWith(_previousText)) return;

    final added = currentText.substring(_previousText.length);
    final addedLines = '\n'.allMatches(added).length + 1;

    if (addedLines >= 3) {
      _pasteCounter++;
      final token = '{paste:$_pasteCounter}';
      _pasteStore[_pasteCounter] = added;

      final newText = _previousText + token;
      // Remove listener before mutating controller to prevent re-entrant
      // notification (bug F6: _onTextChanged called from listener + mutation).
      _controller.removeListener(_onTextChanged);
      _controller.text = newText;
      final finalLen = newText.length;
      _controller.selection = TextSelection.collapsed(offset: finalLen);
      _controller.addListener(_onTextChanged);
    }
  }

  /// Expand all paste tokens back to original content
  String _expandPastes(String text) {
    var result = text;
    for (final entry in _pasteStore.entries.toList().reversed) {
      result = result.replaceAll('{paste:${entry.key}}', entry.value);
    }
    return result;
  }

  String _preparePayload(String text) {
    var expanded = _expandPastes(text.trim());
    // Append non-image file path references (e.g. source files for review).
    if (_pendingFilePaths.isNotEmpty) {
      expanded += '\n\n[attachments: ${_pendingFilePaths.join(', ')}]';
    }
    return expanded;
  }

  /// Expand `~` in slash-command path arguments before sending.
  ///
  /// Handles commands like `/session ~/git/foo` or `/project ~/repos/x` where
  /// the argument is a filesystem path. Non-slash inputs and commands without
  /// path-like args are returned unchanged. This covers server-side commands
  /// (e.g. `/session`) that are sent as chat messages; locally-handled
  /// commands like `/project` expand the tilde inside their own handlers.
  String _expandSlashCommandTildes(String text) {
    if (!text.startsWith('/')) return text;
    final spaceIdx = text.indexOf(' ');
    if (spaceIdx == -1) return text;
    final command = text.substring(0, spaceIdx);
    final arg = text.substring(spaceIdx + 1).trim();
    if (arg.isEmpty || !arg.startsWith('~')) return text;
    // Only expand for commands known to take filesystem paths.
    const pathCommands = <String>{'/session', '/project', '/add', '/cd'};
    if (!pathCommands.contains(command)) return text;
    final expanded = expandTilde(arg);
    return '$command $expanded';
  }

  /// Build multimodal content parts for a send.
  ///
  /// Each uploaded image attachment becomes an `image_url` part; the
  /// user's text (with paste tokens expanded) becomes the trailing
  /// `text` part.  Non-image file paths are NOT included here because
  /// they are already surfaced via [_preparePayload] in the text path.
  List<Map<String, dynamic>> _buildParts(String text) {
    final parts = <Map<String, dynamic>>[];
    for (final attachment in _attachments) {
      parts.add({
        'type': 'image_url',
        'image_url': {'url': 'file://${attachment.uploadId}'},
      });
    }
    final expanded = _expandPastes(text.trim());
    // Even when we have attachments, keep non-image file path references in
    // the text body so the agent can read them.
    if (_pendingFilePaths.isNotEmpty) {
      final attachmentRef =
          '\n\n[attachments: ${_pendingFilePaths.join(', ')}]';
      parts.add({'type': 'text', 'text': '$expanded$attachmentRef'});
    } else if (expanded.isNotEmpty) {
      parts.add({'type': 'text', 'text': expanded});
    }
    return parts;
  }

  /// Remove an attachment when the user taps its chip.
  void _removeAttachment(Attachment attachment) {
    setState(() {
      _attachments.remove(attachment);
    });
  }

  /// Reset all input state after sending or handling a command.
  void _resetInputState() {
    _controller.text = '';
    _previousText = '';
    _pasteStore.clear();
    _pasteCounter = 0;
    _attachments.clear();
    _pendingFilePaths.clear();
    _inFlightUploads.clear();
    _failedUploadNames.clear();
    _ghostText = null;
    _showSlashAutocomplete = false;
    _slashQuery = '';
    // Owner ruling 2026-12-25: a fresh draft starts collapsed — the expand
    // mode is a per-draft view state, not a sticky preference.
    if (_entryExpanded) _entryExpanded = false;
    _readdirPaths = const [];
    _readdirDebounceTimer?.cancel();
    // Abandon any in-progress history navigation so the next Up starts fresh.
    _history.resetCursor(widget.sessionId);
  }

  /// Replace the input text without firing [_onTextChanged] side effects
  /// (paste detection, slash autocomplete, ghost text). Used when recalling
  /// history entries so the recalled text isn't re-interpreted as a paste or
  /// a fresh slash query. Cursor is placed at the end.
  void _setInputPreservingListener(String text) {
    _controller.removeListener(_onTextChanged);
    _controller.text = text;
    _controller.selection = TextSelection.collapsed(offset: text.length);
    _previousText = text;
    _controller.addListener(_onTextChanged);
  }

  /// Create a new chat session and switch to it.
  Future<void> _createNewSession() async {
    final notifier = ref.read(sessionProvider.notifier);
    final session = await notifier.createSession(
      'session ${DateTime.now().toIso8601String().substring(0, 16)}',
    );
    if (session != null) {
      ref.read(activeSessionProvider.notifier).state = session;
      ref.read(chatProvider(widget.sessionId).notifier).clearMessages();
    }
  }

  /// /debugsession — fetch and display full session metadata in a dialog.
  ///
  /// Pulls the session record via the HTTP API and augments it with a
  /// persisted-message count and the bound project's display name so the
  /// dialog is enough to diagnose "agent doesn't know its project" issues.
  Future<void> _showDebugSession() async {
    final sessionId = widget.sessionId;
    if (sessionId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active session'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }

    try {
      final sdk = ref.read(sdkClientProvider);
      final raw = await sdk.getSession(sessionId);

      // Best-effort: count persisted messages for this session. The SDK
      // unwraps the `messages` array, so length is the count (capped at the
      // limit — fine for a debug readout).
      int messageCount = -1;
      try {
        final msgs = await sdk.getMessages(sessionId, limit: 100000);
        messageCount = msgs.length;
      } catch (_) {
        // Leave as -1 (unknown) if the messages endpoint fails.
      }

      // Best-effort: resolve the project's display name from its ID.
      String projectName = '(unknown)';
      final projectId = raw['project_id'] as String?;
      if (projectId != null && projectId.isNotEmpty) {
        try {
          final projects = await sdk.listProjects();
          for (final p in projects) {
            if (p['id'] == projectId) {
              projectName = (p['name'] as String?) ?? '(unnamed)';
              break;
            }
          }
        } catch (_) {
          // Leave as (unknown).
        }
      }

      final buf = StringBuffer();
      buf.writeln('=== session debug ===');
      buf.writeln('id:              ${raw['id'] ?? '?'}');
      buf.writeln('name:            ${raw['name'] ?? '?'}');
      buf.writeln('conversation_id: ${raw['conversation_id'] ?? '?'}');
      buf.writeln('created_at:      ${raw['created_at'] ?? '?'}');
      buf.writeln('last_activity:   ${raw['last_activity'] ?? '?'}');
      buf.writeln(
        'persisted_msgs:  ${messageCount < 0 ? "(unknown)" : messageCount}',
      );
      buf.writeln('--- project binding ---');
      buf.writeln('project_id:      ${projectId ?? '(none)'}');
      buf.writeln(
        'project_name:    ${(projectId == null || projectId.isEmpty) ? '(none)' : projectName}',
      );
      buf.writeln('project_path:    ${raw['project_path'] ?? '(none)'}');
      final dc = raw['detection_context'];
      if (dc is Map) {
        buf.writeln('cwd:             ${dc['cwd'] ?? '(none)'}');
        final detected = dc['detected_project_id'];
        if (detected != null && detected.toString().isNotEmpty) {
          buf.writeln('detected_proj:   $detected');
        }
      } else {
        buf.writeln('cwd:             (no detection_context)');
      }
      buf.writeln('--- state ---');
      buf.writeln('archived:        ${raw['archived'] ?? false}');
      final clients = raw['attached_clients'];
      buf.writeln('attached:        ${clients is List ? clients.length : 0}');
      final workers = raw['worker_ids'];
      buf.writeln('workers:         ${workers is List ? workers.length : 0}');
      final desig = raw['designation'];
      if (desig is Map) {
        buf.writeln('designation:     ${desig['status'] ?? '?'}');
      }

      if (mounted) {
        _resetInputState();
        showDialog(
          context: context,
          builder: (ctx) => AlertDialog(
            backgroundColor: CyberpunkColors.darkGray,
            title: const Text(
              'debug session',
              style: TextStyle(fontFamily: 'SourceCodePro', fontSize: 14),
            ),
            content: SingleChildScrollView(
              child: SelectableText(
                buf.toString(),
                style: TextStyle(
                  fontFamily: 'SourceCodePro',
                  fontSize: 12,
                  color: CyberpunkColors.greenSuccess,
                ),
              ),
            ),
            actions: [
              TextButton(
                onPressed: () => Navigator.of(ctx).pop(),
                child: const Text('close'),
              ),
            ],
          ),
        );
      }
    } catch (e) {
      debugPrint('[chat_input] /debugsession failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('debug session failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// Handle `/project <path>`: bind the project to the current session.
  ///
  /// Calls the daemon's `project.set` RPC (via the bus/call bridge) with the
  /// path-only invocation, which auto-detects/registers the project.  On
  /// success, refreshes [currentProjectProvider] so the status bar picks up
  /// Handles `/worktree [create|remove]` by calling the daemon RPC bridge.
  /// Defaults to `create` when no subcommand is given.
  Future<void> _handleWorktreeCommand(String arg) async {
    final subcommand = arg.isEmpty ? 'create' : arg;

    final session = ref.read(activeSessionProvider);
    final sessionId = session?.id ?? widget.sessionId;
    if (sessionId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active session'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }

    try {
      final sdk = ref.read(sdkClientProvider);

      if (subcommand == 'remove' || subcommand == 'rm') {
        await sdk.removeWorktree(sessionId: sessionId);
        await ref.read(sessionProvider.notifier).loadSessions();
        if (mounted) {
          showStatusMessage(ref, 'worktree removed');
          _resetInputState();
        }
      } else if (subcommand == 'create') {
        final result = await sdk.createWorktree(
          sessionId: sessionId,
          projectId: session?.projectId,
        );
        await ref.read(sessionProvider.notifier).loadSessions();
        if (mounted) {
          final branch = result['branch'] as String? ?? 'unknown';
          showStatusMessage(ref, 'worktree: $branch');
          _resetInputState();
        }
      } else {
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: Text('unknown worktree subcommand: $subcommand'),
              backgroundColor: CyberpunkColors.redAlert,
            ),
          );
        }
      }
    } catch (e) {
      debugPrint('[chat_input] /worktree failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('worktree error: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// Handle `/dnd [on|off]` (TUI parity: executeDnd). With no argument it
  /// toggles the daemon-side state read via notifications.get_dnd; with
  /// on/off (and the TUI's true/false/1/0/yes/no spellings) it sets it
  /// explicitly via notifications.set_dnd — both through the HTTP surface
  /// of the same RPCs the TUI calls.
  Future<void> _handleDndCommand(String arg) async {
    bool? next;
    if (arg.isNotEmpty) {
      switch (arg.toLowerCase()) {
        case 'on':
        case 'true':
        case '1':
        case 'yes':
          next = true;
        case 'off':
        case 'false':
        case '0':
        case 'no':
          next = false;
        default:
          if (mounted) {
            ScaffoldMessenger.of(context).showSnackBar(
              SnackBar(
                content: Text('invalid argument: $arg (expected on|off)'),
                backgroundColor: CyberpunkColors.redAlert,
              ),
            );
          }
          return;
      }
    }

    try {
      final sdk = ref.read(sdkClientProvider);
      if (next == null) {
        final current = await sdk.getDndState();
        next = current['enabled'] != true;
      }
      final result = await sdk.setDnd(enabled: next);
      final enabled = result['enabled'] == true;
      if (mounted) {
        showStatusMessage(ref, 'do not disturb: ${enabled ? 'on' : 'off'}');
        _resetInputState();
      }
    } catch (e) {
      debugPrint('[chat_input] /dnd failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('dnd failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// Parse an on|off argument the way the TUI's executeSteer/executeTTS do
  /// (internal/tui/command_handler.go): on/true/1/yes and off/false/0/no.
  /// Returns null for any other spelling so callers can reject it.
  bool? _parseOnOffArg(String arg) {
    switch (arg.toLowerCase()) {
      case 'on':
      case 'true':
      case '1':
      case 'yes':
        return true;
      case 'off':
      case 'false':
      case '0':
      case 'no':
        return false;
      default:
        return null;
    }
  }

  /// Surface a local slash-command rejection in the same red SnackBar style
  /// the other command handlers use (/dnd, /implement-improvements).
  void _showCommandError(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text(message),
        backgroundColor: CyberpunkColors.redAlert,
      ),
    );
  }

  /// Handle `/steer [on|off]` (TUI parity: executeSteer).
  ///
  /// Drives the exact state the composer rail steer chip uses:
  /// [ChatNotifier.steerModeArmed] via [ChatNotifier.toggleSteerMode].
  /// Mirrors the TUI guard — steer mode only makes sense while an agent is
  /// processing, so it is refused when no turn is active (the GUI's
  /// agent-active predicate is the same isAgentProcessing || isLoading check
  /// gui_shell's ctrl+s path uses). Bare form toggles; on/off sets.
  void _handleSteerCommand(String arg) {
    final chatNotifier = ref.read(chatProvider(widget.sessionId).notifier);
    final chatState = ref.read(chatProvider(widget.sessionId));
    if (!chatState.isAgentProcessing && !chatState.isLoading) {
      _showCommandError('steer mode requires an active agent');
      return;
    }
    final current = chatNotifier.steerModeArmed;
    var want = !current;
    if (arg.isNotEmpty) {
      final parsed = _parseOnOffArg(arg);
      if (parsed == null) {
        _showCommandError('invalid argument: $arg (expected on|off)');
        return;
      }
      want = parsed;
    }
    if (want != current) {
      chatNotifier.toggleSteerMode();
    }
    showStatusMessage(ref, 'steer mode: ${want ? 'on' : 'off'}');
    // The rail chip paints from steerModeArmed read in build; repaint it.
    if (mounted) setState(() {});
  }

  /// Handle `/verbose [quiet|normal|verbose|0|1|2]` (TUI parity:
  /// executeVerbose). Drives the same verbosityProvider the composer rail
  /// verbose chip and ctrl+v use: bare form cycles 0..2, an explicit level
  /// sets it (persisting through the provider's client-config callback).
  void _handleVerboseCommand(String arg) {
    final notifier = ref.read(verbosityProvider.notifier);
    if (arg.isEmpty) {
      notifier.cycle();
    } else {
      final int level;
      switch (arg.toLowerCase()) {
        case 'quiet':
        case '0':
          level = VerbosityLevel.quiet;
        case 'normal':
        case '1':
          level = VerbosityLevel.normal;
        case 'verbose':
        case '2':
          level = VerbosityLevel.verbose;
        default:
          _showCommandError(
            'invalid verbosity: $arg '
            '(expected quiet|normal|verbose|0|1|2)',
          );
          return;
      }
      notifier.setLevel(level);
    }
    showStatusMessage(
      ref,
      'verbosity: ${VerbosityLevel.name(ref.read(verbosityProvider))}',
    );
  }

  /// Handle `/tts [on|off]` (TUI parity: executeTTS).
  ///
  /// Drives the same store as the composer rail tts chip and ctrl+t:
  /// client.json5 `tts.enabled` through [ClientConfigNotifier.setValue],
  /// which optimistically kicks [TtsNotifier.setEnabled] and PATCHes the
  /// daemon (a failed PATCH rolls back).
  ///
  /// The TUI's "tts unavailable" refusal has no GUI twin: TtsNotifier
  /// .isAvailable is only true after TtsNotifier.initialize(), which the GUI
  /// never calls — gating on it would make /tts refuse forever. The rail
  /// button does not gate on it either.
  Future<void> _handleTtsCommand(String arg) async {
    final ttsNotifier = ref.read(ttsProvider.notifier);
    final current = ttsNotifier.enabled;
    var want = !current;
    if (arg.isNotEmpty) {
      final parsed = _parseOnOffArg(arg);
      if (parsed == null) {
        _showCommandError('invalid argument: $arg (expected on|off)');
        return;
      }
      want = parsed;
    }
    if (want == current) {
      showStatusMessage(ref, 'tts: ${want ? 'on' : 'off'}');
      return;
    }
    try {
      await ref
          .read(clientConfigProvider.notifier)
          .setValue('tts.enabled', want);
      if (!mounted) return;
      showStatusMessage(ref, 'tts: ${want ? 'on' : 'off'}');
    } catch (_) {
      if (!mounted) return;
      showStatusMessage(ref, 'tts: change failed');
    }
    if (!mounted) return;
    // The rail chip reads ttsNotifier.enabled in build; repaint it.
    setState(() {});
  }

  /// Handle `/implement-improvements [list|apply <id>|skip <id>]` (TUI
  /// parity: executeImplementImprovements). The TUI reads the proposal
  /// queue from .meept/improvements.md directly; the GUI goes through the
  /// daemon's reflection HTTP endpoints (GET /api/v1/reflection/proposals,
  /// POST .../{id}/apply|skip), which back onto the SAME queue — the GUI
  /// process's cwd is not the daemon's, so a local read would target the
  /// wrong file.
  Future<void> _handleImplementImprovementsCommand(String arg) async {
    final parts = arg.isEmpty ? const <String>[] : arg.split(RegExp(r'\s+'));
    final sub = parts.isEmpty ? 'list' : parts[0].toLowerCase();

    try {
      final sdk = ref.read(sdkClientProvider);
      if (sub == 'list' || sub.isEmpty) {
        final proposals = await sdk.getReflectionProposalsRaw();
        if (!mounted) return;
        _resetInputState();
        if (proposals.isEmpty) {
          _showCommandOutput('improvements', 'no pending proposals');
          return;
        }
        final buf = StringBuffer();
        buf.writeln('pending proposals:');
        buf.writeln();
        for (final p in proposals) {
          buf.writeln('[${p['id']}] ${p['type']} -> ${p['target']}');
          buf.writeln(
            '  confidence: ${p['confidence']}  source: ${p['source']}',
          );
          buf.writeln('  ${p['justification'] ?? ''}');
          buf.writeln();
        }
        buf.writeln('use /implement-improvements apply <id> or skip <id>');
        _showCommandOutput('improvements', buf.toString());
        return;
      }

      if ((sub == 'apply' || sub == 'skip') && parts.length < 2) {
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: Text('usage: /implement-improvements $sub <id>'),
              backgroundColor: CyberpunkColors.redAlert,
            ),
          );
        }
        return;
      }

      final id = parts[1].trim();
      if (sub == 'apply') {
        await sdk.applyReflectionProposal(id);
      } else if (sub == 'skip') {
        await sdk.skipReflectionProposal(id);
      } else {
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: Text(
                'unknown subcommand: $sub (expected list|apply <id>|skip <id>)',
              ),
              backgroundColor: CyberpunkColors.redAlert,
            ),
          );
        }
        return;
      }
      if (mounted) {
        final verb = sub == 'apply' ? 'applied' : 'skipped';
        showStatusMessage(ref, '$verb proposal $id');
        _resetInputState();
      }
    } catch (e) {
      debugPrint('[chat_input] /implement-improvements failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(
              'implement-improvements failed: ${surfaceErrorLine(e)}',
            ),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// the change, reloads project paths so the typeahead includes the new
  /// path, and shows a transient status message.  Errors are surfaced via a
  /// SnackBar.
  Future<void> _handleProjectSetCommand(String pathArg) async {
    final path = expandTilde(pathArg.trim());
    if (path.isEmpty) {
      // Shouldn't happen (caller filters), but guard anyway.
      return;
    }

    final session = ref.read(activeSessionProvider);
    final sessionId = session?.id ?? widget.sessionId;
    if (sessionId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active session'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }

    try {
      final sdk = ref.read(sdkClientProvider);
      await sdk.setProject(sessionId: sessionId, path: path);

      // Refresh currentProjectProvider so the status bar picks up the change.
      await ref.read(currentProjectProvider.notifier).refresh();
      // Reload the session list so the sidebar project tree re-groups the
      // switched session under its new project. The daemon's setProject RPC
      // mutates the session's project binding server-side; without this
      // refresh the sidebar keeps showing the session in its old group.
      await ref.read(sessionProvider.notifier).loadSessions();
      // Reload project paths so typeahead includes the new path.
      await _loadProjectPaths();

      if (mounted) {
        // Show transient success status via the status message provider.
        // The StatusBar auto-clears the message after its timeout.
        showStatusMessage(ref, 'project: $path');
        // Clear the input.
        _resetInputState();
      }
    } catch (e) {
      debugPrint('[chat_input] /project failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('project set failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// Handle `/project rename <new-name>`: renames the current project's
  /// directory via the daemon's project.rename RPC.
  Future<void> _handleProjectRenameCommand(String newName) async {
    final session = ref.read(activeSessionProvider);
    final sessionId = session?.id ?? widget.sessionId;
    if (sessionId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active session'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }

    final projectId = ref.read(currentProjectProvider).id;
    if (projectId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active project to rename'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }

    try {
      final sdk = ref.read(sdkClientProvider);
      await sdk.renameProject(projectId: projectId, newName: newName);
      await ref.read(currentProjectProvider.notifier).refresh();
      if (mounted) {
        showStatusMessage(ref, 'project renamed to: $newName');
        _resetInputState();
      }
    } catch (e) {
      debugPrint('[chat_input] /project rename failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('project rename failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// Show a monospace output dialog — the same presentation /debugsession
  /// uses. Shared by the read-only informational commands (/usage, /status,
  /// /model, /diff, /eval, /facts, /session).
  void _showCommandOutput(String title, String body) {
    showDialog(
      context: context,
      builder: (ctx) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: Text(
          title,
          style: const TextStyle(fontFamily: 'SourceCodePro', fontSize: 14),
        ),
        content: SingleChildScrollView(
          child: SelectableText(
            body,
            style: TextStyle(
              fontFamily: 'SourceCodePro',
              fontSize: 12,
              color: CyberpunkColors.greenSuccess,
            ),
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(ctx).pop(),
            child: const Text('close'),
          ),
        ],
      ),
    );
  }

  /// /usage — daemon token/budget usage (TUI parity: executeUsage reads the
  /// same daemon status totals).
  Future<void> _showUsage() async {
    try {
      final sdk = ref.read(sdkClientProvider);
      final status = await sdk.getDaemonStatusRaw();
      final budget = status['budget'];
      final buf = StringBuffer();
      buf.writeln('usage statistics:');
      buf.writeln();
      if (budget is Map) {
        String num(Object? v) => v?.toString() ?? '?';
        buf.writeln('tokens hourly used:       ${num(budget['hourly_used'])}');
        buf.writeln(
          'tokens hourly remaining:  ${num(budget['hourly_remaining'])}',
        );
        buf.writeln('tokens daily used:        ${num(budget['daily_used'])}');
        buf.writeln(
          'tokens daily remaining:   ${num(budget['daily_remaining'])}',
        );
        buf.writeln(
          'cost daily used:          \$${num(budget['daily_cost_used'])}',
        );
        buf.writeln(
          'cost daily limit:         \$${num(budget['daily_cost_limit'])}',
        );
        buf.writeln('rpm current:              ${num(budget['rpm_current'])}');
        buf.writeln('rpm limit:                ${num(budget['rpm_limit'])}');
      } else {
        buf.writeln('budget tracking not available');
      }

      // 24h model/agent usage from live metrics (best effort).
      try {
        final metrics = await sdk.getLiveMetrics();
        final totals = metrics['totals'];
        if (totals is Map) {
          buf.writeln();
          buf.writeln('last 24h:');
          buf.writeln('  calls:      ${totals['calls'] ?? 0}');
          buf.writeln('  tokens in:  ${totals['tokens_in'] ?? 0}');
          buf.writeln('  tokens out: ${totals['tokens_out'] ?? 0}');
        }
        final models = metrics['models'];
        if (models is List && models.isNotEmpty) {
          buf.writeln();
          buf.writeln('by model:');
          for (final m in models) {
            if (m is Map) {
              buf.writeln(
                '  ${m['id']}: ${m['calls'] ?? 0} calls '
                '(${m['tokens_in'] ?? 0} in / ${m['tokens_out'] ?? 0} out)',
              );
            }
          }
        }
      } catch (_) {
        // Metrics enrichment is best effort — totals omitted on failure.
      }

      if (mounted) {
        _resetInputState();
        _showCommandOutput('usage', buf.toString());
      }
    } catch (e) {
      debugPrint('[chat_input] /usage failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('usage failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// /status — daemon status readout (TUI parity: executeStatus). The GUI
  /// cannot reach the TUI's worker/task RPC aggregates over this transport,
  /// so this shows the daemon process state + runtime health that the HTTP
  /// status endpoint exposes.
  Future<void> _showStatus() async {
    try {
      final sdk = ref.read(sdkClientProvider);
      final raw = await sdk.getDaemonStatusRaw();
      final buf = StringBuffer();
      buf.writeln('platform status:');
      buf.writeln();
      buf.writeln('daemon:');
      buf.writeln('  state:    ${raw['state'] ?? '?'}');
      buf.writeln('  running:  ${raw['running'] ?? false}');
      buf.writeln('  pid:      ${raw['pid'] ?? '?'}');
      buf.writeln('  uptime:   ${raw['uptime'] ?? '?'}');
      final runtimes = raw['runtimes'];
      if (runtimes is Map && runtimes.isNotEmpty) {
        buf.writeln();
        buf.writeln('runtimes:');
        runtimes.forEach((id, rt) {
          if (rt is Map) {
            buf.writeln(
              '  $id: ${rt['running'] == true ? 'running' : 'stopped'}'
              '${rt['healthy'] == true ? '' : ' (unhealthy)'}',
            );
          }
        });
      }
      final budget = raw['budget'];
      if (budget is Map) {
        buf.writeln();
        buf.writeln(
          'budget: within=${budget['within_budget'] ?? '?'} cost=${budget['within_cost_budget'] ?? '?'} '
          'hourly=${budget['hourly_used'] ?? '?'}/${budget['hourly_remaining'] ?? '?'}',
        );
      }

      if (mounted) {
        _resetInputState();
        _showCommandOutput('status', buf.toString());
      }
    } catch (e) {
      debugPrint('[chat_input] /status failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('status failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// /model — show the daemon's current default model (read-only view; the
  /// full model management UI lives in settings).
  Future<void> _showModel() async {
    try {
      final sdk = ref.read(sdkClientProvider);
      final model = await sdk.getDefaultModel();
      final buf = StringBuffer();
      buf.writeln('current model:');
      buf.writeln();
      buf.writeln('  provider:  ${model['provider'] ?? '?'}');
      buf.writeln('  model:     ${model['model'] ?? '?'}');
      final fullName = model['full_name'];
      if (fullName is String && fullName.isNotEmpty) {
        buf.writeln('  full name: $fullName');
      }
      final ctx = model['context_limit'];
      if (ctx != null) buf.writeln('  context:   $ctx');
      final maxOut = model['max_output'];
      if (maxOut != null) buf.writeln('  max out:   $maxOut');
      final caps = model['capabilities'];
      if (caps is List && caps.isNotEmpty) {
        buf.writeln('  caps:      ${caps.join(', ')}');
      }

      if (mounted) {
        _resetInputState();
        _showCommandOutput('model', buf.toString());
      }
    } catch (e) {
      debugPrint('[chat_input] /model failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('model lookup failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// /diff — show the session's staged pending changes (the daemon-side
  /// write-staging surface). Full review/accept/reject lives in the changes
  /// panel (/tools/changes); this is the quick read-only glance.
  Future<void> _showDiff() async {
    final session = ref.read(activeSessionProvider);
    final sessionId = session?.id ?? widget.sessionId;
    if (sessionId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active session'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }
    try {
      final sdk = ref.read(sdkClientProvider);
      final pending = await sdk.listPendingChanges(sessionId);
      if (!mounted) return;
      if (pending.isEmpty) {
        showStatusMessage(ref, 'diff: no pending changes');
        _resetInputState();
        return;
      }
      final buf = StringBuffer();
      buf.writeln(
        'pending changes (${pending.length}) - review in /tools/changes:',
      );
      for (final change in pending) {
        buf.writeln();
        buf.writeln(
          '--- ${change['file_path'] ?? '?'} '
          '(${change['created_at'] ?? '?'}) ---',
        );
        final diff = change['diff'];
        if (diff is String && diff.isNotEmpty) {
          // Cap per-file diff body so one huge change can't flood the dialog.
          final text = diff.length > 2000
              ? '${diff.substring(0, 2000)}…'
              : diff;
          buf.write(text);
        }
      }
      _resetInputState();
      _showCommandOutput('diff', buf.toString());
    } catch (e) {
      debugPrint('[chat_input] /diff failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('diff failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// /eval — surface the eval-runs panel. The panel already exists in the
  /// agents tab; this routes to it rather than reimplementing the listing.
  ///
  /// The agents tab renders EvalRunsPanel only when an agent is active, so
  /// activating the tab alone is not always enough — a follow-up owns that
  /// layout. Navigate to /agents and report via status message.
  ///
  /// Leaf 01-04: the old `tabActivationProvider` write is gone (the enum it
  /// carried died with the legacy shells); the route IS the switch.
  void _showEvalRuns() {
    router.go('/agents');
    showStatusMessage(ref, 'eval runs: see agents tab panel');
    _resetInputState();
  }

  /// /facts — surface the facts panel (same agents-tab pane as eval runs).
  void _showFacts() {
    router.go('/agents');
    showStatusMessage(ref, 'facts: see agents tab panel');
    _resetInputState();
  }

  /// /prompts — navigate to the prompt-editor tool panel.
  void _openPrompts() {
    _resetInputState();
    unawaited(
      Future<void>(() async {
        // Router navigation must happen after the current frame; the input
        // may live inside the tool-panel shell that is being replaced.
        // `go` matches the goToolPrompts helper (replace, not push).
        await Future<void>.delayed(Duration.zero);
        router.go('/tools/prompts');
      }),
    );
  }

  /// /session — show current session id/title from the provider-layer
  /// session state (no network round trip needed).
  void _showSessionInfo() {
    final session = ref.read(activeSessionProvider);
    final buf = StringBuffer();
    buf.writeln('current session:');
    buf.writeln();
    if (session == null) {
      buf.writeln('  id:    ${widget.sessionId}');
      buf.writeln('  title: (not loaded)');
    } else {
      buf.writeln('  id:      ${session.id}');
      buf.writeln('  title:   ${session.title}');
      if (session.conversationId != null &&
          session.conversationId!.isNotEmpty) {
        buf.writeln('  conv:    ${session.conversationId}');
      }
      if (session.projectId != null && session.projectId!.isNotEmpty) {
        buf.writeln('  project: ${session.projectId}');
      }
      buf.writeln(
        '  created: ${session.createdAt.toIso8601String().substring(0, 19)}',
      );
      final last = session.lastActivity;
      if (last != null) {
        buf.writeln('  active:  ${last.toIso8601String().substring(0, 19)}');
      }
    }

    _resetInputState();
    _showCommandOutput('session', buf.toString());
  }

  /// /stop — stop all work for the current session via the same
  /// session.stop RPC the TUI uses (replaces the old steer-message '/stop').
  ///
  /// Mirrors the TUI modal semantics: fetch the session's child tasks
  /// first; when any are active, confirm with the user before stopping.
  Future<void> _handleStopCommand() async {
    final sessionId = widget.sessionId;
    if (sessionId.isEmpty) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('no active session'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
      return;
    }

    final sdk = ref.read(sdkClientProvider);

    // Child-task probe is best effort: on failure stop immediately (the
    // TUI treats a probe error the same way — it ignores the error and
    // stops).
    var childTasks = const <String>[];
    try {
      childTasks = await sdk.getChildTasks(sessionId: sessionId);
    } catch (e) {
      debugPrint('[chat_input] /stop child-task probe failed: $e');
    }

    if (!mounted) return;

    if (childTasks.isNotEmpty) {
      final confirmed = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          backgroundColor: CyberpunkColors.darkGray,
          title: const Text(
            'stop work',
            style: TextStyle(fontFamily: 'SourceCodePro', fontSize: 14),
          ),
          content: Text(
            'stop current work? there are ${childTasks.length} active tasks.',
            style: CyberpunkTypography.bodyMedium,
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.of(ctx).pop(false),
              child: const Text('cancel'),
            ),
            TextButton(
              onPressed: () => Navigator.of(ctx).pop(true),
              child: const Text('stop'),
            ),
          ],
        ),
      );
      if (confirmed != true) {
        _resetInputState();
        return;
      }
    }

    try {
      final result = await sdk.stopSession(sessionId: sessionId);
      final stopped = result['workers_stopped'];
      final count = stopped is List ? stopped.length : 0;
      if (mounted) {
        showStatusMessage(ref, 'session stopped ($count workers)');
        _resetInputState();
      }
    } catch (e) {
      debugPrint('[chat_input] /stop failed: $e');
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('stop failed: ${surfaceErrorLine(e)}'),
            backgroundColor: CyberpunkColors.redAlert,
          ),
        );
      }
    }
  }

  /// Fetch the daemon's custom slash commands (prompt templates) and feed
  /// them into the registry so they autocomplete (GUI parity with the TUI's
  /// fetchTemplateNames -> TemplateNamesLoadedMsg -> MergeCommands flow).
  /// Fire-and-forget at chat init: failure just means no custom entries.
  Future<void> _loadCustomCommands() async {
    try {
      final sdk = ref.read(sdkClientProvider);
      final raw = await sdk.listCustomCommands();
      final commands = raw
          .map(
            (t) => SlashCommand(
              name: t['name'] as String? ?? '',
              description: t['description'] as String? ?? 'custom command',
            ),
          )
          .where((c) => c.name.isNotEmpty)
          .toList();
      _slashRegistry.setCustomCommands(commands);
      // ERR-07 (2026-12-25): success clears the unavailability flag so a
      // later retry (session switch / re-init) can recover the hint.
      SlashCommandRegistry.customCommandsLoadFailed = false;
    } catch (e) {
      debugPrint('[chat_input] custom command fetch failed: $e');
      // ERR-07 (2026-12-25): leave a flag instead of the old total silence —
      // the `/` popup notes "custom commands unavailable" while it is set.
      SlashCommandRegistry.customCommandsLoadFailed = true;
    }
  }

  /// Try to handle a slash command locally.
  ///
  /// Returns true if the command was consumed and should NOT be sent
  /// to the backend as a chat message. Commands that are not recognized
  /// or need backend processing return false.
  bool _tryHandleSlashCommand(String text) {
    final spaceIdx = text.indexOf(' ');
    final command = spaceIdx == -1 ? text : text.substring(0, spaceIdx);

    switch (command) {
      case '/new':
        // Creates a brand-new session via the daemon; the old session's
        // history stays under its own session. The TUI's /new does the
        // same (GUI parity). /clear wipes the current conversation in
        // place on both surfaces.
        _history.add(widget.sessionId, text);
        _createNewSession();
        return true;
      case '/clear':
        _history.add(widget.sessionId, text);
        ref.read(chatProvider(widget.sessionId).notifier).clearMessages();
        return true;
      case '/stop':
        _history.add(widget.sessionId, text);
        // GUI parity: stop via the session.stop RPC (with child-task
        // confirmation), matching the TUI — not a steer message.
        unawaited(_handleStopCommand());
        return true;
      case '/usage':
        _history.add(widget.sessionId, text);
        unawaited(_showUsage());
        return true;
      case '/status':
        _history.add(widget.sessionId, text);
        unawaited(_showStatus());
        return true;
      case '/model':
        _history.add(widget.sessionId, text);
        unawaited(_showModel());
        return true;
      case '/diff':
        _history.add(widget.sessionId, text);
        unawaited(_showDiff());
        return true;
      case '/eval':
        _history.add(widget.sessionId, text);
        _showEvalRuns();
        return true;
      case '/facts':
        _history.add(widget.sessionId, text);
        _showFacts();
        return true;
      case '/prompts':
        _history.add(widget.sessionId, text);
        _openPrompts();
        return true;
      case '/intake':
        // TUI parity (issue #109): the TUI's /intake prints the
        // intake.status report; the GUI twin opens the routed view
        // (core/router.dart /intake), same push-not-replace posture as
        // the /activity route.
        _history.add(widget.sessionId, text);
        unawaited(
          Future<void>(() async {
            await Future<void>.delayed(Duration.zero);
            router.push('/intake');
          }),
        );
        return true;
      case '/session':
        _history.add(widget.sessionId, text);
        _showSessionInfo();
        return true;
      case '/debugsession':
        _history.add(widget.sessionId, text);
        unawaited(_showDebugSession());
        return true;
      case '/project':
        // /project without args (or with only whitespace) opens the typeahead
        // popup so the user can pick from known project paths.  With a
        // non-empty arg, dispatch immediately to the daemon via project.set.
        if (spaceIdx == -1) {
          setState(() {
            _controller.text = '/project ';
            _controller.selection = const TextSelection.collapsed(
              offset: '/project '.length,
            );
            _showSlashAutocomplete = true;
            _slashQuery = '/project ';
            _slashSelectedIndex = 0;
          });
          // Ensure project paths are loaded before the popup tries to show.
          unawaited(_loadProjectPaths());
          _focusNode.requestFocus();
          return true;
        }
        final arg = text.substring(spaceIdx).trim();
        if (arg.isEmpty) {
          // User typed "/project " with trailing space but no path — open
          // the typeahead popup so they can pick from known paths.
          setState(() {
            _controller.text = '/project ';
            _controller.selection = const TextSelection.collapsed(
              offset: '/project '.length,
            );
            _showSlashAutocomplete = true;
            _slashQuery = '/project ';
            _slashSelectedIndex = 0;
          });
          // Ensure project paths are loaded before the popup tries to show.
          unawaited(_loadProjectPaths());
          _focusNode.requestFocus();
          return true;
        }
        // Check for "rename <new-name>" subcommand.
        if (arg.startsWith('rename ')) {
          final newName = arg.substring('rename '.length).trim();
          if (newName.isNotEmpty) {
            _history.add(widget.sessionId, text);
            unawaited(_handleProjectRenameCommand(newName));
            return true;
          }
        }
        // Fire-and-forget; _handleProjectSetCommand manages its own error UI.
        _history.add(widget.sessionId, text);
        unawaited(_handleProjectSetCommand(arg));
        return true;
      case '/worktree':
        _history.add(widget.sessionId, text);
        final arg = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        unawaited(_handleWorktreeCommand(arg));
        return true;
      case '/dnd':
        _history.add(widget.sessionId, text);
        final arg = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        unawaited(_handleDndCommand(arg));
        return true;
      case '/implement-improvements':
        _history.add(widget.sessionId, text);
        final arg = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        unawaited(_handleImplementImprovementsCommand(arg));
        return true;
      case '/steer':
        _history.add(widget.sessionId, text);
        final arg = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        _handleSteerCommand(arg);
        return true;
      case '/verbose':
        _history.add(widget.sessionId, text);
        final arg = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        _handleVerboseCommand(arg);
        return true;
      case '/tts':
        _history.add(widget.sessionId, text);
        final arg = spaceIdx == -1 ? '' : text.substring(spaceIdx).trim();
        unawaited(_handleTtsCommand(arg));
        return true;
      default:
        return false;
    }
  }

  void _sendNormal(String text) {
    // Session-citizens steer model (decision b): voice/agent origins are
    // read-only by default; sending needs the explicit interject arm.
    if (isReadOnlySession(ref.read(activeSessionProvider)) &&
        !_interjectArmed) {
      showStatusMessage(ref, 'read-only session · press interject to type');
      return;
    }
    // Capture first-message state before sending so the auto-derivation
    // fires only on the very first user exchange in a session (parity with
    // the TUI's m.sessionDescription != "" guard in chat.go).
    final isFirstMessage = ref
        .read(chatProvider(widget.sessionId))
        .messages
        .isEmpty;

    // Multimodal path: when image attachments are present, build structured
    // content parts and route via sendMessageWithParts.  Slash commands are
    // text-only and never run in this branch.
    if (_attachments.isNotEmpty) {
      final parts = _buildParts(text);
      if (parts.isEmpty) return;
      final expanded = _expandPastes(text.trim());
      final chatNotifier = ref.read(chatProvider(widget.sessionId).notifier);
      final activeAgent = ref.read(activeAgentProvider);
      final sentText = expanded.isNotEmpty ? expanded : '(image attached)';
      // Record to history (multimodal sends are real messages).
      _history.add(widget.sessionId, sentText);
      chatNotifier.sendMessageWithParts(
        sessionId: widget.sessionId,
        text: sentText,
        parts: parts,
        agentId: activeAgent?.id,
      );
      if (isFirstMessage) {
        unawaited(_maybeGenerateSessionDescription(sentText));
      }
      _resetInputState();
      return;
    }

    // Original text-only path
    final payload = _preparePayload(text);
    if (payload.isEmpty) return;

    if (_tryHandleSlashCommand(payload)) {
      _resetInputState();
      return;
    }

    // Expand ~ in slash-command path arguments (e.g. /session ~/git/foo)
    // before sending to the daemon. Locally-handled commands (/project) are
    // expanded inside their own handlers; this covers server-side commands
    // like /session that are sent as chat messages.
    final finalPayload = _expandSlashCommandTildes(payload);

    // Record to history (only actual chat messages, not local slash commands).
    _history.add(widget.sessionId, finalPayload);

    final chatNotifier = ref.read(chatProvider(widget.sessionId).notifier);
    final activeAgent = ref.read(activeAgentProvider);

    // Steer mode armed (Ctrl+S while the agent is processing, TUI parity):
    // route the message to the steer queue and disarm.
    if (chatNotifier.steerModeArmed) {
      chatNotifier.disarmSteerMode();
      chatNotifier.sendSteer(sessionId: widget.sessionId, text: finalPayload);
    } else {
      chatNotifier.sendMessage(
        sessionId: widget.sessionId,
        text: finalPayload,
        agentId: activeAgent?.id,
      );
    }

    if (isFirstMessage) {
      unawaited(_maybeGenerateSessionDescription(payload));
    }
    _resetInputState();
  }

  /// Auto-derive a session title from the first user message.
  ///
  /// Calls the daemon's `session.generate_description` RPC (via the bus/call
  /// bridge) which uses an LLM to summarise the user's intent into a short
  /// title. On success, updates the active session in [sessionProvider] and
  /// [activeSessionProvider] so the sessions list and status bar reflect the
  /// new title without a manual reload. Errors are logged and swallowed
  /// (best-effort: title remains "new session" if generation fails).
  ///
  /// Mirrors the TUI's `internal/tui/models/chat.go:1826-1877` flow.
  Future<void> _maybeGenerateSessionDescription(String firstMessage) async {
    final sessionId = widget.sessionId;
    if (sessionId.isEmpty || sessionId == 'default') return;
    try {
      final client = ref.read(sdkClientProvider);

      // L16 race guard (bughunt 2026-11-19 wave 2): snapshot the session's
      // description BEFORE the async generation so a user rename landing
      // while the summarizer runs is detectable when the result arrives.
      // The daemon's auto lane already refuses to overwrite a user-set
      // description server-side; this guard keeps the LOCAL display from
      // reverting the rename too.
      final baselineDescription = _currentSessionDescription(sessionId);

      // Name the session from ITS OWN bound project, never the globally
      // active project. The old code used currentProjectProvider (the first
      // status=="active" entry), which named every new session after
      // whichever benchmark project sorted first (e.g. bob-work-1) even
      // when the session was bound to a different working directory.
      // Look the session up by id in the loaded list, falling back to the
      // active session, and resolve its project id/path against the
      // project list. If unbound/unresolvable, send no project context.
      Session? boundSession;
      String projectName = '';
      final loadedState = ref.read(sessionProvider);
      for (final s in loadedState.sessions) {
        if (s.id == sessionId) {
          boundSession = s;
          break;
        }
      }
      boundSession ??= ref.read(activeSessionProvider);
      if (boundSession != null && boundSession.id == sessionId) {
        final boundProject = await resolveSessionProject(client, boundSession);
        projectName = boundProject.name;
      }

      final result = await client.generateSessionDescription(
        sessionId: sessionId,
        firstMessage: firstMessage,
        projectName: projectName,
      );
      final newName = result['name'] as String?;
      final newDescription = result['description'] as String?;
      if (newName == null || newName.isEmpty) return;
      if (!mounted) return;

      // L16 race guard: if the session's description changed while the
      // summarizer was in flight, a user rename intervened. The daemon
      // already preserved it (auto lane); skip the local patch so the
      // rename is not visually reverted. The daemon's response also echoes
      // the user's description when it preserved one, so an unchanged
      // baseline + echoed user text still lands correctly below.
      final currentDescription = _currentSessionDescription(sessionId);
      if (currentDescription != baselineDescription) {
        debugPrint(
          '[info] generateSessionDescription: rename intervened, keeping user title',
        );
        return;
      }

      // Display precedence must match a reload (H5): the summarizer's
      // description is the display title; the single-word name is only
      // the fallback when no description came back.
      final displayTitle =
          (newDescription != null && newDescription.trim().isNotEmpty)
          ? newDescription.trim()
          : newName;

      // Update the active session in place so the sessions list and status
      // bar pick up the new title without a full reload.
      final active = ref.read(activeSessionProvider);
      if (active != null && active.id == sessionId) {
        final updated = active.copyWith(
          title: displayTitle,
          description: newDescription ?? active.description,
        );
        ref.read(activeSessionProvider.notifier).state = updated;
      }

      // Patch the session entry in the SessionNotifier list state so the
      // sidebar updates immediately. The daemon already persisted the new
      // title, so a subsequent loadSessions() would also reflect it; this
      // avoids a round-trip.
      final sessionState = ref.read(sessionProvider);
      final sessions = sessionState.sessions
          .map((s) {
            if (s.id == sessionId) {
              return s.copyWith(
                title: displayTitle,
                description: newDescription ?? s.description,
              );
            }
            return s;
          })
          .toList(growable: false);
      ref.read(sessionProvider.notifier).updateSessions(sessions);
    } catch (e) {
      // Best-effort: leave the existing title ("new session") on failure.
      debugPrint('[warn] generateSessionDescription: $e');
    }
  }

  /// Reads the session's current description from local state (list first,
  /// active session fallback) - the L16 rename-race baseline source. Null
  /// when the session is not loaded locally; null == null keeps the guard
  /// inert for sessions the client has no local row for.
  String? _currentSessionDescription(String sessionId) {
    for (final s in ref.read(sessionProvider).sessions) {
      if (s.id == sessionId) return s.description;
    }
    final active = ref.read(activeSessionProvider);
    if (active != null && active.id == sessionId) return active.description;
    return null;
  }

  void _sendSteer(String text) {
    final payload = _preparePayload(text);
    if (payload.isEmpty) return;

    ref
        .read(chatProvider(widget.sessionId).notifier)
        .sendSteer(sessionId: widget.sessionId, text: payload);

    _resetInputState();
  }

  /// Handle raw key events for Enter, Shift+Enter, Escape
  KeyEventResult _handleKeyEvent(FocusNode node, KeyEvent event) {
    if (event is KeyDownEvent) {
      if (event.logicalKey == LogicalKeyboardKey.enter) {
        // Focused child controls (mode chips, mic, send, expand caret) own
        // Enter through their own ink/focus wrappers; only route Enter to
        // the send path while the entry field itself holds focus.
        if (!_focusNode.hasFocus) {
          return KeyEventResult.ignored;
        }
        // Guard: ignore Enter while LLM is responding (bug F6).
        if (ref.read(chatProvider(widget.sessionId)).isLoading) {
          return KeyEventResult.ignored;
        }

        final isShiftPressed = HardwareKeyboard.instance.isShiftPressed;

        if (isShiftPressed) {
          final cleanText = _controller.text;
          final baseValue = _controller.value;
          final offset = baseValue.selection.end.clamp(0, cleanText.length);
          final before = cleanText.substring(0, offset);
          final after = cleanText.substring(offset);
          final fullNewText = '$before\n$after';
          final cursorNewPos = offset + 1;

          _controller.removeListener(_onTextChanged);
          _controller.text = fullNewText;
          _controller.selection = TextSelection.collapsed(offset: cursorNewPos);
          _controller.addListener(_onTextChanged);
          return KeyEventResult.handled;
        }

        // If slash autocomplete is showing, accept the selected match
        if (_showSlashAutocomplete) {
          if (_slashQuery.startsWith('/skill ')) {
            // Skill-name mode: dispatch to the skill handler.
            final arg = _slashQuery.substring('/skill '.length).trim();
            final matches = _skillNames
                .where((n) => n.toLowerCase().startsWith(arg.toLowerCase()))
                .take(8)
                .toList();
            if (matches.isNotEmpty) {
              final idx = _slashSelectedIndex.clamp(0, matches.length - 1);
              _onSkillNameSelected(matches[idx]);
            }
            return KeyEventResult.handled;
          }
          if (_slashQuery.startsWith('/project ')) {
            // Project-path mode: dispatch the current path to the daemon.
            // This works whether the user selected a path from the typeahead
            // popup (which inserts the path into the controller) or typed it
            // manually — the controller text contains "/project <path>".
            // Don't call _onSlashSelected here — it would reset the input to
            // "/project " and lose the typed path.
            final text = _controller.text;
            final spaceIdx = text.indexOf(' ');
            if (spaceIdx != -1) {
              final path = text.substring(spaceIdx).trim();
              if (path.isNotEmpty) {
                _history.add(widget.sessionId, text);
                unawaited(_handleProjectSetCommand(path));
                return KeyEventResult.handled;
              }
            }
            // Path was empty (e.g. user typed "/project " then Enter) —
            // just dismiss the popup, don't fire setProject.
            return KeyEventResult.handled;
          }
          // A slash line with arguments already typed (e.g. '/steer on',
          // '/verbose 2') submits the typed line on Enter — TUI parity —
          // instead of replacing it with the highlighted suggestion. Only a
          // bare '/cmd' prefix accepts the highlighted item; otherwise the
          // typed args would be silently dropped. `_sendNormal` routes local
          // commands through `_tryHandleSlashCommand` and sends the rest to
          // the daemon as chat messages.
          final typedText = _controller.text;
          if (typedText.startsWith('/')) {
            final argSpaceIdx = typedText.indexOf(' ');
            if (argSpaceIdx != -1 &&
                typedText.substring(argSpaceIdx).trim().isNotEmpty) {
              _sendNormal(typedText);
              return KeyEventResult.handled;
            }
          }
          final matches = _slashRegistry.match(_slashQuery);
          if (matches.isNotEmpty) {
            final idx = _slashSelectedIndex.clamp(0, matches.length - 1);
            _onSlashSelected(matches[idx]);
          }
          return KeyEventResult.handled;
        }

        // Slash commands dispatch immediately (no double-Enter debounce).
        // They represent explicit user intent and should not be held.
        final text = _controller.text;
        if (text.startsWith('/')) {
          _sendNormal(text);
          return KeyEventResult.handled;
        }

        final now = DateTime.now();
        if (_lastEnterTime != null) {
          final delta = now.difference(_lastEnterTime!).inMilliseconds;
          if (delta <= _doubleEnterThresholdMs) {
            _enterDebounceTimer?.cancel();
            _lastEnterTime = null;
            _sendSteer(_controller.text);
            return KeyEventResult.handled;
          }
        }

        _lastEnterTime = now;
        _enterDebounceTimer?.cancel();

        _enterDebounceTimer = Timer(
          const Duration(milliseconds: _doubleEnterThresholdMs),
          () {
            _lastEnterTime = null;
            _sendNormal(_controller.text);
          },
        );
        return KeyEventResult.handled;
      }

      // Arrow up/down navigates slash autocomplete when visible
      if (_showSlashAutocomplete) {
        // Compute the visible item count based on the current mode.
        final int visibleCount;
        if (_slashQuery.startsWith('/skill ')) {
          final arg = _slashQuery.substring('/skill '.length).trim();
          final sm = _skillNames
              .where((n) => n.toLowerCase().startsWith(arg.toLowerCase()))
              .take(8)
              .toList();
          visibleCount = sm.length;
        } else {
          final matches = _slashRegistry.match(_slashQuery);
          visibleCount = matches.length > 8 ? 8 : matches.length;
        }
        final maxIdx = visibleCount - 1;
        if (event.logicalKey == LogicalKeyboardKey.arrowDown) {
          setState(() {
            _slashSelectedIndex = (_slashSelectedIndex + 1).clamp(
              0,
              maxIdx < 0 ? 0 : maxIdx,
            );
          });
          return KeyEventResult.handled;
        }
        if (event.logicalKey == LogicalKeyboardKey.arrowUp) {
          setState(() {
            _slashSelectedIndex = (_slashSelectedIndex - 1).clamp(
              0,
              maxIdx < 0 ? 0 : maxIdx,
            );
          });
          return KeyEventResult.handled;
        }
      }

      // Arrow up/down recalls per-session input history when the slash
      // autocomplete popup is NOT visible (parity with the TUI). Up walks
      // toward older entries; Down walks back toward the live draft.
      if (event.logicalKey == LogicalKeyboardKey.arrowUp) {
        final entry = _history.previous(widget.sessionId, _controller.text);
        if (entry != null) {
          _setInputPreservingListener(entry);
          return KeyEventResult.handled;
        }
      }
      if (event.logicalKey == LogicalKeyboardKey.arrowDown) {
        final entry = _history.next(widget.sessionId);
        if (entry != null) {
          _setInputPreservingListener(entry);
          return KeyEventResult.handled;
        }
      }

      if (event.logicalKey == LogicalKeyboardKey.escape) {
        // Escape dismisses the find bar first (primary close path is on the
        // FindBar's own FocusNode, but this covers focus that stayed on
        // ChatInput).
        final findVisible = ref.read(findBarVisibleProvider(widget.sessionId));
        if (findVisible) {
          ref.read(findBarVisibleProvider(widget.sessionId).notifier).state =
              false;
          ref.read(findQueryProvider(widget.sessionId).notifier).state = '';
          ref.read(findCursorProvider(widget.sessionId).notifier).state = 0;
          return KeyEventResult.handled;
        }
        if (_showSlashAutocomplete) {
          setState(() {
            _showSlashAutocomplete = false;
            _slashQuery = '';
            _ghostText = null;
          });
          return KeyEventResult.handled;
        }
        // esc-stop (issue #282): the composer's hint promises 'esc stop turn',
        // and until now Escape only blurred. Claim the press for the stop ONLY
        // while the composer owns it — focus here, no dialog/palette/find bar
        // stacked above, and a turn actually in flight. Otherwise Escape keeps
        // its dismiss/blur meaning, and anything above the composer always
        // keeps its own Escape (never steal dismissal from a modal).
        if (escapeStopsTurn(
          composerFocused: _focusNode.hasFocus,
          routeIsCurrent: ModalRoute.of(context)?.isCurrent ?? true,
          turnActive:
              ref.read(chatProvider(widget.sessionId)).isAgentProcessing ||
              ref.read(chatProvider(widget.sessionId)).isLoading,
        )) {
          unawaited(
            ref.read(chatProvider(widget.sessionId).notifier).stopTurn(),
          );
          return KeyEventResult.handled;
        }
        _focusNode.unfocus();
        return KeyEventResult.handled;
      }

      // Tab accepts ghost text (single slash command match) or cycles focus
      if (event.logicalKey == LogicalKeyboardKey.tab) {
        if (_ghostText != null) {
          _controller.text = _ghostText!;
          final ghostLen = _ghostText!.length;
          _controller.selection = TextSelection.collapsed(offset: ghostLen);
          _ghostText = null;
          setState(() {
            _showSlashAutocomplete = false;
            _slashQuery = '';
          });
          return KeyEventResult.handled;
        }
        _focusNode.unfocus();
        return KeyEventResult.handled;
      }
    }

    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    // Listen for focus-input requests from the shortcut system
    ref.listen<bool>(focusInputRequestProvider, (previous, next) {
      if (next) {
        _focusNode.requestFocus();
        if (_controller.text.isEmpty) {
          _controller.text = '/';
          _controller.selection = const TextSelection.collapsed(offset: 1);
        }
        ref.read(focusInputRequestProvider.notifier).state = false;
      }
    });

    // Real provider state, read every build so the chips paint correctly on
    // first frame (not only after a tap).
    final chatState = ref.watch(chatProvider(widget.sessionId));
    final chatNotifier = ref.read(chatProvider(widget.sessionId).notifier);
    final steerArmed = chatNotifier.steerModeArmed;
    final verbosity = ref.watch(verbosityProvider);
    // Watching the TTS state keeps the chip repainted on speaking changes;
    // the on/off flag itself lives on the notifier.
    ref.watch(ttsProvider);
    final ttsNotifier = ref.read(ttsProvider.notifier);
    final roles = CyberpunkColors.active;
    // Session-citizens steer banner (decision b): read-only origins
    // (voice/agent) show the lock line and an explicit interject toggle.
    final readOnlySession = isReadOnlySession(ref.watch(activeSessionProvider));
    final interjectLocked = readOnlySession && !_interjectArmed;
    // C5: the mic control and its behaviour are driven by client.json5 stt.*.
    final sttPrefs = ref.watch(sttPrefsProvider);
    final sttState = sttPrefs.enabled ? ref.watch(sttProvider) : SttState.idle;

    // Expanded mode is clamped to the viewport height so a 40-line draft in a
    // short window (e.g. 1280x700) never overflows the composer; the message
    // list above shrinks instead.
    final expandedMaxLines = _expandedLinesFor(
      MediaQuery.sizeOf(context).height,
    );

    // C6 (iOS only): compact geometry in landscape and an entry box that
    // fills the icon-rail height. Desktop keeps the frozen GUI-C2 metrics
    // through these same fallbacks.
    final ios = isIosPlatform;
    final iosLandscape =
        MediaQuery.orientationOf(context) == Orientation.landscape;
    final railHitSize = ios ? (iosLandscape ? 34.0 : 44.0) : _kRailHitTarget;
    final railVisualSize = ios
        ? (iosLandscape ? 26.0 : 30.0)
        : _kRailButtonSize;
    final railGap = ios ? (iosLandscape ? 0.0 : _kRailGap) : _kRailGap;
    final railHeight = 3 * railHitSize + 2 * railGap;
    final actionSize = ios ? (iosLandscape ? 38.0 : _kSendSize) : _kSendSize;

    final entryField = _EntryField(
      controller: _controller,
      focusNode: _focusNode,
      scrollController: _entryScroll,
      expanded: _entryExpanded,
      minLines: _minLines,
      maxLines: _entryExpanded ? expandedMaxLines : _maxLines,
      hintColor: roles.textMuted,
      fillHeight: ios,
      onToggleExpand: _entryExpanded ? _collapseEntry : _expandEntry,
      onOverflowChanged: (overflowing) {
        if (overflowing == _entryOverflowing) return;
        setState(() => _entryOverflowing = overflowing);
      },
    );

    return Focus(
      onKeyEvent: _handleKeyEvent,
      child: Container(
        key: const ValueKey('composer'),
        // R1: the composer spans the whole centre pane — horizontal padding
        // only, never a max-width (that cap is what produced dead space).
        width: double.infinity,
        padding: const EdgeInsets.symmetric(
          horizontal: _kComposerPadH,
          vertical: _kComposerPadV,
        ),
        decoration: BoxDecoration(
          color: roles.background,
          border: Border(
            top: BorderSide(
              color: _focusNode.hasFocus ? roles.primary : roles.border,
              width: 1,
            ),
          ),
        ),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            // ignore: prefer_const_constructors
            TransientStatusLine(),
            if (_showSlashAutocomplete)
              Align(
                alignment: Alignment.centerLeft,
                child: SlashAutocomplete(
                  query: _slashQuery,
                  selectedIndex: _slashSelectedIndex,
                  skillNames: _skillNames,
                  onSkillSelected: _onSkillNameSelected,
                  projectPaths: _projectPaths,
                  readdirPaths: _readdirPaths,
                  onProjectSelected: _onProjectSelected,
                  onSelected: _onSlashSelected,
                  // ERR-06/07 (2026-12-25): availability hints for failed
                  // data loads — see SlashAutocomplete's docs.
                  skillsUnavailable: _skillNamesLoadFailed,
                  projectsUnavailable: _projectPathsLoadFailed,
                  readdirUnavailable: _readdirLoadFailed,
                  customCommandsUnavailable:
                      _slashRegistry.customCommandsUnavailable,
                  onDismiss: () {
                    setState(() {
                      _showSlashAutocomplete = false;
                      _slashQuery = '';
                    });
                  },
                ),
              ),
            // Attachment chips — image uploads (typed Attachment) plus
            // pending file paths that haven't finished uploading yet, plus
            // the red failed-upload chips. The failed set must be part of
            // this gate: a failed upload removes its pending path, so
            // without it the row disappears and the red chip never renders
            // (D-01, 2026-12-27 — the chip was dead code on exactly the
            // failure it exists to announce).
            if (_attachments.isNotEmpty ||
                _pendingFilePaths.isNotEmpty ||
                _failedUploadNames.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: SingleChildScrollView(
                  scrollDirection: Axis.horizontal,
                  child: Row(
                    children: <Widget>[
                      for (final a in _attachments)
                        Padding(
                          padding: const EdgeInsets.only(right: 4),
                          child: Semantics(
                            button: true,
                            label: 'remove ${a.filename}',
                            onTap: () => _removeAttachment(a),
                            child: ExcludeSemantics(
                              child: Material(
                                type: MaterialType.transparency,
                                child: InkWell(
                                  key: ValueKey(
                                    'composer-attachment-${a.filename}',
                                  ),
                                  onTap: () => _removeAttachment(a),
                                  excludeFromSemantics: true,
                                  borderRadius: BorderRadius.circular(4),
                                  focusColor: roles.primary.withValues(
                                    alpha: 0.15,
                                  ),
                                  child: ConstrainedBox(
                                    constraints: const BoxConstraints(
                                      minWidth: 44,
                                      minHeight: 44,
                                    ),
                                    child: Center(
                                      widthFactor: 1,
                                      child: Text(
                                        '[${a.filename}]',
                                        style: CyberpunkTypography.bodySmall
                                            .copyWith(
                                              color:
                                                  CyberpunkColors.greenSuccess,
                                              fontSize: 11,
                                            ),
                                      ),
                                    ),
                                  ),
                                ),
                              ),
                            ),
                          ),
                        ),
                      for (final p in _pendingFilePaths)
                        Padding(
                          padding: const EdgeInsets.only(right: 4),
                          child: Text(
                            '[${_basename(p)}...]',
                            style: CyberpunkTypography.bodySmall.copyWith(
                              color: CyberpunkColors.orangeGlow,
                              fontSize: 11,
                            ),
                          ),
                        ),
                      // ERR-05 (2026-12-25): failed uploads stay visible as a
                      // red chip until the next send/reset, so a dropped
                      // image is never a silent no-op.
                      for (final name in _failedUploadNames)
                        Padding(
                          padding: const EdgeInsets.only(right: 4),
                          child: Text(
                            '[$name upload failed]',
                            style: CyberpunkTypography.bodySmall.copyWith(
                              color: CyberpunkColors.redAlert,
                              fontSize: 11,
                            ),
                          ),
                        ),
                    ],
                  ),
                ),
              ),
            // ---- Mode chips + composer row ------------------------------
            // Owner ruling 2026-12-25 (second ruling): the steer /
            // verbose:<level> / tts chips stack VERTICALLY as a narrow,
            // hug-content, left-aligned column immediately LEFT of the text
            // entry box; the entry box takes ALL remaining width, with the
            // send button at the far right.
            if (readOnlySession)
              Padding(
                padding: const EdgeInsets.only(bottom: 6),
                child: Row(
                  children: [
                    Icon(Icons.lock_outline, size: 12, color: roles.textMuted),
                    const SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        interjectLocked
                            ? 'read-only session · transcript live · no human steering'
                            : 'interjecting into this session',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 10, color: roles.textMuted),
                      ),
                    ),
                    InkWell(
                      key: const ValueKey('composer-interject'),
                      onTap: () =>
                          setState(() => _interjectArmed = !_interjectArmed),
                      child: Padding(
                        padding: const EdgeInsets.symmetric(
                          horizontal: 6,
                          vertical: 2,
                        ),
                        child: Text(
                          interjectLocked ? 'interject' : 'done',
                          style: TextStyle(
                            fontSize: 10,
                            fontWeight: FontWeight.w600,
                            color: roles.primary,
                          ),
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            // Owner pick (2026-12-29): icon rail. Three 30x30 icon buttons in
            // a 44px-wide column at the entry's top-left, top-aligned with the
            // entry so no blank band sits above it. Each button is a 44x44 hit
            // target (UX-4 floor) with its 30px visual top-centred, and the
            // _kRailGap (4px) sits between the hit boxes — so the visible
            // glyphs sit 44 + 4 = 48px apart and the column is 140px tall. The
            // entry + mic + send sit in a bottom-aligned row taking all
            // remaining width.
            Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    _ComposerRailButton(
                      controlKey: 'composer-steer',
                      hitSize: railHitSize,
                      visualSize: railVisualSize,
                      centerVisual: ios,
                      semanticsLabel: 'steer',
                      tooltip:
                          'steer mode: inject the next message into the '
                          'running turn (ctrl+s)',
                      on: steerArmed,
                      accent: roles.primary,
                      icon: Icon(
                        Icons.bolt,
                        size: _kRailIconSize,
                        color: steerArmed ? roles.primary : roles.textMuted,
                      ),
                      onTap: () {
                        final armed = chatNotifier.toggleSteerMode();
                        showStatusMessage(
                          ref,
                          'steer mode: ${armed ? 'on' : 'off'}',
                        );
                        setState(() {});
                      },
                    ),
                    SizedBox(height: railGap),
                    _ComposerRailButton(
                      controlKey: 'composer-verbose',
                      hitSize: railHitSize,
                      visualSize: railVisualSize,
                      centerVisual: ios,
                      semanticsLabel:
                          'verbose: ${VerbosityLevel.name(verbosity)}',
                      tooltip:
                          'reply verbosity: ${VerbosityLevel.name(verbosity)}'
                          ' - click to cycle (ctrl+v)',
                      on: verbosity == VerbosityLevel.verbose,
                      accent: roles.primary,
                      icon: _VerbosityGlyph(
                        level: verbosity,
                        on: verbosity == VerbosityLevel.verbose,
                        accent: roles.primary,
                        idleColor: roles.textMuted,
                      ),
                      onTap: () {
                        ref.read(verbosityProvider.notifier).cycle();
                        showStatusMessage(
                          ref,
                          'verbosity: '
                          '${VerbosityLevel.name(ref.read(verbosityProvider))}',
                        );
                      },
                    ),
                    SizedBox(height: railGap),
                    _ComposerRailButton(
                      // R3: a positive ON state marks green (secondary),
                      // never the primary action accent.
                      controlKey: 'composer-tts',
                      hitSize: railHitSize,
                      visualSize: railVisualSize,
                      centerVisual: ios,
                      semanticsLabel: 'tts',
                      tooltip: 'read aloud: speak assistant replies (ctrl+t)',
                      on: ttsNotifier.enabled,
                      accent: roles.secondary,
                      icon: Icon(
                        Icons.volume_up,
                        size: _kRailIconSize,
                        color: ttsNotifier.enabled
                            ? roles.secondary
                            : roles.textMuted,
                      ),
                      onTap: () async {
                        // One store: client.json5 (tts.enabled). The shared
                        // client-config store optimistically applies the
                        // value, mirrors it into ttsProvider, and PATCHes the
                        // daemon; a failed PATCH rolls back. Prefs are only a
                        // mirror written by ttsProvider.setEnabled.
                        final next = !ttsNotifier.enabled;
                        try {
                          await ref
                              .read(clientConfigProvider.notifier)
                              .setValue('tts.enabled', next);
                          if (!mounted) return;
                          showStatusMessage(ref, 'tts: ${next ? 'on' : 'off'}');
                        } catch (_) {
                          if (!mounted) return;
                          showStatusMessage(ref, 'tts: change failed');
                        }
                        if (!mounted) return;
                        setState(() {});
                      },
                    ),
                  ],
                ),
                const SizedBox(width: 8),
                // Entry + mic + send take all remaining width, bottom-aligned
                // with each other while the rail stays pinned to the top.
                Expanded(
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.end,
                    children: [
                      // Full-width entry (all remaining horizontal space) with:
                      //  * an expand caret pinned at the TOP when the text
                      //    exceeds the visible area — clicking grows the box
                      //    to the whole prompt; the same icon (pointing down)
                      //    collapses back;
                      //  * a scrollbar on the RIGHT edge, shown only when the
                      //    content is actually scrollable.
                      // C6 (iOS): the entry box is pinned to the icon-rail
                      // height so it fills the row in both orientations.
                      Expanded(
                        child: ios
                            ? SizedBox(height: railHeight, child: entryField)
                            : entryField,
                      ),
                      const SizedBox(width: 8),
                      if (sttPrefs.enabled) ...[
                        _MicButton(
                          recording: sttState == SttState.recording,
                          onTap: _onMicTap,
                          size: actionSize,
                        ),
                        const SizedBox(width: 8),
                      ],
                      _buildSendButton(chatState, actionSize),
                    ],
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  /// Expanded-mode line cap clamped to the available pane height so a long
  /// draft in a short window (e.g. 1280x700) never overflows the composer.
  /// The message list above shrinks instead.
  int _expandedLinesFor(double viewportHeight) {
    if (!viewportHeight.isFinite) return _kExpandedMaxLines;
    // Shell chrome outside the composer (top bar + chat header + footer) plus
    // composer chrome (vertical padding, the always-shown 44px collapse caret
    // while expanded, the entry's 20px vertical content padding, the 1px top
    // border, and slack for the transient status line).
    const double shellChrome = 48 + 48 + 24;
    const double composerChrome = 2 * _kComposerPadV + 44 + 20 + 1 + 24;
    const double lineHeight = 16.5;
    final avail = viewportHeight - shellChrome - composerChrome;
    if (avail <= 0) return _minLines;
    return (avail / lineHeight).floor().clamp(_minLines, _kExpandedMaxLines);
  }

  Widget _buildSendButton(ChatState chatState, double size) {
    return _SendButton(
      loading: chatState.isLoading,
      // #337: once the submit ack lands (isLoading false, isAgentProcessing
      // true) the pinned 44x44 control becomes a visible stop affordance. It
      // reuses the send slot so the composer geometry pins stay intact and
      // routes through the same stopTurn path as Escape.
      processing: chatState.isAgentProcessing,
      size: size,
      onSend: () => _sendNormal(_controller.text),
      onStop: () {
        unawaited(ref.read(chatProvider(widget.sessionId).notifier).stopTurn());
      },
    );
  }

  /// Show an STT failure in the composer's transient status line.
  void _showSttError(String message) {
    if (!mounted) return;
    showStatusMessage(ref, message);
  }

  /// Mic tap: start recording, or stop and apply the transcript.
  Future<void> _onMicTap() async {
    final prefs = ref.read(sttPrefsProvider);
    final notifier = ref.read(sttProvider.notifier);
    if (ref.read(sttProvider) == SttState.recording) {
      try {
        final transcript = await notifier.stopRecording();
        if (!mounted) return;
        _applyTranscript(transcript, autoSend: prefs.autoSend);
      } catch (e) {
        _showSttError('speech-to-text failed: ${surfaceErrorLine(e)}');
      }
      return;
    }
    if (ref.read(sttProvider) == SttState.transcribing) return;
    try {
      await notifier.startRecording(
        language: prefs.language,
        onResult: (_) {},
        onError: (message) {
          if (!mounted) return;
          _showSttError('speech-to-text error: ${surfaceErrorLine(message)}');
        },
      );
      if (!mounted) return;
      if (ref.read(sttProvider) != SttState.recording) {
        _showSttError('speech-to-text unavailable');
      }
    } catch (e) {
      _showSttError('speech-to-text failed: ${surfaceErrorLine(e)}');
    }
  }

  /// Apply a finished transcript: insert at the cursor, or send when
  /// `stt.auto_send` is true.
  void _applyTranscript(String transcript, {required bool autoSend}) {
    final text = transcript.trim();
    if (text.isEmpty) {
      showStatusMessage(ref, 'speech-to-text: no speech detected');
      return;
    }
    if (autoSend) {
      _sendNormal(text);
      return;
    }
    final current = _controller.text;
    final selection = _controller.selection;
    final insertAt = selection.isValid
        ? selection.start.clamp(0, current.length)
        : current.length;
    final before = current.substring(0, insertAt);
    final after = current.substring(insertAt);
    final merged = '$before$text$after';
    _controller.value = TextEditingValue(
      text: merged,
      selection: TextSelection.collapsed(offset: before.length + text.length),
    );
    _focusNode.requestFocus();
    if (mounted) setState(() {});
  }
}

/// 44 x 44 composer mic toggle for speech-to-text dictation (C5).
///
/// Renders an `Icons.mic_none` (idle) or `Icons.mic` (recording) glyph with a
/// tooltip and semantics label; visible only when `stt.enabled` is true.
class _MicButton extends StatelessWidget {
  const _MicButton({
    required this.recording,
    required this.onTap,
    this.size = _kSendSize,
  });

  final bool recording;
  final VoidCallback onTap;
  final double size;

  @override
  Widget build(BuildContext context) {
    final roles = CyberpunkColors.active;
    final label = recording ? 'stop dictation' : 'start dictation';
    return Tooltip(
      message: label,
      excludeFromSemantics: true,
      child: Semantics(
        button: true,
        enabled: true,
        label: label,
        onTap: onTap,
        child: ExcludeSemantics(
          child: Tooltip(
            message: label,
            excludeFromSemantics: true,
            child: Material(
              type: MaterialType.transparency,
              child: InkWell(
                onTap: onTap,
                excludeFromSemantics: true,
                borderRadius: BorderRadius.circular(4),
                focusColor: roles.primary.withValues(alpha: 0.15),
                child: Container(
                  key: const ValueKey('composer-mic'),
                  width: size,
                  height: size,
                  alignment: Alignment.center,
                  decoration: BoxDecoration(
                    color: recording
                        ? roles.secondary.withValues(alpha: 0.15)
                        : Colors.transparent,
                    borderRadius: BorderRadius.circular(4),
                    border: Border.all(
                      color: recording ? roles.secondary : roles.border,
                      width: 1,
                    ),
                  ),
                  child: Icon(
                    recording ? Icons.mic : Icons.mic_none,
                    size: 20,
                    color: recording ? roles.secondary : roles.textMuted,
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Composer icon-rail button: a 44x44 hit target wrapping the 30x30 visual.
///
/// Off: muted glyph on transparent. On: accent 14% tint, 1px inset ring at
/// 55%, and a 3px left bar (shape cue, never colour-only). Wrapped in a
/// hover/focus [Tooltip] that is excluded from semantics so assistive tech
/// reads the short [Semantics] label and toggled state instead. Keyboard
/// focusable: Enter/Space activate via the InkWell's ActivateIntent actions.
class _ComposerRailButton extends StatefulWidget {
  const _ComposerRailButton({
    required this.controlKey,
    required this.semanticsLabel,
    required this.tooltip,
    required this.on,
    required this.accent,
    required this.icon,
    required this.onTap,
    this.hitSize = _kRailHitTarget,
    this.visualSize = _kRailButtonSize,
    this.centerVisual = false,
  });

  /// ValueKey exposed for tests ('composer-steer' etc.).
  final String controlKey;

  /// Short semantics label ('steer', 'verbose: normal', 'tts').
  final String semanticsLabel;

  /// Exact tooltip message (contract C2).
  final String tooltip;

  /// Whether the mode is currently on (drives fill, ring and semantics).
  final bool on;

  /// ON colour — the palette's `secondary` for tts, `primary` otherwise.
  final Color accent;

  /// 15px glyph, already coloured by the caller.
  final Widget icon;

  final VoidCallback onTap;

  /// Touch box size: 44 default, 34 on iOS landscape (C6).
  final double hitSize;

  /// Visual box size: 30 default, 26 on iOS landscape (C6).
  final double visualSize;

  /// Centre the visual in the hit box (iOS) instead of top-aligning it.
  final bool centerVisual;

  @override
  State<_ComposerRailButton> createState() => _ComposerRailButtonState();
}

class _ComposerRailButtonState extends State<_ComposerRailButton> {
  final FocusNode _focusNode = FocusNode(debugLabel: 'composer-rail');
  bool _focused = false;

  @override
  void initState() {
    super.initState();
    _focusNode.addListener(_onFocusChange);
  }

  @override
  void dispose() {
    _focusNode.removeListener(_onFocusChange);
    _focusNode.dispose();
    super.dispose();
  }

  void _onFocusChange() {
    if (_focused == _focusNode.hasFocus) return;
    setState(() => _focused = _focusNode.hasFocus);
  }

  @override
  Widget build(BuildContext context) {
    final roles = CyberpunkColors.active;
    final accent = widget.accent;
    final on = widget.on;
    return Tooltip(
      message: widget.tooltip,
      excludeFromSemantics: true,
      waitDuration: const Duration(milliseconds: 400),
      child: Semantics(
        button: true,
        enabled: true,
        toggled: on,
        label: widget.semanticsLabel,
        onTap: widget.onTap,
        child: ExcludeSemantics(
          child: Material(
            type: MaterialType.transparency,
            child: SizedBox(
              width: widget.hitSize,
              height: widget.hitSize,
              child: InkWell(
                focusNode: _focusNode,
                onTap: widget.onTap,
                excludeFromSemantics: true,
                mouseCursor: SystemMouseCursors.click,
                borderRadius: BorderRadius.circular(4),
                focusColor: accent.withValues(alpha: 0.15),
                hoverColor: roles.surfaceAlt.withValues(alpha: 0.4),
                splashColor: Colors.transparent,
                highlightColor: Colors.transparent,
                child: Align(
                  alignment: widget.centerVisual
                      ? Alignment.center
                      : Alignment.topCenter,
                  child: Container(
                    key: ValueKey(widget.controlKey),
                    width: widget.visualSize,
                    height: widget.visualSize,
                    decoration: BoxDecoration(
                      color: on
                          ? accent.withValues(alpha: 0.14)
                          : Colors.transparent,
                      border: Border.all(
                        color: on
                            ? accent.withValues(alpha: 0.55)
                            : (_focused ? roles.primary : Colors.transparent),
                        width: 1,
                      ),
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: Stack(
                      alignment: Alignment.center,
                      children: [
                        widget.icon,
                        if (on)
                          Positioned(
                            left: 0,
                            top: 5,
                            bottom: 5,
                            child: Container(
                              width: 3,
                              decoration: BoxDecoration(
                                color: accent,
                                borderRadius: const BorderRadius.horizontal(
                                  right: Radius.circular(2),
                                ),
                              ),
                            ),
                          ),
                      ],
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
}

/// Three-bar verbosity glyph: 1, 2 or 3 lit bars for quiet/normal/verbose.
class _VerbosityGlyph extends StatelessWidget {
  const _VerbosityGlyph({
    required this.level,
    required this.on,
    required this.accent,
    required this.idleColor,
  });

  /// 0 = quiet, 1 = normal, 2 = verbose.
  final int level;
  final bool on;
  final Color accent;
  final Color idleColor;

  @override
  Widget build(BuildContext context) {
    final lit = level + 1;
    final active = on ? accent : idleColor;
    final dim = active.withValues(alpha: 0.22);
    return SizedBox(
      width: _kRailIconSize,
      height: _kRailIconSize,
      child: Row(
        mainAxisAlignment: MainAxisAlignment.center,
        crossAxisAlignment: CrossAxisAlignment.end,
        children: <Widget>[
          for (var i = 0; i < 3; i++) ...[
            if (i > 0) const SizedBox(width: 1.5),
            Container(
              width: 3,
              height: 5 + i * 2.5,
              decoration: BoxDecoration(
                color: i < lit ? active : dim,
                borderRadius: BorderRadius.circular(1),
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// The chat composer's text entry area (owner ruling 2026-12-25).
///
/// Layout: an expand caret pinned at the TOP of the field, the entry box
/// itself, and a right-edge scrollbar that appears only when the content is
/// actually scrollable. The caret shows the same overflow signal as the
/// scrollbar: a chevron-up expands the field to fit the whole prompt
/// (lifting the maxLines cap, bounded by a sane cap for enormous pastes);
/// while expanded the same affordance points down and collapses back.
///
/// Keyboard accessible: the caret is a real focusable button (enter/space
/// activate it) and carries semantics labels for assistive tech.
class _EntryField extends StatefulWidget {
  const _EntryField({
    required this.controller,
    required this.focusNode,
    required this.scrollController,
    required this.expanded,
    required this.minLines,
    required this.maxLines,
    required this.hintColor,
    required this.onToggleExpand,
    required this.onOverflowChanged,
    this.fillHeight = false,
  });

  final TextEditingController controller;
  final FocusNode focusNode;
  final ScrollController scrollController;

  /// Whether expand mode is active (maxLines cap lifted).
  final bool expanded;

  final int minLines;
  final int maxLines;
  final Color hintColor;
  final VoidCallback onToggleExpand;

  /// Reports the live overflow signal (content taller than the viewport) up
  /// to [ChatInput], which keeps it as the caret + scrollbar gate.
  final ValueChanged<bool> onOverflowChanged;

  /// C6 (iOS): fill the parent's bounded height instead of sizing to the
  /// min/max line counts, so the entry box matches the icon-rail height.
  final bool fillHeight;

  @override
  State<_EntryField> createState() => _EntryFieldState();
}

class _EntryFieldState extends State<_EntryField> {
  final _caretFocus = FocusNode(debugLabel: 'composer-expand-caret');
  bool _caretFocused = false;
  bool _overflowing = false;

  @override
  void initState() {
    super.initState();
    _caretFocus.addListener(_onCaretFocusChange);
  }

  @override
  void dispose() {
    _caretFocus.removeListener(_onCaretFocusChange);
    _caretFocus.dispose();
    super.dispose();
  }

  void _onCaretFocusChange() {
    if (_caretFocused == _caretFocus.hasFocus) return;
    setState(() => _caretFocused = _caretFocus.hasFocus);
  }

  /// Overflow recomputation, driven by [ScrollMetricsNotification].
  ///
  /// Metrics notifications bubble out of the TextField's inner viewport on
  /// every layout pass (text edits, maxLines flips, window resizes), so this
  /// sees overflow changes that never produce a scroll tick — including the
  /// very first frame that makes the field scrollable.
  bool _onScrollMetrics(ScrollMetricsNotification notification) {
    final m = notification.metrics;
    // maxScrollExtent is the overflow amount (content minus viewport), so
    // "scrollable" is simply a non-zero extent (0.5px tolerance).
    final overflowing = m.maxScrollExtent > 0.5;
    if (overflowing != _overflowing) {
      _overflowing = overflowing;
      widget.onOverflowChanged(overflowing);
      setState(() {});
    }
    return false;
  }

  bool get _showCaret =>
      !widget.fillHeight && (_overflowing || widget.expanded);

  Widget _buildFillField() {
    final roles = CyberpunkColors.active;
    return TextField(
      controller: widget.controller,
      focusNode: widget.focusNode,
      scrollController: widget.scrollController,
      style: CyberpunkTypography.bodyMedium.copyWith(
        color: CyberpunkColors.greenSuccess,
        fontFamily: 'SourceCodePro',
      ),
      cursorColor: Colors.transparent,
      cursorWidth: 0,
      expands: true,
      minLines: null,
      maxLines: null,
      textAlignVertical: TextAlignVertical.top,
      decoration: InputDecoration(
        hintText: 'enter send...',
        hintStyle: CyberpunkTypography.bodySmall.copyWith(
          color: widget.hintColor,
          fontFamily: 'SourceCodePro',
          fontSize: 12,
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 10, vertical: 9),
        isDense: true,
        filled: true,
        fillColor: CyberpunkColors.black,
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(4),
          borderSide: BorderSide(color: roles.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(4),
          borderSide: BorderSide(color: roles.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(4),
          borderSide: BorderSide(color: roles.primary),
        ),
      ),
      keyboardType: TextInputType.multiline,
      textCapitalization: TextCapitalization.none,
      onSubmitted: (_) {},
    );
  }

  @override
  Widget build(BuildContext context) {
    final roles = CyberpunkColors.active;
    return NotificationListener<ScrollMetricsNotification>(
      onNotification: _onScrollMetrics,
      child: Column(
        mainAxisSize: widget.fillHeight ? MainAxisSize.max : MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Expand caret — TOP of the entry area. Only rendered while the
          // text exceeds the visible area (or the field is expanded, so the
          // collapse affordance stays reachable).
          if (_showCaret)
            Align(
              alignment: Alignment.centerLeft,
              child: Semantics(
                button: true,
                enabled: true,
                label: widget.expanded
                    ? 'collapse message entry'
                    : 'expand message entry',
                onTap: widget.onToggleExpand,
                child: Focus(
                  focusNode: _caretFocus,
                  onKeyEvent: (node, event) {
                    if (event is! KeyDownEvent) {
                      return KeyEventResult.ignored;
                    }
                    final key = event.logicalKey;
                    if (key == LogicalKeyboardKey.enter ||
                        key == LogicalKeyboardKey.space) {
                      widget.onToggleExpand();
                      return KeyEventResult.handled;
                    }
                    return KeyEventResult.ignored;
                  },
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: widget.onToggleExpand,
                    child: Container(
                      key: const ValueKey('composer-expand-caret'),
                      constraints: const BoxConstraints(
                        minWidth: 44,
                        minHeight: 44,
                      ),
                      alignment: Alignment.centerLeft,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 1,
                      ),
                      decoration: BoxDecoration(
                        color: widget.expanded
                            ? roles.primary.withValues(alpha: 0.10)
                            : Colors.transparent,
                        border: Border.all(
                          color: _caretFocused
                              ? roles.primaryBright
                              : roles.border,
                          width: 1,
                        ),
                        borderRadius: BorderRadius.circular(4),
                      ),
                      child: Icon(
                        widget.expanded
                            ? Icons.keyboard_arrow_down
                            : Icons.keyboard_arrow_up,
                        size: 16,
                        color: widget.expanded
                            ? roles.primary
                            : roles.textMuted,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          // Entry box itself, with a scrollbar on the RIGHT edge. The
          // scrollbar widget is present exactly while the content is
          // scrollable and gone when the draft fits (literal "only when
          // scrollable"); the thumb is pinned visible while present.
          // The Material 3 default adds a 12px end gutter which would break
          // the full-width ruling — zeroed so the field spans every pixel.
          if (widget.fillHeight)
            Expanded(child: _buildFillField())
          else if (_overflowing || widget.expanded)
            Scrollbar(
              controller: widget.scrollController,
              thumbVisibility: true,
              interactive: true,
              child: TextField(
                controller: widget.controller,
                focusNode: widget.focusNode,
                scrollController: widget.scrollController,
                style: CyberpunkTypography.bodyMedium.copyWith(
                  color: CyberpunkColors.greenSuccess,
                  fontFamily: 'SourceCodePro',
                ),
                cursorColor: Colors.transparent,
                cursorWidth: 0,
                decoration: InputDecoration(
                  // Owner ruling 2026-12-25: the keybind hint line under the
                  // chat is gone; 'enter send...' is ghost text inside the
                  // entry box, vanishing on first keystroke (Flutter clears
                  // the hint the moment text is typed).
                  hintText: 'enter send...',
                  hintStyle: CyberpunkTypography.bodySmall.copyWith(
                    color: widget.hintColor,
                    fontFamily: 'SourceCodePro',
                    fontSize: 12,
                  ),
                  border: InputBorder.none,
                  contentPadding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 10,
                  ),
                  isDense: true,
                  filled: true,
                  fillColor: CyberpunkColors.black,
                ),
                minLines: widget.minLines,
                maxLines: widget.maxLines,
                keyboardType: TextInputType.multiline,
                textCapitalization: TextCapitalization.none,
                onSubmitted: (_) {},
              ),
            )
          else
            TextField(
              controller: widget.controller,
              focusNode: widget.focusNode,
              scrollController: widget.scrollController,
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.greenSuccess,
                fontFamily: 'SourceCodePro',
              ),
              cursorColor: Colors.transparent,
              cursorWidth: 0,
              decoration: InputDecoration(
                hintText: 'enter send...',
                hintStyle: CyberpunkTypography.bodySmall.copyWith(
                  color: widget.hintColor,
                  fontFamily: 'SourceCodePro',
                  fontSize: 12,
                ),
                border: InputBorder.none,
                contentPadding: const EdgeInsets.symmetric(
                  horizontal: 8,
                  vertical: 10,
                ),
                isDense: true,
                filled: true,
                fillColor: CyberpunkColors.black,
              ),
              minLines: widget.minLines,
              maxLines: widget.maxLines,
              keyboardType: TextInputType.multiline,
              textCapitalization: TextCapitalization.none,
              onSubmitted: (_) {},
            ),
        ],
      ),
    );
  }
}

/// 44 x 44 primary send/stop control with a keyboard focus ring (GUI-C2).
///
/// Three states share the frozen box: loading (spinner, disabled), an
/// in-flight agent turn (stop affordance, #337) and idle (send arrow).
class _SendButton extends StatefulWidget {
  const _SendButton({
    required this.loading,
    required this.processing,
    required this.onSend,
    required this.onStop,
    this.size = _kSendSize,
  });

  final bool loading;
  final bool processing;
  final VoidCallback onSend;
  final VoidCallback onStop;
  final double size;

  @override
  State<_SendButton> createState() => _SendButtonState();
}

class _SendButtonState extends State<_SendButton> {
  final FocusNode _focusNode = FocusNode(debugLabel: 'composer-send');
  bool _focused = false;

  @override
  void initState() {
    super.initState();
    _focusNode.addListener(_onFocusChange);
  }

  @override
  void dispose() {
    _focusNode.removeListener(_onFocusChange);
    _focusNode.dispose();
    super.dispose();
  }

  void _onFocusChange() {
    if (_focused == _focusNode.hasFocus) return;
    setState(() => _focused = _focusNode.hasFocus);
  }

  void _activate() {
    if (widget.loading) return;
    if (widget.processing) {
      widget.onStop();
      return;
    }
    widget.onSend();
  }

  @override
  Widget build(BuildContext context) {
    final roles = CyberpunkColors.active;
    final stopping = widget.processing && !widget.loading;
    return Semantics(
      button: true,
      enabled: !widget.loading,
      label: stopping ? 'stop turn' : 'send',
      child: Focus(
        focusNode: _focusNode,
        onKeyEvent: (node, event) {
          if (event is! KeyDownEvent) return KeyEventResult.ignored;
          final key = event.logicalKey;
          if (key == LogicalKeyboardKey.enter ||
              key == LogicalKeyboardKey.space) {
            _activate();
            return KeyEventResult.handled;
          }
          return KeyEventResult.ignored;
        },
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: widget.loading ? null : _activate,
          child: Container(
            key: const ValueKey('composer-send'),
            width: widget.size,
            height: widget.size,
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: widget.loading
                  ? roles.primaryDark
                  : stopping
                  ? roles.error
                  : roles.primary,
              borderRadius: BorderRadius.circular(4),
              // Focus ring: drawn inside the 44x44 box so the pinned size
              // never changes.
              border: _focused
                  ? Border.all(color: roles.primaryBright, width: 2)
                  : null,
            ),
            child: widget.loading
                ? SizedBox(
                    width: 18,
                    height: 18,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      valueColor: AlwaysStoppedAnimation<Color>(
                        roles.background.withValues(alpha: 0.8),
                      ),
                    ),
                  )
                : stopping
                ? Icon(Icons.stop, color: roles.background, size: 20)
                : Icon(Icons.arrow_upward, color: roles.background, size: 20),
          ),
        ),
      ),
    );
  }
}
