import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:timeago/timeago.dart' as timeago;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../providers/providers.dart';
import '../../models/api_models.dart';

/// Tasks list widget - displays all tasks for the active session
class TasksList extends ConsumerStatefulWidget {
  final ValueChanged<Task>? onTaskSelected;

  const TasksList({super.key, this.onTaskSelected});

  @override
  ConsumerState<TasksList> createState() => _TasksListState();
}

class _TasksListState extends ConsumerState<TasksList> {
  final _textController = TextEditingController();
  // -1 until the user moves the cursor or selects a task: the first row must
  // not look selected while the detail pane still says 'select a task'.
  int _selectedIndex = -1;
  final _listFocusNode = FocusNode();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      ref.read(taskProvider.notifier).loadTasks();
      // Request focus for keyboard navigation when the list is first shown
      _listFocusNode.requestFocus();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Re-request focus when dependencies change (e.g., when tab becomes active)
    if (!_listFocusNode.hasFocus) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && !_listFocusNode.hasFocus) {
          _listFocusNode.requestFocus();
        }
      });
    }
  }

  @override
  void dispose() {
    _textController.dispose();
    _listFocusNode.dispose();
    super.dispose();
  }

  /// Handle keyboard navigation for the tasks list.
  ///
  /// j/k (and the arrow keys) move the cursor; every move also selects the
  /// task so the detail pane follows, matching the footer hint
  /// ("j/k navigate · enter select"). Enter selects the current row.
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent || !node.hasFocus) {
      return KeyEventResult.ignored;
    }
    final taskState = ref.read(taskProvider);
    final tasks = taskState.tasks;
    final maxIndex = tasks.length - 1;
    if (maxIndex < 0) return KeyEventResult.ignored;

    final key = event.logicalKey;
    final down =
        key == LogicalKeyboardKey.arrowDown || key == LogicalKeyboardKey.keyJ;
    final up =
        key == LogicalKeyboardKey.arrowUp || key == LogicalKeyboardKey.keyK;
    final select =
        key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter;

    if (down || up) {
      final current = _selectedIndex < 0
          ? (down ? -1 : tasks.length)
          : _selectedIndex.clamp(0, maxIndex);
      final next = (current + (down ? 1 : -1)).clamp(0, maxIndex);
      setState(() {
        _selectedIndex = next;
      });
      widget.onTaskSelected?.call(tasks[next]);
      return KeyEventResult.handled;
    }
    if (select) {
      final idx = _selectedIndex.clamp(0, maxIndex);
      setState(() {
        _selectedIndex = idx;
      });
      widget.onTaskSelected?.call(tasks[idx]);
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    final taskState = ref.watch(taskProvider);

    return Container(
      width: 280,
      decoration: BoxDecoration(
        border: Border(
          right: BorderSide(
            color: CyberpunkColors.orangeDark.withValues(alpha: 0.3),
            width: 1,
          ),
        ),
      ),
      child: Column(
        children: [
          Padding(
            padding: const EdgeInsets.all(16),
            child: Row(
              children: [
                Text(
                  'tasks',
                  style: CyberpunkTypography.headlineMedium.copyWith(
                    color: CyberpunkColors.orangePrimary,
                  ),
                ),
                const Spacer(),
                IconButton(
                  tooltip: 'create task',
                  icon: const Icon(Icons.add, size: 18),
                  color: CyberpunkColors.orangePrimary,
                  onPressed: _showCreateTaskDialog,
                ),
              ],
            ),
          ),
          if (taskState.isLoading)
            const Expanded(child: Center(child: CircularProgressIndicator()))
          else if (taskState.error != null)
            Expanded(
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  SizedBox(
                    width: double.infinity,
                    child: _TaskErrorBanner(message: taskState.error!),
                  ),
                  const SizedBox(height: 12),
                  FilledButton.tonal(
                    onPressed: () =>
                        ref.read(taskProvider.notifier).loadTasks(),
                    child: const Text(
                      'retry',
                      style: CyberpunkTypography.bodySmall,
                    ),
                  ),
                ],
              ),
            )
          else if (taskState.tasks.isEmpty)
            const Expanded(child: Center(child: Text('no tasks')))
          else
            Expanded(
              child: Focus(
                focusNode: _listFocusNode,
                onKeyEvent: _handleKey,
                child: ListView.builder(
                  itemCount: taskState.tasks.length,
                  itemBuilder: (context, index) {
                    final task = taskState.tasks[index];
                    final isKeyboardSelected = _selectedIndex == index;
                    return _buildTaskTile(task, isKeyboardSelected);
                  },
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildTaskTile(Task task, bool isKeyboardSelected) {
    final statusColor = _getStatusColor(task.status);
    return InkWell(
      onTap: () {
        widget.onTaskSelected?.call(task);
      },
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
        decoration: BoxDecoration(
          color: isKeyboardSelected
              ? CyberpunkColors.orangeDark.withValues(alpha: 0.3)
              : null,
          border: Border(
            left: BorderSide(
              color: isKeyboardSelected
                  ? CyberpunkColors.orangeDark
                  : statusColor,
              width: isKeyboardSelected ? 3 : 2,
            ),
          ),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              task.title.toLowerCase(),
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.greenSuccess,
              ),
            ),
            const SizedBox(height: 4),
            Row(
              children: [
                Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 6,
                    vertical: 2,
                  ),
                  decoration: BoxDecoration(
                    color: statusColor.withValues(alpha: 0.2),
                    borderRadius: BorderRadius.circular(3),
                  ),
                  child: Text(
                    task.status.toLowerCase(),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: statusColor,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                ),
                const Spacer(),
                Flexible(
                  child: Text(
                    timeago.format(task.createdAt),
                    style: CyberpunkTypography.bodySmall,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    textAlign: TextAlign.right,
                  ),
                ),
              ],
            ),
          ],
        ),
      ),
    );
  }

  Color _getStatusColor(String status) {
    switch (status.toLowerCase()) {
      case 'pending':
        return CyberpunkColors.orangePrimary;
      case 'running':
        return CyberpunkColors.blueInfo;
      case 'completed':
        return CyberpunkColors.greenSuccess;
      case 'failed':
        return CyberpunkColors.redAlert;
      default:
        return CyberpunkColors.midGray;
    }
  }

  Future<void> _showCreateTaskDialog() async {
    _textController.clear();
    await showDialog(
      context: context,
      builder: (context) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: const Text(
          'create task',
          style: CyberpunkTypography.headlineMedium,
        ),
        content: TextField(
          controller: _textController,
          style: CyberpunkTypography.bodyMedium,
          decoration: const InputDecoration(
            hintText: 'enter task title...',
            hintStyle: CyberpunkTypography.bodySmall,
          ),
          maxLines: 3,
          autofocus: true,
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('cancel', style: CyberpunkTypography.bodyMedium),
          ),
          FilledButton(
            onPressed: () {
              final title = _textController.text.trim();
              if (title.isNotEmpty) {
                ref.read(taskProvider.notifier).createTask(title: title);
                Navigator.pop(context);
              }
            },
            child: const Text('create', style: CyberpunkTypography.bodyMedium),
          ),
        ],
      ),
    );
  }
}

/// Inline error banner for task list errors
class _TaskErrorBanner extends StatelessWidget {
  final String message;

  const _TaskErrorBanner({required this.message});

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      color: CyberpunkColors.redAlert.withValues(alpha: 0.2),
      child: Row(
        children: [
          Icon(Icons.error_outline, color: CyberpunkColors.redAlert, size: 20),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              'error: $message',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.redAlert,
              ),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }
}
