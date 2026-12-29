import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/api_models.dart' show Task;

/// Cross-surface task-selection seam.
///
/// Chat message bubbles, the activity list and the search panel all point at
/// a task and then navigate to the Tasks section; they write the task here
/// and the rail Tasks section ([TasksSection]) adopts it as its selection.
///
/// This provider carries SELECTION ONLY — it is never the tasks data path
/// (that stays `taskProvider`/`planProvider`), so the retired legacy
/// `tasks_tab.dart` pane's provider contract survives the pane's deletion
/// without dragging a second mounted tasks surface along with it.
final activeTaskProvider = StateProvider<Task?>((ref) => null);
