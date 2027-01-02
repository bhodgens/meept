// Shared surface primitives — the one header / filter-strip / empty-state /
// row grammar every collection surface renders.
//
// The three surfaces that must agree (queue, automations, tools — see
// `.scratch/sketches/queue-automations-tools/README.md`) were built ad hoc and
// drifted: no shared top bar, each surface its own chip row, different row
// column order, and empty states printed as bare strings. This file is the
// single implementation the next surfaces are written against, so keep it
// SMALL: four widgets, one tone enum, one pill/one chip/one menu-item type.
//
// Palette roles, not literals (mockup hex in parentheses):
//   textMuted (--faint / --muted), textPrimary (--text), surface (--panel),
//   surfaceAlt (--panel2), border (--border), accent (--accent),
//   success (--pos), warning (--run), error (--err).

import 'package:material_ui/material_ui.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../services/sdk_client.dart' show SdkApiException;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/command_menu.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;

/// C6: below this surface width the shared header / filter strip switch to
/// their compact (stacked / wrapped) layout. Width-driven via LayoutBuilder —
/// never a platform check — so desktop rendering at desktop widths stays
/// byte-identical.
const double _surfaceCompactWidth = 420;

/// The shared tone vocabulary: pills, state dots and state words all take a
/// tone, never a colour. Four tones are the whole vocabulary — a surface that
/// needs a sixth meaning adds a WORD, not a hue (design principle 4: state is
/// never carried by colour alone).
enum SurfaceTone { neutral, ok, warn, bad }

extension SurfaceToneColors on SurfaceTone {
  /// The colour this tone paints with, resolved from the ACTIVE palette.
  Color get color {
    switch (this) {
      case SurfaceTone.neutral:
        return CyberpunkColors.active.textMuted;
      case SurfaceTone.ok:
        return CyberpunkColors.active.success;
      case SurfaceTone.warn:
        return CyberpunkColors.active.warning;
      case SurfaceTone.bad:
        return CyberpunkColors.active.error;
    }
  }
}

/// One topbar count: `label` in muted text, `value` in the tone colour,
/// rendered as `label value` inside a bordered pill.
///
/// `label` doubles as the key segment: `SurfacePill('done 24h', '148')`
/// renders the findable `ValueKey('surface-pill-done-24h')`, so e2e suites can
/// scope a numeric assertion to its pill instead of matching the number
/// page-wide.
class SurfacePill {
  const SurfacePill(this.label, this.value, {this.tone = SurfaceTone.neutral});

  final String label;
  final String value;
  final SurfaceTone tone;

  /// Key segment: lowercased, spaces to dashes (`dead letter` → `dead-letter`).
  String get slug {
    final slug = label.toLowerCase().trim().replaceAll(
      RegExp(r'[^a-z0-9]+'),
      '-',
    );
    return slug.replaceAll(RegExp(r'^-+|-+$'), '');
  }
}

/// Surface header: eyebrow (`RAIL › SECTION`), title, count pills, one primary
/// action.
///
/// The eyebrow is UPPERCASE 10px with .8 letter spacing, as every surface's
/// does; pass the bare section name (`'queue'`) and the kit prefixes
/// `RAIL › `, or pass a full eyebrow (anything containing `›`) and it is used
/// verbatim (uppercased). The title is 15px. Pills and the action sit on the
/// right, baseline-aligned to the title block.
class SurfaceTopbar extends StatelessWidget {
  const SurfaceTopbar({
    super.key,
    required this.eyebrow,
    required this.title,
    this.pills = const <SurfacePill>[],
    this.primaryAction,
  });

  /// Section name (`'queue'`) or a full eyebrow (`'RAIL › QUEUE'`).
  final String eyebrow;

  /// Surface title, 15px lowercase (`'job queue'`).
  final String title;

  /// Right-aligned counts, left to right in the order given.
  final List<SurfacePill> pills;

  /// Optional single primary action — normally a [SurfaceTopbarAction].
  final Widget? primaryAction;

  /// `RAIL › <SECTION>`, uppercasing whatever it is handed.
  String get eyebrowText {
    final text = eyebrow.trim().toUpperCase();
    if (text.contains('›')) return text;
    return 'RAIL › $text';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final heading = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          eyebrowText,
          key: const ValueKey('surface-topbar-eyebrow'),
          style: CyberpunkTypography.bodySmall.copyWith(
            fontSize: 10,
            letterSpacing: .8,
            color: palette.textMuted,
          ),
        ),
        Text(
          title,
          key: const ValueKey('surface-topbar-title'),
          style: CyberpunkTypography.bodyMedium.copyWith(
            fontSize: 15,
            letterSpacing: .2,
            color: palette.textPrimary,
          ),
        ),
      ],
    );
    return LayoutBuilder(
      builder: (context, constraints) {
        final compact = constraints.maxWidth < _surfaceCompactWidth;
        return Container(
          key: const ValueKey('surface-topbar'),
          padding: const EdgeInsets.fromLTRB(14, 10, 14, 9),
          decoration: BoxDecoration(
            color: palette.surface,
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: compact
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Row(
                      children: [
                        Expanded(child: heading),
                        if (primaryAction != null) ...[
                          const SizedBox(width: 12),
                          primaryAction!,
                        ],
                      ],
                    ),
                    if (pills.isNotEmpty) ...[
                      const SizedBox(height: 6),
                      Wrap(
                        alignment: WrapAlignment.start,
                        spacing: 8,
                        runSpacing: 4,
                        children: [
                          for (final pill in pills)
                            _SurfacePillChip(pill: pill),
                        ],
                      ),
                    ],
                  ],
                )
              : Row(
                  crossAxisAlignment: CrossAxisAlignment.end,
                  children: [
                    heading,
                    const SizedBox(width: 16),
                    const Spacer(),
                    if (pills.isNotEmpty)
                      Flexible(
                        child: Wrap(
                          alignment: WrapAlignment.end,
                          spacing: 8,
                          runSpacing: 4,
                          children: [
                            for (final pill in pills)
                              _SurfacePillChip(pill: pill),
                          ],
                        ),
                      ),
                    if (primaryAction != null) ...[
                      const SizedBox(width: 12),
                      primaryAction!,
                    ],
                  ],
                ),
        );
      },
    );
  }
}

class _SurfacePillChip extends StatelessWidget {
  const _SurfacePillChip({required this.pill});

  final SurfacePill pill;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: ValueKey('surface-pill-${pill.slug}'),
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          // Shrinkable so a pill squeezed by the topbar's trailing action
          // ellipsises instead of overflowing (phone landscape topbar).
          Flexible(
            child: Text(
              pill.label,
              key: ValueKey('surface-pill-label-${pill.slug}'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: palette.textMuted,
              ),
            ),
          ),
          const SizedBox(width: 5),
          Flexible(
            child: Text(
              pill.value,
              key: ValueKey('surface-pill-value-${pill.slug}'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: pill.tone == SurfaceTone.neutral
                    ? palette.textPrimary
                    : pill.tone.color,
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// The one primary action a surface header carries (`+ enqueue`,
/// `+ new automation`). Accent border + accent text, 11px, 4/10 padding —
/// the same button the plans topbar renders.
class SurfaceTopbarAction extends StatelessWidget {
  const SurfaceTopbarAction({
    super.key,
    required this.label,
    required this.onPressed,
    this.enabled = true,
  });

  final String label;
  final VoidCallback? onPressed;
  final bool enabled;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final accent = enabled ? palette.accent : palette.textMuted;
    // C4: the 44pt touch floor is iOS-only; desktop keeps the compact 28pt.
    final minHeight = isIosPlatform ? kIosTouchTarget : 28.0;
    return TextButton(
      key: const ValueKey('surface-topbar-action'),
      onPressed: enabled ? onPressed : null,
      style: TextButton.styleFrom(
        foregroundColor: accent,
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
        minimumSize: Size(0, minHeight),
        tapTargetSize: MaterialTapTargetSize.shrinkWrap,
        backgroundColor: CyberpunkColors.blackTransparent(0.0),
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(6),
          side: BorderSide(color: enabled ? palette.accent : palette.border),
        ),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: accent,
        ),
      ),
    );
  }
}

/// One filter-strip chip. [id] is the value handed back through
/// `SurfaceFilterStrip.onPick` and the key segment
/// (`ValueKey('surface-chip-$id')`); [label] is what the user reads.
class SurfaceFilterChip {
  const SurfaceFilterChip(this.id, this.label);

  final String id;
  final String label;
}

/// The filter strip: state chips on the left, search on the right, trailing
/// widgets after that. Same geometry as the tasks strip — `surfaceAlt`
/// background, 14/7 padding, bottom border — so every surface's filters line
/// up to the pixel.
///
/// Chips paint accent border + accent text when active and muted text
/// otherwise (the tasks `_FilterStrip` grammar, not a Material ChoiceChip).
/// When [searchHint] is non-null a search field renders; [searchController]
/// lets the surface clear the field (the queue's "show all" escape does),
/// and defaults to a strip-owned controller otherwise.
class SurfaceFilterStrip extends StatelessWidget {
  const SurfaceFilterStrip({
    super.key,
    required this.chips,
    required this.active,
    required this.onPick,
    this.searchHint,
    this.onSearch,
    this.searchController,
    this.trailing = const <Widget>[],
  });

  final List<SurfaceFilterChip> chips;

  /// The id of the active chip.
  final String active;
  final ValueChanged<String> onPick;

  /// Placeholder for the search field; null renders no field at all.
  final String? searchHint;
  final ValueChanged<String>? onSearch;
  final TextEditingController? searchController;

  /// Extra right-aligned widgets (refresh, key hints, …) after the search.
  final List<Widget> trailing;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final chipRow = Wrap(
      spacing: 6,
      runSpacing: 4,
      children: [
        for (final chip in chips)
          _SurfaceChip(
            key: ValueKey('surface-chip-${chip.id}'),
            chip: chip,
            active: chip.id == active,
            onTap: () => onPick(chip.id),
          ),
      ],
    );
    return LayoutBuilder(
      builder: (context, constraints) {
        final compact = constraints.maxWidth < _surfaceCompactWidth;
        return Container(
          key: const ValueKey('surface-filter'),
          padding: const EdgeInsets.fromLTRB(14, 7, 14, 7),
          decoration: BoxDecoration(
            color: palette.surfaceAlt,
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: compact
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    chipRow,
                    if (searchHint != null || trailing.isNotEmpty) ...[
                      const SizedBox(height: 6),
                      Row(
                        children: [
                          if (searchHint != null)
                            Expanded(
                              child: _SurfaceSearch(
                                hint: searchHint!,
                                controller: searchController,
                                onChanged: onSearch,
                                width: null,
                              ),
                            ),
                          for (final (i, widget) in trailing.indexed) ...[
                            if (searchHint != null || i > 0)
                              const SizedBox(width: 8),
                            widget,
                          ],
                        ],
                      ),
                    ],
                  ],
                )
              : Row(
                  children: [
                    Expanded(child: chipRow),
                    if (searchHint != null) ...[
                      const SizedBox(width: 8),
                      _SurfaceSearch(
                        hint: searchHint!,
                        controller: searchController,
                        onChanged: onSearch,
                      ),
                    ],
                    for (final widget in trailing) ...[
                      const SizedBox(width: 8),
                      widget,
                    ],
                  ],
                ),
        );
      },
    );
  }
}

class _SurfaceChip extends StatelessWidget {
  const _SurfaceChip({
    super.key,
    required this.chip,
    required this.active,
    required this.onTap,
  });

  final SurfaceFilterChip chip;
  final bool active;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final color = active ? palette.accent : palette.textMuted;
    return Semantics(
      button: true,
      selected: active,
      label: 'filter ${chip.label}',
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(6),
          child: ConstrainedBox(
            // 44px hit target (the repo's tap-target floor) around the
            // compact 28px visual chip; the strip grammar stays 11px.
            constraints: const BoxConstraints(minHeight: 44),
            child: Center(
              widthFactor: 1,
              heightFactor: 1,
              child: Container(
                constraints: const BoxConstraints(minHeight: 28),
                padding: const EdgeInsets.symmetric(
                  horizontal: 10,
                  vertical: 6,
                ),
                decoration: BoxDecoration(
                  color: active
                      ? palette.accent.withValues(alpha: 0.12)
                      : CyberpunkColors.blackTransparent(0.0),
                  border: Border.all(
                    color: active ? palette.accent : palette.border,
                  ),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Text(
                  chip.label,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontSize: 11,
                    color: color,
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _SurfaceSearch extends StatefulWidget {
  const _SurfaceSearch({
    required this.hint,
    required this.controller,
    required this.onChanged,
    this.width = 220,
  });

  final String hint;
  final TextEditingController? controller;
  final ValueChanged<String>? onChanged;

  /// Fixed field width; null lets a compact stacked strip stretch it.
  final double? width;

  @override
  State<_SurfaceSearch> createState() => _SurfaceSearchState();
}

class _SurfaceSearchState extends State<_SurfaceSearch> {
  TextEditingController? _own;

  TextEditingController get _controller =>
      widget.controller ?? (_own ??= TextEditingController());

  @override
  void dispose() {
    _own?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final field = TextField(
      key: const ValueKey('surface-filter-search'),
      controller: _controller,
      onChanged: widget.onChanged,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: palette.textPrimary,
      ),
      cursorColor: palette.accent,
      decoration: InputDecoration(
        isDense: true,
        filled: true,
        fillColor: palette.background,
        hintText: widget.hint,
        hintStyle: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: palette.textMuted,
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.accent),
        ),
      ),
    );
    final width = widget.width;
    if (width == null) return field;
    return SizedBox(width: width, child: field);
  }
}

/// One option of a [SurfaceScopeSelector]: [id] is the value handed back and
/// the key segment (`ValueKey('surface-scope-option-<id>')`); [label] is what
/// the user reads.
class SurfaceScopeOption {
  const SurfaceScopeOption(this.id, this.label);

  final String id;
  final String label;
}

/// The filter strip's SCOPE selector — the one control that says which slice
/// of the app a surface is showing (`all projects` / one project), for the
/// surfaces whose data is project-owned.
///
/// Grammar: a bordered control carrying the SCOPE NAME (the label, e.g.
/// `project`) in muted text and the active option's [label] in primary text,
/// plus a `▾` affordance; it opens a menu of [options]. Never a colour-only
/// control: the active scope is always spelled out in words beside the label.
/// Keys: `surface-scope` (the control), `surface-scope-value` (the active
/// option's word), `surface-scope-option-<id>` (each menu row).
class SurfaceScopeSelector extends StatelessWidget {
  const SurfaceScopeSelector({
    super.key,
    required this.label,
    required this.value,
    required this.selectedId,
    required this.options,
    required this.onSelected,
    this.enabled = true,
  });

  /// The scope's name (`project`), rendered as the control's leading word.
  final String label;

  /// The active option's label (`all projects`), rendered verbatim.
  final String value;

  /// The id of the active option.
  final String selectedId;

  final List<SurfaceScopeOption> options;
  final ValueChanged<String> onSelected;
  final bool enabled;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return MeeptMenuButton<String>(
      key: const ValueKey('surface-scope'),
      tooltip: label,
      enabled: enabled && options.isNotEmpty,
      value: selectedId,
      onSelected: onSelected,
      options: [
        for (final option in options)
          MeeptMenuOption<String>(
            value: option.id,
            label: option.label,
            key: ValueKey('surface-scope-option-${option.id}'),
          ),
      ],
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(
          color: palette.background,
          border: Border.all(color: palette.border),
          borderRadius: BorderRadius.circular(6),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                letterSpacing: .4,
                color: palette.textMuted,
              ),
            ),
            const SizedBox(width: 6),
            Text(
              value,
              key: const ValueKey('surface-scope-value'),
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: enabled ? palette.textPrimary : palette.textMuted,
              ),
            ),
            const SizedBox(width: 4),
            Text(
              '▾',
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: palette.textMuted,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Empty / nothing-matches grammar: ONE line of muted text plus an inline
/// accent-labelled escape hatch, never a bare string in a padded box.
///
/// `no jobs match this filter · show all` — the escape is the same line, not a
/// button underneath it. Omit [escapeLabel]/[onEscape] when there is nothing
/// to escape to (a genuinely empty collection).
class SurfaceEmptyState extends StatelessWidget {
  const SurfaceEmptyState({
    super.key,
    required this.message,
    this.escapeLabel,
    this.onEscape,
  });

  final String message;
  final String? escapeLabel;
  final VoidCallback? onEscape;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final label = escapeLabel;
    final hasEscape = label != null && onEscape != null;
    return Row(
      key: const ValueKey('surface-empty'),
      mainAxisSize: MainAxisSize.min,
      children: [
        Flexible(
          child: Text(
            message,
            key: const ValueKey('surface-empty-message'),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 11,
              color: palette.textMuted,
            ),
          ),
        ),
        if (hasEscape) ...[
          Text(
            ' · ',
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 11,
              color: palette.textMuted,
            ),
          ),
          Material(
            type: MaterialType.transparency,
            child: InkWell(
              key: const ValueKey('surface-empty-escape'),
              onTap: onEscape,
              child: Text(
                label,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: palette.accent,
                ),
              ),
            ),
          ),
        ],
      ],
    );
  }
}

/// A state dot. Always pair it with the state WORD (in the row or the detail
/// pane) — the dot alone never carries state (principle 4).
class SurfaceStateDot extends StatelessWidget {
  const SurfaceStateDot({super.key, required this.tone, this.glow = false});

  final SurfaceTone tone;

  /// A halo for the one "live" state (running): the mockup's box-shadow.
  final bool glow;

  @override
  Widget build(BuildContext context) {
    final color = tone.color;
    return Container(
      width: 7,
      height: 7,
      decoration: BoxDecoration(
        color: color,
        shape: BoxShape.circle,
        boxShadow: glow
            ? [
                BoxShadow(
                  color: color.withValues(alpha: 0.6),
                  blurRadius: 6,
                  spreadRadius: 1,
                ),
              ]
            : null,
      ),
    );
  }
}

/// One row-menu entry. [destructive] entries (cancel, delete) must be
/// confirmed by the surface; reversible ones (retry, run now) fire straight
/// from the menu (principle 6).
class SurfaceMenuItem {
  const SurfaceMenuItem(this.id, this.label, {this.destructive = false});

  final String id;
  final String label;
  final bool destructive;
}

/// The row kebab (`⋯`) and its menu. The surface supplies the actions; this
/// widget only owns the hit target, the item styling and the keys
/// (`ValueKey('surface-menu-<id>')` per item).
class SurfaceKebab extends StatelessWidget {
  const SurfaceKebab({
    super.key,
    required this.items,
    required this.onSelected,
    this.tooltip = 'more actions',
    this.menuStateKey,
  });

  final List<SurfaceMenuItem> items;
  final ValueChanged<String> onSelected;
  final String tooltip;

  /// Optional state key on the underlying [MeeptMenuButton], so a surface can
  /// open the SAME menu the pointer opens from a keyboard binding (the
  /// automations `a actions` footer hint). Null for pointer-only kebabs.
  final GlobalKey<MeeptMenuButtonState<String>>? menuStateKey;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return MeeptMenuButton<String>(
      key: menuStateKey,
      tooltip: tooltip,
      onSelected: onSelected,
      options: [
        for (final item in items)
          MeeptMenuOption<String>(
            value: item.id,
            label: item.label,
            destructive: item.destructive,
            key: ValueKey('surface-menu-${item.id}'),
          ),
      ],
      // 44x44 hit target (the repo's tap-target floor) around the compact
      // 28px visual slot the row grammar provides for the kebab.
      child: SizedBox(
        width: 44,
        height: 44,
        child: Center(
          child: SizedBox(
            width: 28,
            height: 28,
            child: Center(
              child: Text(
                '⋯',
                style: CyberpunkTypography.bodyMedium.copyWith(
                  fontSize: 13,
                  color: palette.textMuted,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// NOT a widget — the shared row anatomy documentation every surface follows.
///
/// A collection row is one line, left to right:
///
///  1. **state dot** ([SurfaceStateDot], 7px) — tone only, never the meaning.
///  2. **state word** — the dot's meaning in text (`running`, `failed`,
///     `dead letter`). Never omit it: a colour-only dot is a design bug.
///  3. **primary** — the row's identity (`job-8f21`, the automation's name).
///  4. **secondary** — kind / target (`agent.turn`, `intake.poll`). Ellipsised,
///     never wrapped, and dropped first when the pane narrows.
///  5. **meta** — the one extra qualifier that keeps its own column
///     (`deploy-lane` for queue, the humanised schedule for automations).
///  6. **fixed-width counters** — `n/m` attempts, `2/3` records. A column, not
///     a flexible cell: it must never wrap or reflow, so it is
///     [SizedBox]-boxed and `maxLines: 1`.
///  7. **right-aligned time/state** — `42s ago`, `next 09:00`, right-aligned
///     and single-line.
///  8. **kebab** ([SurfaceKebab]) — the row menu, last, a 44px hit target
///     with a compact 28px visual slot.
///
/// Geometry: `EdgeInsets.symmetric(horizontal: 14, vertical: 9)`, 10px gaps,
/// a hairline bottom divider between rows, `surfaceAlt` on hover and
/// `accent @ 0.12` + a 2px left accent bar when selected.
///
/// The row is the same width as the filter strip's content (14px inset), so
/// scanning down the surface the columns line up with the strip above.
abstract final class SurfaceRow {
  const SurfaceRow._();
}

/// One bounded, readable line for a failed call — the only shape a surface may
/// put in its own error line.
///
/// A raw `'$error'` is not that: [SdkApiException.toString] prints
/// `SdkApiException: <message> (HTTP 409)`, so the class name and the transport
/// detail leak into the UI next to a message that already says what happened;
/// a dio/transport essay wraps the useful sentence in a multi-line dump. This
/// takes the daemon's own sentence when there is one, keeps the first line, and
/// bounds the length so a long body cannot stretch the surface's frame.
///
/// [maxChars] is the bound (default 140 — roughly two lines of the 10.5-11px
/// text the surfaces use); a truncated line ends in `…`.
String surfaceErrorLine(Object error, {int maxChars = 140}) {
  assert(maxChars > 3, 'the bound must leave room for one character and "…"');
  final raw = error is SdkApiException ? error.message : '$error';
  var line = raw.replaceFirst('SdkApiException: ', '').trim();
  final breakAt = line.indexOf(RegExp(r'[\r\n]'));
  if (breakAt > 0) line = line.substring(0, breakAt).trim();
  // A pre-formatted exception string (`... (HTTP 500)`) still carries the
  // transport suffix even after the class-name strip; drop it too.
  line = line.replaceFirst(RegExp(r'\s*\(HTTP \d+\)$'), '').trim();
  if (line.length > maxChars) {
    line = '${line.substring(0, maxChars - 1)}…';
  }
  return line;
}
