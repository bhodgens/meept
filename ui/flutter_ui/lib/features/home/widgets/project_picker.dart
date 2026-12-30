import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show Project;
import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../overwatch/overwatch_provider.dart'
    show overwatchAllProjectsViewProvider;

/// App-wide project selector for the shell top bar.
///
/// The picker shows the effective project context (explicit
/// [activeProjectProvider], else the resolved active project) and opens an
/// anchored dropdown with a typeahead search field. Choosing a project writes
/// [activeProjectProvider], which re-scopes Tasks and Plans and highlights the
/// matching project group in the sessions column.
class ProjectPicker extends ConsumerWidget {
  const ProjectPicker({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final global = ref.watch(projectScopeProvider) == ProjectScope.global;
    final explicit = ref.watch(activeProjectProvider);
    final current = ref.watch(currentProjectProvider);
    final effective =
        explicit ??
        (current.isActive
            ? Project(
                id: current.id,
                name: current.name,
                mode: current.mode,
                branch: current.branch,
                localPath: current.localPath,
              )
            : null);
    final label = global
        ? 'all projects'
        : (effective?.name ?? 'no project').toLowerCase();
    // Global scope disables the picker: the dropdown cannot pick a project
    // scope while every surface shows all projects.
    final muted = global || effective == null;

    return Builder(
      builder: (buttonContext) => Material(
        type: MaterialType.transparency,
        child: InkWell(
          key: const ValueKey('topbar-project-picker'),
          borderRadius: BorderRadius.circular(4),
          onTap: () {
            if (global) {
              // Owner ruling 2026-12-30: clicking the project name selector
              // de-toggles global and opens the project dropdown.
              ref.read(projectScopeProvider.notifier).state =
                  ProjectScope.project;
              ref.read(overwatchAllProjectsViewProvider.notifier).state = false;
            }
            _openPicker(buttonContext, ref, effective?.id);
          },
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 6),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(
                  Icons.folder_outlined,
                  size: 14,
                  color: muted ? palette.textMuted : palette.primary,
                ),
                const SizedBox(width: 5),
                Flexible(
                  child: Text(
                    label,
                    key: const ValueKey('topbar-project-name'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: muted ? palette.textMuted : palette.textPrimary,
                      fontSize: 11,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
                if (!global) ...[
                  const SizedBox(width: 2),
                  Icon(Icons.expand_more, size: 15, color: palette.textMuted),
                ],
              ],
            ),
          ),
        ),
      ),
    );
  }

  Future<void> _openPicker(
    BuildContext buttonContext,
    WidgetRef ref,
    String? currentId,
  ) async {
    final buttonBox = buttonContext.findRenderObject() as RenderBox?;
    final overlay = Overlay.of(buttonContext, rootOverlay: true);
    final overlayBox = overlay.context.findRenderObject() as RenderBox?;
    if (buttonBox == null || overlayBox == null) return;

    final offset = buttonBox.localToGlobal(Offset.zero, ancestor: overlayBox);
    final screenWidth = overlayBox.size.width;
    final screenHeight = overlayBox.size.height;
    final width = math.min(360.0, screenWidth - 16);
    final left = offset.dx.clamp(8.0, screenWidth - width - 8);
    final top = offset.dy + buttonBox.size.height + 4;
    final maxHeight = math
        .min(360.0, screenHeight - top - 8)
        .clamp(120.0, 360.0);

    final selected = await showGeneralDialog<Project>(
      context: buttonContext,
      barrierDismissible: true,
      barrierLabel: 'close project picker',
      barrierColor: Colors.transparent,
      transitionDuration: const Duration(milliseconds: 80),
      pageBuilder: (dialogContext, _, _) => Stack(
        children: [
          Positioned(
            left: left,
            top: top,
            width: width,
            child: _ProjectPickerPopup(
              currentId: currentId,
              maxHeight: maxHeight,
              onPick: (project) => Navigator.of(dialogContext).pop(project),
            ),
          ),
        ],
      ),
      transitionBuilder: (_, animation, _, child) =>
          FadeTransition(opacity: animation, child: child),
    );
    if (selected != null) {
      ref.read(activeProjectProvider.notifier).state = selected;
    }
  }
}

class _ProjectPickerPopup extends ConsumerStatefulWidget {
  const _ProjectPickerPopup({
    required this.currentId,
    required this.maxHeight,
    required this.onPick,
  });

  final String? currentId;
  final double maxHeight;
  final ValueChanged<Project> onPick;

  @override
  ConsumerState<_ProjectPickerPopup> createState() =>
      _ProjectPickerPopupState();
}

class _ProjectPickerPopupState extends ConsumerState<_ProjectPickerPopup> {
  final TextEditingController _search = TextEditingController();

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  List<Project> _filtered(List<Project> projects) {
    final query = _search.text.trim().toLowerCase();
    if (query.isEmpty) return projects;
    return projects
        .where((p) {
          return p.name.toLowerCase().contains(query) ||
              p.id.toLowerCase().contains(query) ||
              p.localPath.toLowerCase().contains(query);
        })
        .toList(growable: false);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final projectsAsync = ref.watch(projectsListProvider);
    return Material(
      color: palette.surface,
      elevation: 12,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(4),
        side: BorderSide(color: palette.border),
      ),
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: widget.maxHeight),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(8, 8, 8, 6),
              child: TextField(
                key: const ValueKey('project-picker-search'),
                controller: _search,
                autofocus: true,
                onChanged: (_) => setState(() {}),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 12,
                ),
                decoration: InputDecoration(
                  isDense: true,
                  hintText: 'search projects…',
                  hintStyle: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 11,
                  ),
                  prefixIcon: Icon(
                    Icons.search,
                    size: 15,
                    color: palette.textMuted,
                  ),
                  prefixIconConstraints: const BoxConstraints(
                    minWidth: 28,
                    minHeight: 28,
                  ),
                  contentPadding: const EdgeInsets.symmetric(vertical: 8),
                  enabledBorder: OutlineInputBorder(
                    borderSide: BorderSide(color: palette.border),
                    borderRadius: BorderRadius.circular(4),
                  ),
                  focusedBorder: OutlineInputBorder(
                    borderSide: BorderSide(color: palette.primary),
                    borderRadius: BorderRadius.circular(4),
                  ),
                ),
              ),
            ),
            Container(height: 1, color: palette.border),
            Flexible(
              child: projectsAsync.when(
                loading: () => Padding(
                  padding: const EdgeInsets.all(12),
                  child: Text(
                    'loading projects',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
                error: (_, _) => Padding(
                  key: const ValueKey('project-picker-error'),
                  padding: const EdgeInsets.all(12),
                  child: Text(
                    'projects unavailable',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.error,
                      fontSize: 11,
                    ),
                  ),
                ),
                data: (projects) {
                  if (projects.isEmpty) {
                    return Padding(
                      key: const ValueKey('project-picker-empty'),
                      padding: const EdgeInsets.all(12),
                      child: Text(
                        'no projects',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 11,
                        ),
                      ),
                    );
                  }
                  final filtered = _filtered(projects);
                  if (filtered.isEmpty) {
                    return Padding(
                      key: const ValueKey('project-picker-empty'),
                      padding: const EdgeInsets.all(12),
                      child: Text(
                        'no matching projects',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 11,
                        ),
                      ),
                    );
                  }
                  return ListView.builder(
                    key: const ValueKey('project-picker-list'),
                    padding: const EdgeInsets.symmetric(vertical: 4),
                    shrinkWrap: true,
                    itemCount: filtered.length,
                    itemBuilder: (context, index) {
                      final project = filtered[index];
                      final selected = project.id == widget.currentId;
                      return Material(
                        type: MaterialType.transparency,
                        child: InkWell(
                          key: ValueKey('project-option-${project.id}'),
                          onTap: () => widget.onPick(project),
                          child: Container(
                            padding: const EdgeInsets.symmetric(
                              horizontal: 10,
                              vertical: 7,
                            ),
                            color: selected
                                ? palette.surfaceAlt
                                : Colors.transparent,
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(
                                  project.name.toLowerCase(),
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: CyberpunkTypography.bodySmall.copyWith(
                                    color: selected
                                        ? palette.primary
                                        : palette.textPrimary,
                                    fontSize: 12,
                                    fontWeight: selected
                                        ? FontWeight.w600
                                        : FontWeight.w400,
                                  ),
                                ),
                                if (project.localPath.isNotEmpty) ...[
                                  const SizedBox(height: 2),
                                  Text(
                                    project.localPath.toLowerCase(),
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: CyberpunkTypography.bodySmall
                                        .copyWith(
                                          color: palette.textMuted,
                                          fontSize: 10,
                                        ),
                                  ),
                                ],
                              ],
                            ),
                          ),
                        ),
                      );
                    },
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}
