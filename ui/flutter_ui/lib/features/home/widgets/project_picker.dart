import 'dart:math' as math;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show Project;
import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// Request counter for opening the project picker without a button tap (the
/// command palette's `projects` row bumps it). Increment to request an open.
final projectPickerOpenRequestProvider = StateProvider<int>((ref) => 0);

/// App-wide project selector for the shell top bar.
///
/// The picker shows the effective project context (explicit
/// [activeProjectProvider], else the resolved active project) and opens an
/// anchored dropdown with a typeahead search field. Choosing a project writes
/// [activeProjectProvider], which re-scopes Tasks and Plans and highlights the
/// matching project group in the sessions column.
class ProjectPicker extends ConsumerStatefulWidget {
  const ProjectPicker({super.key});

  @override
  ConsumerState<ProjectPicker> createState() => _ProjectPickerState();
}

class _ProjectPickerState extends ConsumerState<ProjectPicker> {
  final GlobalKey _anchorKey = GlobalKey();
  ProviderSubscription<int>? _openRequestSub;

  @override
  void initState() {
    super.initState();
    // Registered ONCE (not in build): a ref.listen in build is re-subscribed
    // on every rebuild and re-fires for the same pending bump, which opened
    // the picker once per rebuild (3 dialogs stacked).
    _openRequestSub = ref.listenManual<int>(projectPickerOpenRequestProvider, (
      _,
      _,
    ) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _openFromRequest();
      });
    });
  }

  @override
  void dispose() {
    _openRequestSub?.close();
    super.dispose();
  }

  /// Open the dropdown from a palette request (no tap on the chip).
  void _openFromRequest() {
    // Only the picker on the CURRENT route responds: during a route
    // transition more than one shell can still be mounted, and a shared
    // request bump would otherwise open one dialog per mounted picker.
    if (ModalRoute.of(context)?.isCurrent == false) return;
    final anchor = _anchorKey.currentContext;
    if (anchor == null) return;
    _pickScope();
    _openPicker(anchor, ref, ref.read(scopedProjectProvider)?.id);
  }

  /// Clicking the project selector in global scope de-toggles global and
  /// opens the dropdown (owner ruling 2026-12-30).
  void _pickScope() {
    if (ref.read(projectScopeProvider) != ProjectScope.global) return;
    ref.read(projectScopeProvider.notifier).state = ProjectScope.project;
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final global = ref.watch(projectScopeProvider) == ProjectScope.global;
    // R4-10 (bughunt 2026-12-31 iter-2): ONE resolver — [scopedProjectProvider]
    // (null in global scope, else the explicit pick, else the daemon-active
    // project). The two inline copies here could drift from it.
    final effective = ref.watch(scopedProjectProvider);
    final label = global
        ? 'all projects'
        : (effective?.name ?? 'no project').toLowerCase();
    // Clicking the selector in global scope de-toggles global and opens the
    // project dropdown, so the control stays live (not disabled) there.
    final muted = !global && effective == null;

    return Builder(
      builder: (buttonContext) => Material(
        type: MaterialType.transparency,
        child: KeyedSubtree(
          key: _anchorKey,
          child: InkWell(
            key: const ValueKey('topbar-project-picker'),
            borderRadius: BorderRadius.circular(4),
            onTap: () {
              _pickScope();
              _openPicker(
                buttonContext,
                ref,
                ref.read(scopedProjectProvider)?.id,
              );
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
                  const SizedBox(width: 2),
                  Icon(
                    Icons.expand_more,
                    size: 15,
                    color: muted ? palette.textMuted : palette.primary,
                  ),
                ],
              ),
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
