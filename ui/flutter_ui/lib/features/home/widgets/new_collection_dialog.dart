// `+` new-collection dialog (plan 20261228-collections, leaf
// 02-flutter-sessions-collections; master C5).
//
// Name + description + searchable multi-select picker over sessions with an
// `<N> selected` footer. Submit POSTs /api/v1/session-collections via
// SessionNotifier.createCollection, closes on success, and the created row
// appears in the collections lane. NO automations tab (deferred, R9).
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart';
import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';

/// Open the new-collection dialog.
Future<void> showNewCollectionDialog(BuildContext context) {
  return showDialog<void>(
    context: context,
    barrierDismissible: true,
    builder: (_) => const NewCollectionDialog(),
  );
}

class NewCollectionDialog extends ConsumerStatefulWidget {
  const NewCollectionDialog({super.key});

  @override
  ConsumerState<NewCollectionDialog> createState() =>
      _NewCollectionDialogState();
}

class _NewCollectionDialogState extends ConsumerState<NewCollectionDialog> {
  final TextEditingController _nameController = TextEditingController();
  final TextEditingController _descriptionController = TextEditingController();
  final TextEditingController _searchController = TextEditingController();
  final List<String> _selectedOrder = <String>[];
  bool _submitting = false;
  String? _error;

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

  void _toggle(String sessionId) {
    setState(() {
      if (_selectedOrder.contains(sessionId)) {
        _selectedOrder.remove(sessionId);
      } else {
        _selectedOrder.add(sessionId);
      }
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
    final created = await ref
        .read(sessionProvider.notifier)
        .createCollection(
          name: name,
          description: _descriptionController.text.trim(),
          sessionIds: List<String>.of(_selectedOrder),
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

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    final sessions = ref.watch(sessionProvider).sessions;
    final filtered = _filteredSessions(sessions);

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
                'new collection',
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
              TextField(
                key: const ValueKey('collection-picker-search'),
                controller: _searchController,
                onChanged: (_) => setState(() {}),
                style: TextStyle(fontSize: 12, color: palette.textPrimary),
                decoration: const InputDecoration(
                  isDense: true,
                  labelText: 'search sessions',
                  border: OutlineInputBorder(),
                ),
              ),
              const SizedBox(height: 8),
              Expanded(
                child: filtered.isEmpty
                    ? Padding(
                        padding: const EdgeInsets.all(8),
                        child: Text(
                          'no sessions match',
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
                          for (final session in filtered)
                            _PickerRow(
                              key: ValueKey(
                                'collection-picker-session-${session.id}',
                              ),
                              palette: palette,
                              title: session.title.toLowerCase(),
                              selected: _selectedOrder.contains(session.id),
                              onTap: () => _toggle(session.id),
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
                      '${_selectedOrder.length} selected',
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
                    child: const Text('create'),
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
