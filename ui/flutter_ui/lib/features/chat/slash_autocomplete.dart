import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';

import '../../core/slash_commands.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';

/// Slash command autocomplete popup overlay.
///
/// Displays up to 8 matching commands below the input field.
/// The selected index is owned by the parent (ChatInput) and passed down so
/// that both the parent's key handler and this widget's own Focus tree stay
/// in sync. Arrow-key navigation is handled by the parent; this widget only
/// handles click selection, Tab/Enter to accept, and Escape to dismiss.
///
/// When the query starts with `/skill ` (trailing space), the popup switches
/// to skill-name mode and shows matching entries from [skillNames] instead of
/// the command list.
///
/// When the query starts with `/project ` (trailing space), the popup shows
/// matching project paths from [projectPaths].
class SlashAutocomplete extends StatefulWidget {
  final String query;

  /// Parent-owned selection index (0-based within the visible 8-item window).
  final int selectedIndex;
  final void Function(SlashCommand command)? onSelected;
  final VoidCallback? onDismiss;

  /// Skill names injected from the parent; used to suggest skill name
  /// completions after the user types `/skill `.
  final List<String> skillNames;

  /// Called when the user accepts a skill name suggestion.  The parent
  /// typically inserts `/skill <name> ` into the input.
  final void Function(String skillName)? onSkillSelected;

  /// Project paths for `/project ` autocomplete (registered projects).
  final List<String> projectPaths;

  /// Filesystem readdir paths for `/project ` typeahead fallback.
  final List<String> readdirPaths;

  /// ERR-06 (2026-12-25): true when the skills/projects/readdir load failed —
  /// the popup renders a one-line "unavailable" hint in the matching mode so a
  /// dead daemon does not masquerade as an empty registry.
  final bool skillsUnavailable;
  final bool projectsUnavailable;
  final bool readdirUnavailable;

  /// ERR-07 (2026-12-25): true when the daemon's custom slash command fetch
  /// failed — the `/` popup notes "custom commands unavailable".
  final bool customCommandsUnavailable;

  /// Called when the user accepts a project path suggestion.
  final void Function(String path)? onProjectSelected;

  const SlashAutocomplete({
    super.key,
    required this.query,
    required this.selectedIndex,
    this.onSelected,
    this.onDismiss,
    this.skillNames = const [],
    this.onSkillSelected,
    this.projectPaths = const [],
    this.readdirPaths = const [],
    this.onProjectSelected,
    this.skillsUnavailable = false,
    this.projectsUnavailable = false,
    this.readdirUnavailable = false,
    this.customCommandsUnavailable = false,
  });

  @override
  State<SlashAutocomplete> createState() => _SlashAutocompleteState();
}

class _SlashAutocompleteState extends State<SlashAutocomplete> {
  static final _registry = SlashCommandRegistry();

  late List<SlashCommand> _matches;
  late List<String> _skillMatches;
  late List<String> _projectMatches;
  late bool _skillMode;
  late bool _projectMode;

  @override
  void initState() {
    super.initState();
    _updateMatches();
    _isStateReady = true;
  }

  @override
  void didUpdateWidget(covariant SlashAutocomplete oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.query != widget.query ||
        oldWidget.skillNames != widget.skillNames ||
        oldWidget.projectPaths != widget.projectPaths ||
        oldWidget.readdirPaths != widget.readdirPaths) {
      _updateMatches();
    }
  }

  /// Returns the argument portion after `/skill ` (or `null` if the query
  /// is not in skill-name mode).
  static String? _skillArg(String query) {
    if (!query.startsWith('/skill ')) return null;
    return query.substring('/skill '.length);
  }

  /// Returns the argument portion after `/project ` (or `null` if the query
  /// is not in project-path mode).
  static String? _projectArg(String query) {
    if (!query.startsWith('/project ')) return null;
    return query.substring('/project '.length);
  }

  void _updateMatches() {
    final skillArg = _skillArg(widget.query);
    final projectArg = _projectArg(widget.query);

    _skillMode = skillArg != null;
    _projectMode = projectArg != null;

    if (_skillMode) {
      // In skill-name mode, filter skill names by the argument prefix.
      final lowerArg = skillArg!.toLowerCase();
      _skillMatches = widget.skillNames
          .where((n) => n.toLowerCase().startsWith(lowerArg))
          .take(8)
          .toList();
      _matches = const [];
      _projectMatches = const [];
    } else if (_projectMode) {
      // In project-path mode, filter project paths by the argument prefix.
      // Merge registered projects with filesystem readdir results.
      final lowerArg = projectArg!.toLowerCase();
      final allPaths = [...widget.projectPaths, ...widget.readdirPaths];
      _projectMatches = allPaths
          .where((p) => p.toLowerCase().contains(lowerArg))
          .take(8)
          .toList();
      _matches = const [];
      _skillMatches = const [];
    } else {
      _skillMatches = const [];
      _projectMatches = const [];
      _matches = _registry.match(widget.query);
    }

    final empty = _skillMode
        ? _skillMatches.isEmpty
        : _projectMode
        ? _projectMatches.isEmpty
        : _matches.isEmpty;
    if (empty) {
      // Defer dismiss to avoid calling parent setState during child build
      // (bug F8: onDismiss during initState/didUpdateWidget triggers parent
      // rebuild while child is still building).
      WidgetsBinding.instance.addPostFrameCallback((_) {
        widget.onDismiss?.call();
      });
      return;
    }
    if (!_isStateReady) return;
    setState(() {});
  }

  /// Set to true once initState has finished, so _updateMatches can
  /// safely call setState on subsequent invocations (e.g. from didUpdateWidget).
  bool _isStateReady = false;

  void _accept() {
    if (_skillMode) {
      if (_skillMatches.isEmpty) return;
      final visible = _skillMatches.take(8).toList();
      final idx = widget.selectedIndex.clamp(0, visible.length - 1);
      widget.onSkillSelected?.call(visible[idx]);
      return;
    }
    if (_projectMode) {
      if (_projectMatches.isEmpty) return;
      final visible = _projectMatches.take(8).toList();
      final idx = widget.selectedIndex.clamp(0, visible.length - 1);
      widget.onProjectSelected?.call(visible[idx]);
      return;
    }
    if (_matches.isEmpty) return;
    final visible = _matches.take(8).toList();
    final idx = widget.selectedIndex.clamp(0, visible.length - 1);
    widget.onSelected?.call(visible[idx]);
  }

  KeyEventResult _handleKeyEvent(FocusNode node, KeyEvent event) {
    if (event is KeyDownEvent) {
      // Arrow-key navigation is handled by the parent (ChatInput) which owns
      // the selected index. We only handle accept/cancel here.
      if (event.logicalKey == LogicalKeyboardKey.tab ||
          event.logicalKey == LogicalKeyboardKey.enter) {
        _accept();
        return KeyEventResult.handled;
      }
      if (event.logicalKey == LogicalKeyboardKey.escape) {
        widget.onDismiss?.call();
        return KeyEventResult.handled;
      }
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    // ERR-06/07 (2026-12-25): one-line availability hints. The skill/project
    // hints fire in their own modes (that is the data the mode browses); the
    // custom-commands hint shows in plain command mode since that is where
    // the daemon-provided entries would appear.
    if (_skillMode) {
      if (_skillMatches.isEmpty) {
        if (widget.skillsUnavailable) {
          return _buildPopup(
            itemCount: 0,
            itemBuilder: (context, index) => const SizedBox.shrink(),
            hint: 'skills unavailable',
          );
        }
        return const SizedBox.shrink();
      }
      final visible = _skillMatches.take(8).toList();
      return _buildPopup(
        itemCount: visible.length,
        itemBuilder: (context, index) {
          final name = visible[index];
          final isSelected = index == widget.selectedIndex;
          return _buildSkillItem(name, isSelected);
        },
        hint: widget.skillsUnavailable ? 'skills unavailable' : null,
      );
    }

    if (_projectMode) {
      if (_projectMatches.isEmpty) {
        if (widget.projectsUnavailable || widget.readdirUnavailable) {
          return _buildPopup(
            itemCount: 0,
            itemBuilder: (context, index) => const SizedBox.shrink(),
            hint: 'projects unavailable',
          );
        }
        return const SizedBox.shrink();
      }
      final visible = _projectMatches.take(8).toList();
      return _buildPopup(
        itemCount: visible.length,
        itemBuilder: (context, index) {
          final path = visible[index];
          final isSelected = index == widget.selectedIndex;
          return _buildProjectItem(path, isSelected);
        },
        hint: (widget.projectsUnavailable || widget.readdirUnavailable)
            ? 'projects unavailable'
            : null,
      );
    }

    if (_matches.isEmpty) return const SizedBox.shrink();
    final visible = _matches.take(8).toList();
    return _buildPopup(
      itemCount: visible.length,
      itemBuilder: (context, index) {
        final cmd = visible[index];
        final isSelected = index == widget.selectedIndex;
        return _buildItem(cmd, widget.query, isSelected, index);
      },
      hint: widget.customCommandsUnavailable
          ? 'custom commands unavailable'
          : null,
    );
  }

  /// Shared popup container for command, skill-name, and project-path modes.
  /// [hint] (ERR-06/07, 2026-12-25) renders a one-line unavailability notice
  /// above the suggestion list — an empty suggestion set from a failed load
  /// must not read as "no such data exists".
  Widget _buildPopup({
    required int itemCount,
    required IndexedWidgetBuilder itemBuilder,
    String? hint,
  }) {
    return Focus(
      onKeyEvent: _handleKeyEvent,
      child: Container(
        margin: const EdgeInsets.only(bottom: 4),
        constraints: const BoxConstraints(maxHeight: 280, maxWidth: 360),
        decoration: BoxDecoration(
          color: CyberpunkColors.darkGray,
          border: Border.all(color: CyberpunkColors.orangePrimary, width: 1),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Material(
          color: CyberpunkColors.blackTransparent(0.0),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              if (hint != null)
                Padding(
                  padding: const EdgeInsets.fromLTRB(12, 6, 12, 0),
                  child: Align(
                    alignment: Alignment.centerLeft,
                    child: Text(
                      hint,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.yellowWarning,
                        fontSize: 10,
                      ),
                    ),
                  ),
                ),
              Flexible(
                child: ListView.builder(
                  shrinkWrap: true,
                  itemCount: itemCount,
                  itemBuilder: itemBuilder,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// Build a skill-name autocomplete row.
  Widget _buildSkillItem(String name, bool isSelected) {
    return InkWell(
      onTap: _accept,
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
        color: isSelected
            ? CyberpunkColors.orangePrimary.withValues(alpha: 0.15)
            : null,
        child: Row(
          children: [
            Text(
              name.toLowerCase(),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.greenSuccess,
                fontWeight: FontWeight.bold,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// Build a project-path autocomplete row.
  Widget _buildProjectItem(String path, bool isSelected) {
    return InkWell(
      onTap: _accept,
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
        color: isSelected
            ? CyberpunkColors.orangePrimary.withValues(alpha: 0.15)
            : null,
        child: Row(
          children: [
            Icon(Icons.folder, size: 16, color: CyberpunkColors.orangePrimary),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                path,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.orangeGlow,
                  fontFamily: 'SourceCodePro',
                  fontSize: 11,
                ),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildItem(
    SlashCommand cmd,
    String prefix,
    bool isSelected,
    int index,
  ) {
    // Highlight the matching portion of the command name
    final prefixLen = prefix.length.clamp(0, cmd.name.length);
    final highlighted = cmd.name.substring(0, prefixLen);
    final rest = cmd.name.substring(prefixLen);

    return InkWell(
      onTap: () {
        _accept();
      },
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
        color: isSelected
            ? CyberpunkColors.orangePrimary.withValues(alpha: 0.15)
            : null,
        child: Row(
          children: [
            Text.rich(
              TextSpan(
                children: [
                  TextSpan(
                    text: highlighted,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.orangePrimary,
                      fontWeight: FontWeight.bold,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                  TextSpan(
                    text: rest,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.greenSuccess,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                ],
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                cmd.description,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                  fontSize: 10,
                ),
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
