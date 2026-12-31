import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/api_models.dart' show BranchInfo;
import 'providers.dart';

/// The git branches of ONE project — the context drawer's branches tab.
///
/// Wire (verified, not assumed): `GET /api/v1/projects/{id}/branches` ->
/// `{branches: [{name, is_current, is_head}]}` via `SdkApiClient.listBranches`
/// (`internal/project/manager_branches.go` BranchInfo). The drawer's branches
/// tab is the only branch surface since the duplicate `/tools/branches` panel
/// retired (2026-12-30), so this provider speaks for the whole client.
///
/// autoDispose on purpose: the drawer tab is the only consumer, closing the
/// tab drops the cache, and the next open re-reads `is_current` (a checkout
/// performed anywhere else moves that flag).
///
/// Errors propagate (the tab renders its own bounded error line): the
/// daemon refuses the listing for a non-git project, which is a real answer
/// the pane must show rather than an empty list.
final projectBranchesProvider = FutureProvider.autoDispose
    .family<List<BranchInfo>, String>((ref, projectId) async {
      final client = ref.watch(sdkClientProvider);
      final raw = await client.listBranches(projectId);
      return raw.map(BranchInfo.fromJson).toList(growable: false);
    });

/// The branch a session recorded in `detection_context.git_branch`.
///
/// A plan's primary branch binding now lives ON the plan
/// (`Plan.worktreeBranch`, recorded when its first phase worktree was
/// provisioned); the drawer prefers that. This provider is the FALLBACK for
/// plans written before the field existed (or plans that never provisioned a
/// worktree): the session that authored the plan records the git identity of
/// its working directory (`internal/session/session.go`
/// DetectionContext.GitRepoRoot/GitBranch — stamped at create and rewritten by
/// the project-git backfill), and that recorded branch is real data that names
/// the branch the work ran on.
///
/// The Dart [Session] model does not parse the field (its DetectionContext is
/// cwd / detected_project_id / cli_args only), so this reads the raw session
/// JSON (`GET /api/v1/sessions/{id}`) rather than inventing a second copy of
/// the model. Empty session id or a legacy row without the key answers null —
/// the caller then says it is showing the project's current branch instead of
/// guessing.
final sessionRecordedBranchProvider = FutureProvider.autoDispose
    .family<String?, String>((ref, sessionId) async {
      final id = sessionId.trim();
      if (id.isEmpty) return null;
      final client = ref.watch(sdkClientProvider);
      final raw = await client.getSession(id);
      final detection = raw['detection_context'];
      if (detection is! Map) return null;
      final branch = detection['git_branch'];
      if (branch is! String) return null;
      final trimmed = branch.trim();
      return trimmed.isEmpty ? null : trimmed;
    });
