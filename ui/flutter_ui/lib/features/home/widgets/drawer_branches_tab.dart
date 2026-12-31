import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show BranchInfo, Plan;
import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/loading.dart' show LoadingNote;

/// Row handle for one branch: `drawer-branch-row:<name>`.
Key branchRowKey(String name) => ValueKey('drawer-branch-row:$name');

/// `THIS PLAN` tag handle for the plan's branch row: `drawer-branch-plan:<name>`.
Key branchPlanTagKey(String name) => ValueKey('drawer-branch-plan:$name');

/// The daemon's explicit "no branch" binding marker
/// (internal/plan/worktree_ref.go: `detached at <sha>`). Phase worktrees are
/// created on real branches (`meept/phase/<task>/<phase>`), so a plan is
/// normally bound to a branch the drawer can tag. This marker is the edge
/// case: a legacy row written by an older daemon, or a pre-existing worktree
/// whose HEAD genuinely is detached. The drawer must treat it as a statement
/// about a detached HEAD, never as a branch name to match against the
/// project's branch list.
const String kDetachedWorktreeRefPrefix = 'detached at ';

/// The drawer's branches tab: the SELECTED PLAN's project's branches, with
/// the branch the plan runs on marked.
///
/// SCOPE (wire truth, verified): git branches are PROJECT-scoped —
/// `GET /api/v1/projects/{id}/branches` (`listBranches`) returns
/// `{name, is_current, is_head}`. A plan carries `project_id`; the isolated
/// worktree it was provisioned into is recorded on the plan as
/// `worktree_path`/`worktree_branch` (internal/plan/plan.go) when parallel
/// phase provisioning runs. This pane renders the project's branches and
/// marks:
///
///  * `current` — the branch the daemon has checked out (`is_current`, or
///    `is_head` for a detached HEAD). Always spelled out, never colour-only.
///  * `THIS PLAN` — the branch the plan recorded on its worktree binding
///    ([Plan.worktreeBranch]). That is normally the REAL branch the phase
///    worktree lives on (`meept/phase/<task>/<phase>`), so the tag lands on a
///    normal row of the project's branch list; when the plan has no binding
///    (serial mode, non-git project, legacy row) the branch its SOURCE SESSION
///    recorded in `detection_context.git_branch` (see
///    [sessionRecordedBranchProvider]) stands in. When neither names a branch
///    the pane says it shows the project's current branch instead of guessing.
///  * A recorded `detached at <sha>` binding (LEGACY / edge case: a row written
///    by an older daemon, or a worktree whose HEAD genuinely is detached,
///    internal/plan/worktree_ref.go) tags NO branch: the pane says, in words,
///    that the plan works detached at that commit. The session fallback is
///    deliberately skipped there — claiming the session's branch would name a
///    branch the plan is not on.
///
/// The only action is a confirm-gated `checkout` on a non-current row — the
/// real seam `SdkApiClient.checkoutBranch` (POST /projects/{id}/checkout).
/// No RPC is invented here; no checkout button exists without that seam.
class DrawerBranchesTabBody extends ConsumerWidget {
  const DrawerBranchesTabBody({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final plan = ref.watch(drawerActivePlanProvider);
    if (plan == null) {
      // The pane is plan-scoped: with no plan there is no project to name,
      // and the projects list is not a substitute (the plan picks the scope).
      return Text(
        'no active plan',
        key: const ValueKey('drawer-branches-no-plan'),
        style: _note(palette.textMuted),
      );
    }

    final projectId = (plan.projectID ?? '').trim();
    if (projectId.isEmpty) {
      return Text(
        'plan has no project; branches are project-scoped',
        key: const ValueKey('drawer-branches-no-project'),
        style: _note(palette.textMuted),
      );
    }

    final branches = ref.watch(projectBranchesProvider(projectId));
    // The plan's OWN recorded binding wins; the branch its source session
    // recorded is the fallback (an error there degrades to null — an
    // unreadable session is not a branch fact). A recorded DETACHED marker
    // means the plan is on no branch: no tag, no session fallback, and the
    // header says so in words. Null from all of those makes the header state
    // it shows the project's current branch.
    final recordedRaw = (plan.worktreeBranch ?? '').trim();
    final detachedRef = recordedRaw.startsWith(kDetachedWorktreeRefPrefix)
        ? recordedRaw
        : null;
    final recordedPlanBranch = detachedRef == null
        ? _cleanBranch(recordedRaw)
        : null;
    final sessionBranch = detachedRef != null
        ? null
        : ref
              .watch(sessionRecordedBranchProvider(plan.sourceSession ?? ''))
              .valueOrNull;
    final planBranch = recordedPlanBranch ?? sessionBranch;

    return Column(
      key: const ValueKey('drawer-branches-body'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _ScopeHeader(
          projectName: _projectName(ref, projectId),
          plan: plan,
          planBranch: planBranch,
          detachedAt: detachedRef == null
              ? null
              : recordedRaw.substring(kDetachedWorktreeRefPrefix.length).trim(),
          branches: branches.valueOrNull,
        ),
        const SizedBox(height: 10),
        if (branches.isLoading)
          // ignore: prefer_const_constructors
          LoadingNote('loading branches')
        else if (branches.hasError)
          Text(
            'branches unavailable: ${_oneLine('${branches.error}')}',
            key: const ValueKey('drawer-branches-error'),
            style: _note(palette.error),
          )
        else if ((branches.valueOrNull ?? const <BranchInfo>[]).isEmpty)
          Text(
            'no branches',
            key: const ValueKey('drawer-branches-empty'),
            style: _note(palette.textMuted),
          )
        else
          for (final branch in branches.valueOrNull!)
            _BranchRow(
              projectId: projectId,
              branch: branch,
              isPlanBranch: planBranch != null && branch.name == planBranch,
            ),
      ],
    );
  }

  /// The project's display name when the app-wide project context already
  /// names it (the drawer's own scope), else the real project id. No extra
  /// request: [scopedProjectProvider] is the picker's already-loaded value.
  static String _projectName(WidgetRef ref, String projectId) {
    final scoped = ref.watch(scopedProjectProvider);
    if (scoped != null && scoped.id == projectId && scoped.name.isNotEmpty) {
      return scoped.name;
    }
    return projectId;
  }

  static TextStyle _note(Color color) =>
      CyberpunkTypography.bodySmall.copyWith(color: color, fontSize: 11);

  /// A recorded branch, trimmed, or null when absent/blank. The wire omits
  /// the key when the plan has no binding, so null is the honest "none".
  static String? _cleanBranch(String? raw) {
    final value = (raw ?? '').trim();
    return value.isEmpty ? null : value;
  }

  /// One-line error: Dio's essays wrap the useful first line.
  static String _oneLine(String raw) {
    var s = raw.trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.startsWith('SdkApiException: ')) {
      s = s.substring('SdkApiException: '.length);
    }
    if (s.length > 140) s = '${s.substring(0, 137)}…';
    return s;
  }
}

/// `project <name/id>` / `plan <title>` plus the honest scope sentence.
class _ScopeHeader extends StatelessWidget {
  const _ScopeHeader({
    required this.projectName,
    required this.plan,
    required this.planBranch,
    required this.detachedAt,
    required this.branches,
  });

  final String projectName;
  final Plan plan;

  /// The plan's recorded branch, when the wire gave one.
  final String? planBranch;

  /// The commit sha from the plan's `detached at <sha>` binding, when the
  /// plan's worktree is a detached HEAD (no branch to mark).
  final String? detachedAt;

  /// The project's branches once loaded (null while in flight).
  final List<BranchInfo>? branches;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final label = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textMuted,
      fontSize: 10,
    );
    final value = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textPrimary,
      fontSize: 11,
    );

    return Column(
      key: const ValueKey('drawer-branches-scope'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _scopeRow('project', projectName, label, value),
        _scopeRow('plan', plan.title.toLowerCase(), label, value),
        const SizedBox(height: 4),
        Text(_scopeSentence(), style: label.copyWith(height: 1.35)),
      ],
    );
  }

  /// What the marks below mean, said in words.
  ///
  /// A detached binding is stated as a word ("detached at <sha>") and marks
  /// nothing: the plan is on no branch, so no branch row may claim it.
  /// Otherwise a branch is only claimed as the plan's when the plan (or its
  /// session) recorded one AND that name exists in the project's branch list;
  /// failing both, the pane admits it is showing the project's current branch.
  String _scopeSentence() {
    final detached = detachedAt;
    if (detached != null && detached.isNotEmpty) {
      return 'the plan works detached at $detached (no branch checked out)';
    }
    final wanted = planBranch;
    if (wanted == null) return "shows the project's current branch";
    final list = branches;
    if (list == null) return "shows the project's current branch";
    final present = list.any((b) => b.name == wanted);
    if (!present) {
      return "plan's branch $wanted is not in this project's branches; "
          "shows the project's current branch";
    }
    return "the plan's branch $wanted is marked THIS PLAN";
  }

  Widget _scopeRow(String key, String text, TextStyle label, TextStyle value) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 2),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(width: 52, child: Text(key, style: label)),
          Expanded(
            child: Text(
              text,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: value,
            ),
          ),
        ],
      ),
    );
  }
}

/// One branch: dot + name + a checkout affordance, then its word-tags.
class _BranchRow extends ConsumerWidget {
  const _BranchRow({
    required this.projectId,
    required this.branch,
    required this.isPlanBranch,
  });

  final String projectId;
  final BranchInfo branch;
  final bool isPlanBranch;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    // `is_head` is the daemon's detached-HEAD flag; the branch git reports as
    // current is `is_current`. Either one means "this is where the project is".
    final isCurrent = branch.isCurrent || branch.isHead;
    final accent = isCurrent ? palette.primary : palette.textMuted;

    return Container(
      key: branchRowKey(branch.name),
      padding: const EdgeInsets.only(bottom: 6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Container(
                width: 6,
                height: 6,
                decoration: BoxDecoration(
                  color: accent,
                  shape: BoxShape.circle,
                ),
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  branch.name,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: isCurrent ? palette.primary : palette.textPrimary,
                    fontSize: 11,
                    fontWeight: isCurrent ? FontWeight.w600 : FontWeight.w400,
                  ),
                ),
              ),
              if (!isCurrent)
                TextButton(
                  key: ValueKey('drawer-branch-checkout:${branch.name}'),
                  onPressed: () => _checkout(context, ref),
                  style: TextButton.styleFrom(
                    padding: const EdgeInsets.symmetric(horizontal: 6),
                    minimumSize: const Size(0, 28),
                    tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    visualDensity: VisualDensity.compact,
                  ),
                  child: Text(
                    'checkout',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                    ),
                  ),
                ),
            ],
          ),
          if (isCurrent || isPlanBranch || branch.isHead)
            Padding(
              padding: const EdgeInsets.only(left: 12, top: 2),
              child: Wrap(
                spacing: 4,
                runSpacing: 2,
                children: [
                  if (isCurrent) _tag('current', palette.primary),
                  if (branch.isHead && !branch.isCurrent)
                    _tag('detached', palette.warning),
                  if (isPlanBranch)
                    _tag(
                      'THIS PLAN',
                      palette.secondary,
                      key: branchPlanTagKey(branch.name),
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _tag(String text, Color color, {Key? key}) {
    return Container(
      key: key,
      padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 0.5),
      decoration: BoxDecoration(
        border: Border.all(color: color.withValues(alpha: 0.6)),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        text,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontSize: 10,
          letterSpacing: 0.4,
        ),
      ),
    );
  }

  /// Confirm-gated checkout through the ONE real seam
  /// (`SdkApiClient.checkoutBranch`), then re-read what moved.
  Future<void> _checkout(BuildContext context, WidgetRef ref) async {
    final dialogPalette = CyberpunkColors.active;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: Text(
          'checkout ${branch.name}?',
          style: CyberpunkTypography.headlineSmall.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        ),
        // Palette-repaint law: not const on purpose (colour-bearing style).
        // ignore: prefer_const_constructors
        content: Text(
          'the project working tree switches branches for every session '
          'bound to it.',
          style: CyberpunkTypography.bodyMedium,
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialogContext, false),
            child: Text(
              'cancel',
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: dialogPalette.textMuted,
              ),
            ),
          ),
          ElevatedButton(
            key: const ValueKey('drawer-branch-checkout-confirm'),
            onPressed: () => Navigator.pop(dialogContext, true),
            style: ElevatedButton.styleFrom(
              backgroundColor: CyberpunkColors.orangePrimary,
              foregroundColor: dialogPalette.background,
            ),
            child: const Text('checkout'),
          ),
        ],
      ),
    );
    if (confirmed != true || !context.mounted) return;

    final client = ref.read(sdkClientProvider);
    String? failure;
    try {
      await client.checkoutBranch(projectId, branch.name);
    } catch (e) {
      failure = DrawerBranchesTabBody._oneLine('$e');
    }
    if (!context.mounted) return;
    // The checkout (or its failure) changed what the daemon reports either
    // way; re-read the branch list and the surfaces that mirror the branch.
    ref.invalidate(projectBranchesProvider(projectId));
    ref.invalidate(projectStatusProvider(projectId));
    await ref.read(currentProjectProvider.notifier).refresh();
    if (!context.mounted) return;
    final messenger = ScaffoldMessenger.maybeOf(context);
    if (messenger == null) return;
    final palette = CyberpunkColors.active;
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          (failure == null
                  ? 'switched to branch ${branch.name}'
                  : 'checkout failed: $failure')
              .toLowerCase(),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: failure == null ? palette.textPrimary : palette.error,
          ),
        ),
        backgroundColor: palette.surface,
        duration: const Duration(seconds: 3),
      ),
    );
  }
}
