// `+` new-collection dialog (plan 20261228-collections, leaf
// 02-flutter-sessions-collections; master C5; gh-541 automations membership).
//
// Name + description + searchable multi-select picker with a
// `sessions | automations` source tab. The sessions tab lists sessions; the
// automations tab lists scheduler jobs from automationProvider (name/id
// search). The `<N> selected` footer counts both selections. Submit POSTs
// /api/v1/session-collections via SessionNotifier.createCollection with
// {name, description, session_ids, automation_ids}, closes on success, and
// the created row appears in the collections lane.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart';
import '../../../models/collection.dart';
import '../../../providers/automation_provider.dart';
import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';

/// Open the new-collection dialog (create mode).
///
/// Pass [collection] to open the SAME dialog in EDIT mode (`modify
/// collection`): fields and picker selections are prefilled from it and
/// submit PATCHes the changed name/description plus the membership diff.
Future<void> showNewCollectionDialog(
  BuildContext context, {
  Collection? collection,
}) {
  return showDialog<void>(
    context: context,
    barrierDismissible: true,
    builder: (_) => NewCollectionDialog(collection: collection),
  );
}

enum _PickerSource { sessions, automations }

class NewCollectionDialog extends ConsumerStatefulWidget {
  const NewCollectionDialog({super.key, this.collection});

  /// Non-null = edit mode (`modify collection`), prefilled from this row.
  final Collection? collection;

  @override
  ConsumerState<NewCollectionDialog> createState() =>
      _NewCollectionDialogState();
}

class _NewCollectionDialogState extends ConsumerState<NewCollectionDialog> {
  final TextEditingController _nameController = TextEditingController();
  final TextEditingController _descriptionController = TextEditingController();
  final TextEditingController _searchController = TextEditingController();
  final List<String> _selectedSessionOrder = <String>[];
  final List<String> _selectedAutomationOrder = <String>[];
  _PickerSource _source = _PickerSource.sessions;
  bool _submitting = false;
  String? _error;

  bool get _isEdit => widget.collection != null;

  @override
  void initState() {
    super.initState();
    final existing = widget.collection;
    if (existing != null) {
      _nameController.text = existing.name;
      _descriptionController.text = existing.description;
      _selectedSessionOrder.addAll(existing.memberIds);
      _selectedAutomationOrder.addAll(existing.automationIds);
      _source = _PickerSource.sessions;
    }
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(automationProvider.notifier).refresh();
    });
  }

  @override
  void dispose() {
    _nameController.dispose();
    _descriptionController.dispose();
    _searchController.dispose();
    super.dispose();
  }

  List<Session> _filteredSessions(List<Session> sessions) {
    final q = _searchController.text.trim().toLowerCase();
    if (q.isEmpty) return sessions;
    return sessions
        .where(
          (s) =>
              s.title.toLowerCase().contains(q) ||
              s.id.toLowerCase().contains(q),
        )
        .toList(growable: false);
  }

  List<AutomationJobView> _filteredAutomations(List<AutomationJobView> jobs) {
    final q = _searchController.text.trim().toLowerCase();
    if (q.isEmpty) return jobs;
    return jobs
        .where(
          (j) =>
              j.name.toLowerCase().contains(q) ||
              j.id.toLowerCase().contains(q),
        )
        .toList(growable: false);
  }

  void _toggleSession(String sessionId) {
    setState(() {
      if (_selectedSessionOrder.contains(sessionId)) {
        _selectedSessionOrder.remove(sessionId);
      } else {
        _selectedSessionOrder.add(sessionId);
      }
    });
  }

  void _toggleAutomation(String automationId) {
    setState(() {
      if (_selectedAutomationOrder.contains(automationId)) {
        _selectedAutomationOrder.remove(automationId);
      } else {
        _selectedAutomationOrder.add(automationId);
      }
    });
  }

  void _setSource(_PickerSource source) {
    if (_source == source) return;
    setState(() {
      _source = source;
      _searchController.clear();
    });
  }

  Future<void> _submit() async {
    if (_submitting) return;
    final name = _nameController.text.trim();
    if (name.isEmpty) {
      setState(() => _error = 'name is required');
      return;
    }
    setState(() {
      _submitting = true;
      _error = null;
    });
    final existing = widget.collection;
    if (existing != null) {
      await _submitEdit(existing, name);
      return;
    }
    final created = await ref
        .read(sessionProvider.notifier)
        .createCollection(
          name: name,
          description: _descriptionController.text.trim(),
          sessionIds: List<String>.of(_selectedSessionOrder),
          automationIds: List<String>.of(_selectedAutomationOrder),
        );
    if (!mounted) return;
    if (created != null) {
      Navigator.of(context).pop();
      return;
    }
    setState(() {
      _submitting = false;
      _error = ref.read(sessionProvider).error ?? 'create failed';
    });
  }

  /// Edit-mode save: PATCH the changed name/description, then reconcile the
  /// session and automation memberships (diff only: add new members, remove
  /// dropped ones), one await at a time. Errors surface lowercase in the
  /// dialog like the create path.
  Future<void> _submitEdit(Collection existing, String name) async {
    final notifier = ref.read(sessionProvider.notifier);
    final description = _descriptionController.text.trim();
    String? stepError() {
      final err = ref.read(sessionProvider).error;
      if (err == null || err.trim().isEmpty) return null;
      return err.trim().toLowerCase();
    }

    String? failure;
    if (name != existing.name || description != existing.description) {
      await notifier.updateCollection(
        existing.id,
        name: name,
        description: description,
      );
      failure = stepError();
    }
    final newSessions = List<String>.of(_selectedSessionOrder);
    final oldSessions = existing.memberIds;
    if (failure == null) {
      for (final sid in newSessions) {
        if (oldSessions.contains(sid)) continue;
        await notifier.addCollectionMember(existing.id, sid);
        failure = stepError();
        if (failure != null) break;
      }
    }
    if (failure == null) {
      for (final sid in oldSessions) {
        if (newSessions.contains(sid)) continue;
        await notifier.removeCollectionMember(existing.id, sid);
        failure = stepError();
        if (failure != null) break;
      }
    }
    final newAutomations = List<String>.of(_selectedAutomationOrder);
    final oldAutomations = existing.automationIds;
    if (failure == null) {
      for (final aid in newAutomations) {
        if (oldAutomations.contains(aid)) continue;
        await notifier.addCollectionAutomation(existing.id, aid);
        failure = stepError();
        if (failure != null) break;
      }
    }
    if (failure == null) {
      for (final aid in oldAutomations) {
        if (newAutomations.contains(aid)) continue;
        await notifier.removeCollectionAutomation(existing.id, aid);
        failure = stepError();
        if (failure != null) break;
      }
    }
    if (!mounted) return;
    if (failure == null) {
      Navigator.of(context).pop();
      return;
    }
    setState(() {
      _submitting = false;
      _error = failure;
    });
  }

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    final sessions = ref.watch(sessionProvider).sessions;
    final automationJobs = ref.watch(automationProvider).jobs;
    final filteredSessions = _filteredSessions(sessions);
    final filteredAutomations = _filteredAutomations(automationJobs);
    final selectedCount =
        _selectedSessionOrder.length + _selectedAutomationOrder.length;
    final onAutomations = _source == _PickerSource.automations;
    final emptyList = onAutomations
        ? filteredAutomations.isEmpty
        : filteredSessions.isEmpty;

    return Dialog(
      key: const ValueKey('new-collection-dialog'),
      backgroundColor: palette.surface,
      child: SizedBox(
        width: 460,
        height: 540,
        child: Padding(
          padding: const EdgeInsets.all(14),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                _isEdit ? 'modify collection' : 'new collection',
                style: TextStyle(
                  fontSize: 13,
                  fontWeight: FontWeight.w600,
                  color: palette.textPrimary,
                ),
              ),
              const SizedBox(height: 10),
              TextField(
                key: const ValueKey('collection-name-field'),
                controller: _nameController,
                style: TextStyle(fontSize: 12, color: palette.textPrimary),
                decoration: const InputDecoration(
                  isDense: true,
                  labelText: 'name',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 8),
              TextField(
                key: const ValueKey('collection-description-field'),
                controller: _descriptionController,
                style: TextStyle(fontSize: 12, color: palette.textPrimary),
                decoration: const InputDecoration(
                  isDense: true,
                  labelText: 'description',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 10),
              Row(
                children: [
                  _SourceTab(
                    key: const ValueKey('collection-picker-tab-sessions'),
                    palette: palette,
                    label: 'sessions',
                    active: !onAutomations,
                    onTap: () => _setSource(_PickerSource.sessions),
                  ),
                  const SizedBox(width: 6),
                  _SourceTab(
                    key: const ValueKey('collection-picker-tab-automations'),
                    palette: palette,
                    label: 'automations',
                    active: onAutomations,
                    onTap: () => _setSource(_PickerSource.automations),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              TextField(
                key: const ValueKey('collection-picker-search'),
                controller: _searchController,
                onChanged: (_) => setState(() {}),
                style: TextStyle(fontSize: 12, color: palette.textPrimary),
                decoration: InputDecoration(
                  isDense: true,
                  labelText: onAutomations
                      ? 'search automations'
                      : 'search sessions',
                  border: const OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 8),
              Expanded(
                child: emptyList
                    ? Padding(
                        padding: const EdgeInsets.all(8),
                        child: Text(
                          onAutomations
                              ? 'no automations match'
                              : 'no sessions match',
                          style: TextStyle(
                            fontSize: 11,
                            color: palette.textMuted,
                          ),
                        ),
                      )
                    : ListView(
                        primary: false,
                        padding: EdgeInsets.zero,
                        children: [
                          if (onAutomations)
                            for (final job in filteredAutomations)
                              _PickerRow(
                                key: ValueKey(
                                  'collection-picker-automation-${job.id}',
                                ),
                                palette: palette,
                                title: job.name.isEmpty
                                    ? job.id.toLowerCase()
                                    : job.name.toLowerCase(),
                                selected: _selectedAutomationOrder.contains(
                                  job.id,
                                ),
                                onTap: () => _toggleAutomation(job.id),
                              )
                          else
                            for (final session in filteredSessions)
                              _PickerRow(
                                key: ValueKey(
                                  'collection-picker-session-${session.id}',
                                ),
                                palette: palette,
                                title: session.title.toLowerCase(),
                                selected: _selectedSessionOrder.contains(
                                  session.id,
                                ),
                                onTap: () => _toggleSession(session.id),
                              ),
                        ],
                      ),
              ),
              if (_error != null) ...[
                const SizedBox(height: 4),
                Text(
                  _error!.toLowerCase(),
                  style: TextStyle(fontSize: 11, color: palette.error),
                ),
              ],
              const SizedBox(height: 8),
              Row(
                children: [
                  Container(
                    key: const ValueKey('collection-picker-count'),
                    child: Text(
                      '$selectedCount selected',
                      style: TextStyle(fontSize: 11, color: palette.textMuted),
                    ),
                  ),
                  const Spacer(),
                  TextButton(
                    onPressed: _submitting
                        ? null
                        : () => Navigator.of(context).pop(),
                    child: const Text('cancel'),
                  ),
                  const SizedBox(width: 4),
                  FilledButton(
                    key: const ValueKey('collection-create-submit'),
                    onPressed: _submitting ? null : () => unawaited(_submit()),
                    child: Text(_isEdit ? 'save' : 'create'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _SourceTab extends StatelessWidget {
  const _SourceTab({
    super.key,
    required this.palette,
    required this.label,
    required this.active,
    required this.onTap,
  });

  final AppPalette palette;
  final String label;
  final bool active;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(
          color: active ? palette.surfaceAlt : null,
          border: Border.all(
            color: active ? palette.primary : palette.border,
            width: 1,
          ),
          borderRadius: BorderRadius.circular(3),
        ),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 11,
            fontWeight: active ? FontWeight.w600 : FontWeight.w400,
            color: active ? palette.primary : palette.textMuted,
          ),
        ),
      ),
    );
  }
}

class _PickerRow extends StatelessWidget {
  const _PickerRow({
    super.key,
    required this.palette,
    required this.title,
    required this.selected,
    required this.onTap,
  });

  final AppPalette palette;
  final String title;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 6),
        decoration: BoxDecoration(
          color: selected ? palette.surfaceAlt : null,
          border: Border(bottom: BorderSide(color: palette.border, width: 1)),
        ),
        child: Row(
          children: [
            Container(
              width: 12,
              height: 12,
              decoration: BoxDecoration(
                color: selected ? palette.primary : null,
                border: Border.all(
                  color: selected ? palette.primary : palette.border,
                ),
                borderRadius: BorderRadius.circular(2),
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                title,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 11.5,
                  color: selected ? palette.primary : palette.textPrimary,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
