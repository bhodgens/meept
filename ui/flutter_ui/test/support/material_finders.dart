// Tooltip finder for tests after the material_ui migration (#590).
//
// flutter_test's `find.byTooltip` type-checks against the LEGACY
// `package:flutter/material.dart` Tooltip class, so in a migrated app
// (widgets built from `package:material_ui/material_ui.dart`) it matches
// nothing (flutter/flutter#191063). material_ui ships the equivalent
// finder privately in its own test/finders.dart; this is that finder,
// pointed at the material_ui Tooltip type.

import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

/// Finds [RawTooltip] or [Tooltip] widgets with the given `message`.
///
/// Drop-in replacement for `find.byTooltip` in material_ui-based tests.
Finder findByTooltip(Pattern message, {bool skipOffstage = true}) {
  return find.byWidgetPredicate((Widget widget) {
    if (widget is Tooltip) {
      final String tooltipMessage =
          widget.message ?? widget.richMessage!.toPlainText();
      if ((widget.excludeFromSemantics ?? false) || tooltipMessage.isEmpty) {
        return message is RegExp
            ? message.hasMatch(tooltipMessage)
            : tooltipMessage == message;
      }
    }
    return widget is RawTooltip &&
        (message is RegExp
            ? message.hasMatch(widget.semanticsTooltip ?? '')
            : widget.semanticsTooltip == message);
  }, skipOffstage: skipOffstage);
}
