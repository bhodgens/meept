import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';

/// Modal form for hiring a new employee through `POST /api/v1/agents`
/// (agents.create -> Manager.Hire).
///
/// Fields mirror the approved mockup (final-d-agents-tabs.html): id, name,
/// description, role, prompt (constitution charter), optional model,
/// comma-separated tools allowed, and autonomy tier (tier_1_reactive
/// default). Server errors are surfaced inline; on success the roster is
/// reloaded and the dialog closes with `true`.
class NewEmployeeDialog extends ConsumerStatefulWidget {
  const NewEmployeeDialog({super.key});

  @override
  ConsumerState<NewEmployeeDialog> createState() => _NewEmployeeDialogState();
}

class _NewEmployeeDialogState extends ConsumerState<NewEmployeeDialog> {
  static const List<String> _tiers = [
    'tier_1_reactive',
    'tier_2_propose',
    'tier_3_autonomous',
  ];

  final _idController = TextEditingController();
  final _nameController = TextEditingController();
  final _descriptionController = TextEditingController();
  final _roleController = TextEditingController();
  final _promptController = TextEditingController();
  final _modelController = TextEditingController();
  final _toolsController = TextEditingController();

  String _tier = _tiers.first;
  bool _submitting = false;
  String? _error;

  @override
  void dispose() {
    _idController.dispose();
    _nameController.dispose();
    _descriptionController.dispose();
    _roleController.dispose();
    _promptController.dispose();
    _modelController.dispose();
    _toolsController.dispose();
    super.dispose();
  }

  List<String> _parseTools() {
    return _toolsController.text
        .split(',')
        .map((t) => t.trim())
        .where((t) => t.isNotEmpty)
        .toList(growable: false);
  }

  Map<String, dynamic> _buildBody() {
    final id = _idController.text.trim();
    final name = _nameController.text.trim();
    final description = _descriptionController.text.trim();
    final role = _roleController.text.trim();
    final prompt = _promptController.text.trim();
    final model = _modelController.text.trim();
    final tools = _parseTools();
    final purpose = description.isNotEmpty
        ? description
        : (role.isNotEmpty ? role : name);
    return <String, dynamic>{
      'id': id,
      'name': name,
      'description': description,
      'prompt': prompt,
      'model': model,
      'enabled': true,
      'tools': tools,
      'constitution': <String, dynamic>{
        'purpose': purpose,
        'role': role,
        'charter': prompt,
        'autonomy_tier': _tier,
        'escalates_to': <String>['user'],
        'constraints': <String, dynamic>{
          'tools_allowed': tools,
          'tools_forbidden': <String>[],
        },
        'amendment_policy': <String, dynamic>{'frozen_fields': <String>[]},
      },
    };
  }

  Future<void> _submit() async {
    if (_submitting) return;
    final id = _idController.text.trim();
    final name = _nameController.text.trim();
    if (id.isEmpty || name.isEmpty) {
      setState(() => _error = 'id and name are required');
      return;
    }
    setState(() {
      _submitting = true;
      _error = null;
    });
    try {
      await ref.read(sdkClientProvider).createEmployee(_buildBody());
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _submitting = false;
        _error = e is SdkApiException ? e.message : e.toString();
      });
      return;
    }
    if (!mounted) return;
    ref.read(agentProvider.notifier).loadAgents();
    Navigator.of(context).pop(true);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Dialog(
      backgroundColor: CyberpunkColors.blackTransparent(0.0),
      insetPadding: const EdgeInsets.all(24),
      child: ConstrainedBox(
        constraints: BoxConstraints(
          maxWidth: 620,
          maxHeight: MediaQuery.of(context).size.height * 0.88,
        ),
        child: Container(
          key: const ValueKey('new-employee-modal'),
          decoration: BoxDecoration(
            color: palette.surface,
            border: Border.all(color: palette.primary),
            borderRadius: BorderRadius.circular(8),
          ),
          padding: const EdgeInsets.all(16),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'new employee',
                style: TextStyle(
                  fontSize: 14,
                  fontWeight: FontWeight.w600,
                  color: palette.primary,
                ),
              ),
              const SizedBox(height: 10),
              Flexible(
                child: SingleChildScrollView(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      _rowOf([
                        _field(
                          'id',
                          _idController,
                          keyName: 'new-employee-id',
                          hint: 'lowercase, stable',
                        ),
                        _field(
                          'name',
                          _nameController,
                          keyName: 'new-employee-name',
                          hint: 'display name',
                        ),
                      ]),
                      _field(
                        'description',
                        _descriptionController,
                        keyName: 'new-employee-description',
                        hint: 'what this employee is for',
                      ),
                      _field(
                        'role',
                        _roleController,
                        keyName: 'new-employee-role',
                        hint: 'e.g. secretary · day brief, calls, triage',
                      ),
                      _field(
                        'prompt (constitution)',
                        _promptController,
                        keyName: 'new-employee-prompt',
                        hint: 'tone, boundaries, operating rules…',
                        multiline: true,
                      ),
                      _rowOf([
                        _field(
                          'model',
                          _modelController,
                          keyName: 'new-employee-model',
                          hint: 'default (inherit)',
                        ),
                        _tierField(palette),
                      ]),
                      _field(
                        'tools allowed',
                        _toolsController,
                        keyName: 'new-employee-tools',
                        hint: 'comma-separated; empty inherits default toolset',
                      ),
                    ],
                  ),
                ),
              ),
              if (_error != null) ...[
                const SizedBox(height: 8),
                Text(
                  _error!,
                  key: const ValueKey('new-employee-error'),
                  style: TextStyle(fontSize: 11, color: palette.error),
                ),
              ],
              const SizedBox(height: 12),
              Row(
                mainAxisAlignment: MainAxisAlignment.end,
                children: [
                  _DialogButton(
                    key: const ValueKey('new-employee-cancel'),
                    label: 'cancel',
                    onTap: _submitting
                        ? null
                        : () => Navigator.of(context).pop(false),
                    ghost: true,
                    palette: palette,
                  ),
                  const SizedBox(width: 8),
                  _DialogButton(
                    key: const ValueKey('new-employee-submit'),
                    label: _submitting ? 'creating…' : 'create employee',
                    onTap: _submitting ? null : _submit,
                    solid: true,
                    palette: palette,
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _rowOf(List<Widget> children) {
    final gap = <Widget>[];
    for (var i = 0; i < children.length; i++) {
      if (i > 0) gap.add(const SizedBox(width: 8));
      gap.add(Expanded(child: children[i]));
    }
    return Padding(
      padding: const EdgeInsets.only(bottom: 9),
      child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: gap),
    );
  }

  Widget _field(
    String label,
    TextEditingController controller, {
    required String keyName,
    String? hint,
    bool multiline = false,
  }) {
    final palette = CyberpunkColors.active;
    return Padding(
      padding: const EdgeInsets.only(bottom: 9),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(label, style: TextStyle(fontSize: 10, color: palette.textMuted)),
          const SizedBox(height: 3),
          TextField(
            key: ValueKey(keyName),
            controller: controller,
            enabled: !_submitting,
            minLines: multiline ? 3 : 1,
            maxLines: multiline ? 5 : 1,
            style: TextStyle(fontSize: 11, color: palette.textPrimary),
            cursorColor: palette.primary,
            decoration: InputDecoration(
              isDense: true,
              hintText: hint,
              hintStyle: TextStyle(fontSize: 11, color: palette.textMuted),
              filled: true,
              fillColor: palette.background,
              contentPadding: const EdgeInsets.symmetric(
                horizontal: 8,
                vertical: 8,
              ),
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(4),
                borderSide: BorderSide(color: palette.border),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(4),
                borderSide: BorderSide(color: palette.border),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(4),
                borderSide: BorderSide(color: palette.primary),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _tierField(AppPalette palette) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 9),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'autonomy tier',
            style: TextStyle(fontSize: 10, color: palette.textMuted),
          ),
          const SizedBox(height: 3),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 8),
            decoration: BoxDecoration(
              color: palette.background,
              border: Border.all(color: palette.border),
              borderRadius: BorderRadius.circular(4),
            ),
            child: DropdownButtonHideUnderline(
              child: DropdownButton<String>(
                key: const ValueKey('new-employee-tier'),
                value: _tier,
                isExpanded: true,
                isDense: true,
                dropdownColor: palette.surface,
                style: TextStyle(fontSize: 11, color: palette.textPrimary),
                items: [
                  for (final tier in _tiers)
                    DropdownMenuItem<String>(value: tier, child: Text(tier)),
                ],
                onChanged: _submitting
                    ? null
                    : (v) {
                        if (v == null) return;
                        setState(() => _tier = v);
                      },
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _DialogButton extends StatelessWidget {
  const _DialogButton({
    super.key,
    required this.label,
    required this.onTap,
    required this.palette,
    this.solid = false,
    this.ghost = false,
  });

  final String label;
  final VoidCallback? onTap;
  final AppPalette palette;
  final bool solid;
  final bool ghost;

  @override
  Widget build(BuildContext context) {
    final borderColor = solid
        ? palette.primary
        : (ghost ? palette.border : palette.primary);
    final fg = solid
        ? palette.background
        : (ghost ? palette.textMuted : palette.primary);
    return InkWell(
      onTap: onTap,
      borderRadius: BorderRadius.circular(4),
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
        decoration: BoxDecoration(
          color: solid ? palette.primary : null,
          border: Border.all(color: borderColor),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 11,
            fontWeight: solid ? FontWeight.w600 : FontWeight.w400,
            color: fg,
          ),
        ),
      ),
    );
  }
}
