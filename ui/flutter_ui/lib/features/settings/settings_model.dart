import 'package:material_ui/material_ui.dart';

/// How a settings row is edited or displayed (C1).
///
/// Every kind maps to one Material control inside `SettingsRow`: `toggle` is a
/// [Switch], `choice` is a dropdown, `number`/`text`/`secret` are text fields,
/// and `status`/`action`/`file` are informational unless the row carries its
/// own `trailingBuilder` or `rowBuilder`.
enum SettingKind { toggle, choice, number, text, secret, status, action, file }

/// One row inside a [SettingTopic] (C1).
///
/// [key] is the stable id, never rendered. For client-config rows it is the
/// dotted client key and the hub auto-binds through its value binder. Rows
/// whose key has no dot are display-only unless they carry [trailingBuilder]
/// or [rowBuilder], which own their own behaviour.
class SettingRowSpec {
  const SettingRowSpec({
    required this.key,
    required this.label,
    required this.help,
    this.hint,
    required this.kind,
    this.options = const <String>[],
    this.initial,
    this.trailingBuilder,
    this.rowBuilder,
    this.tuiOnly = false,
    this.bindingKey,
  });

  /// Stable id; never rendered. Dotted client keys auto-bind in the hub.
  final String key;

  /// Lowercase UI text for the row label.
  final String label;

  /// Plain-words tooltip text for the row.
  final String help;

  /// Optional one-line hint rendered under the label.
  final String? hint;

  /// Control kind the hub renders when no builder overrides it.
  final SettingKind kind;

  /// Choice options; every `choice` row uses a dropdown.
  final List<String> options;

  /// Default display value when the binder has no value for [key].
  final String? initial;

  /// Optional control override (for example a background picker dialog).
  final WidgetBuilder? trailingBuilder;

  /// Optional whole-row override (for example a config file card).
  final WidgetBuilder? rowBuilder;

  /// True for a shared client key this app has no consumer for: a terminal
  /// client preference. The hub renders the control disabled with a tui-only
  /// hint so a user cannot toggle a no-op, while the config key stays in the
  /// catalogue unchanged.
  final bool tuiOnly;

  /// Dotted client config key written by a row whose own [key] is a plain id
  /// (for example the background image path row writes
  /// `rendering.background_image_file`). Null for ordinary dotted rows.
  final String? bindingKey;
}

/// One topic card inside a [SettingsSection] (C1).
class SettingTopic {
  const SettingTopic({
    required this.title,
    required this.help,
    required this.rows,
  });

  /// Lowercase topic header rendered as the card title.
  final String title;

  /// Plain-words description shown next to the topic header.
  final String help;

  /// Rows rendered inside the card, top to bottom.
  final List<SettingRowSpec> rows;
}

/// One high-level section in the settings hub left list (C1).
class SettingsSection {
  const SettingsSection({
    required this.id,
    required this.icon,
    required this.label,
    required this.help,
    this.topics = const <SettingTopic>[],
    this.advanced = false,
    this.bodyBuilder,
  });

  /// Stable section id; never rendered.
  final String id;

  /// Rail/list icon for the section.
  final IconData icon;

  /// Lowercase section label shown in the left list and pane header.
  final String label;

  /// Plain-words description of what the section holds.
  final String help;

  /// Topic cards rendered in the right pane.
  final List<SettingTopic> topics;

  /// Whether the section is marked advanced (for example raw config files).
  final bool advanced;

  /// Optional whole-pane override; when set it renders instead of the topic
  /// cards (escape hatch for the orchestrator save bar and config file cards).
  final WidgetBuilder? bodyBuilder;
}
