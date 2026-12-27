import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../models/api_models.dart';
import '../../services/sdk_client.dart';
import '../../providers/providers.dart';
import '../../widgets/tool_panel_shell.dart';

/// BranchesPanel displays git branches for the current project.
///
/// Allows switching branches and viewing branch status.
class BranchesPanel extends ConsumerStatefulWidget {
  const BranchesPanel({super.key});

  @override
  ConsumerState<BranchesPanel> createState() => _BranchesPanelState();
}

class _BranchesPanelState extends ConsumerState<BranchesPanel> {
  List<BranchInfo> _branches = [];
  String? _currentBranch;
  bool _isLoading = true;
  String? _error;
  String? _projectId;

  late final SdkApiClient _sdkClient;

  @override
  void initState() {
    super.initState();
    _sdkClient = ref.read(sdkClientProvider);
    _loadBranches();
  }

  Future<void> _loadBranches() async {
    setState(() {
      _isLoading = true;
      _error = null;
    });

    try {
      // Resolve the active project from the provider rather than hardcoding
      // 'default'. The daemon assigns UUIDs to auto-registered projects, so
      // the literal 'default' only works for one manually-registered project.
      // Await the future: reading `.valueOrNull` synchronously on first mount
      // sees null while the projects fetch is still in flight, which used to
      // flash "no active project registered" on every open.
      var project = await ref.read(resolveActiveProjectProvider.future);
      if (project == null) {
        // Distinguish "daemon unreachable" (explicit error) from "no project
        // registered" (a clear actionable message).
        final rawProjects = await _sdkClient.listProjects();
        final active = rawProjects
            .where((p) => (p['status'] as String? ?? '') == 'active')
            .toList(growable: false);
        if (active.isEmpty) {
          if (mounted) {
            setState(() {
              _isLoading = false;
              _error =
                  'no active project registered. add a project with '
                  '`meept projects add <path>` first.';
            });
          }
          return;
        }
        project = Project.fromJson(active.first);
      }
      _projectId = project.id;
      final branchesRaw = await _sdkClient.listBranches(project.id);
      final branches = branchesRaw.map(BranchInfo.fromJson).toList();
      final current = branches.where((b) => b.isCurrent).firstOrNull;

      if (mounted) {
        setState(() {
          _isLoading = false;
          _branches = branches;
          _currentBranch = current?.name;
        });
      }
    } on SdkApiException catch (e) {
      if (mounted) {
        setState(() {
          _isLoading = false;
          _error = e.message;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _isLoading = false;
          _error = e.toString();
        });
      }
    }
  }

  Future<void> _checkoutBranch(String branchName) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (context) => _buildCheckoutDialog(branchName),
    );

    if (confirmed == true && mounted) {
      try {
        final projectId =
            _projectId ??
            ref.read(resolveActiveProjectProvider).valueOrNull?.id;
        if (projectId == null) {
          if (mounted) {
            ScaffoldMessenger.of(context).showSnackBar(
              SnackBar(
                content: const Text('no active project'),
                backgroundColor: CyberpunkColors.orangeDark,
              ),
            );
          }
          return;
        }
        await _sdkClient.checkoutBranch(projectId, branchName);
        // Refresh branch list so is_current flags are accurate
        await _loadBranches();
        // The branch moved: refresh the project-status surfaces (status bar
        // project segment, chat header branch chip) so they show the new
        // branch instead of a cached one.
        ref.invalidate(projectStatusProvider(projectId));
        await ref.read(currentProjectProvider.notifier).refresh();
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: Text('switched to branch $branchName'),
              backgroundColor: CyberpunkColors.orangePrimary,
            ),
          );
        }
      } on SdkApiException catch (e) {
        if (mounted) {
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(
              content: Text(e.message),
              backgroundColor: CyberpunkColors.orangeDark,
            ),
          );
        }
      }
    }
  }

  Widget _buildCheckoutDialog(String branchName) {
    return AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'checkout branch',
        style: CyberpunkTypography.headlineSmall.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: Text(
        'switch to branch $branchName?',
        style: CyberpunkTypography.bodyMedium,
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context, false),
          child: Text(
            'cancel',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangeDark,
            ),
          ),
        ),
        ElevatedButton(
          onPressed: () => Navigator.pop(context, true),
          style: ElevatedButton.styleFrom(
            backgroundColor: CyberpunkColors.orangePrimary,
            foregroundColor: CyberpunkColors.darkGray,
          ),
          child: const Text('checkout'),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    return Material(
      color: CyberpunkColors.darkGray,
      child: ToolPanelShell(
        title: 'branches',
        icon: Icons.call_split,
        actions: [
          if (_currentBranch != null)
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
              decoration: BoxDecoration(
                border: Border.all(
                  color: CyberpunkColors.orangePrimary,
                  width: 1,
                ),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Text(
                _currentBranch!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.orangeBright,
                ),
              ),
            ),
        ],
        child: _isLoading
            ? Center(
                child: CircularProgressIndicator(
                  color: CyberpunkColors.orangePrimary,
                ),
              )
            : _error != null
            ? _buildError()
            : _buildBranchList(),
      ),
    );
  }

  Widget _buildError() {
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
          ),
          const SizedBox(height: 16),
          ElevatedButton.icon(
            onPressed: _loadBranches,
            icon: const Icon(Icons.refresh),
            label: const Text('retry'),
            style: ElevatedButton.styleFrom(
              backgroundColor: CyberpunkColors.orangePrimary,
              foregroundColor: CyberpunkColors.darkGray,
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildBranchList() {
    if (_branches.isEmpty) {
      return Center(
        child: Column(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Icon(
              Icons.call_split_outlined,
              size: 48,
              color: CyberpunkColors.orangeDark,
            ),
            const SizedBox(height: 16),
            Text(
              'no branches found',
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.orangeDark,
              ),
            ),
          ],
        ),
      );
    }

    return ListView.builder(
      itemCount: _branches.length,
      itemBuilder: (context, index) {
        final branch = _branches[index];
        final isCurrent = branch.isCurrent || branch.isHead;

        return ListTile(
          leading: Icon(
            isCurrent ? Icons.check_circle : Icons.circle_outlined,
            color: isCurrent
                ? CyberpunkColors.orangeBright
                : CyberpunkColors.orangeDark,
            size: 20,
          ),
          title: Text(
            branch.name,
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: isCurrent
                  ? CyberpunkColors.orangeBright
                  : CyberpunkColors.lightGray,
            ),
          ),
          trailing: branch.isHead
              ? Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 2,
                  ),
                  decoration: BoxDecoration(
                    border: Border.all(
                      color: CyberpunkColors.orangeDark,
                      width: 1,
                    ),
                    borderRadius: BorderRadius.circular(4),
                  ),
                  child: Text(
                    'detached',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.orangeDark,
                    ),
                  ),
                )
              : null,
          onTap: isCurrent ? null : () => _checkoutBranch(branch.name),
        );
      },
    );
  }
}
