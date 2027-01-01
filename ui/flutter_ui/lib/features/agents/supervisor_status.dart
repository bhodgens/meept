// supervisor_status.dart — Flutter supervisor escalation status
// element (refusal-supervisor plan, 03-fleet-surfaces leaf 02 UI
// parity).
//
// Wire: bus topic "agent.model_escalated" (internal/agent/
// verification_escalation.go TopicAgentModelEscalated) → WS type
// "agent_progress". The element reads ONLY existing payload keys —
// the additive "supervisor_category" key (C-RS5, source-keyed in
// internal/agent/supervisor_actions.go handleRefusal). NO new WS
// fields, NO new bus topic strings.
//
// Parity: supervisorStatusLine here is byte-matched to
// supervisorStatusLine in internal/tui/supervisor_status.go — the
// SAME C-RS5 payload fixture renders the SAME text on both surfaces
// (the gate fixtures fleetFixtureJSON /
// supervisorParityFixtureJson pin this at test level). Do not change
// the strings without updating the TUI side.
//
// UI rules and deviations (each documented per the repo rule):
//   - lowercase: the element text is always lowercase; a
//     server-supplied category is lowercased defensively at render,
//     semantics stay server-owned (no client-side remapping).
//   - clickable: the label sits in an InkWell tap target — the
//     Flutter analogue of the TUI's stable zone-id contract
//     (bubbletea v2 here has no bubblezone; see the TUI gate note and
//     haru_status.go convention). The zone id is mirrored by
//     supervisorStatusZoneId below for click routing parity.
//   - dart:io: this file is shared (non-platform) code and imports no
//     dart:io at all — nothing to guard with kIsWeb.
import 'package:material_ui/material_ui.dart';

/// Element text rendered when a payload carries NO supervisor_category
/// key: a plain (non-supervisor) escalation renders exactly as today.
/// Byte-match contract with SupervisorStatusOff in
/// internal/tui/supervisor_status.go.
const String supervisorStatusOff = 'supervisor: off';

/// Renders the supervisor status element text from a C-RS5 escalation
/// payload map: "supervisor: <category>" ONLY when the payload carries
/// the additive supervisor_category key; the off shape otherwise. The
/// category is lowercased defensively — the text is always lowercase
/// (repo UI rule) while the server owns semantics (no remapping).
///
/// Byte-match contract: this is the exact string the TUI
/// (internal/tui/supervisor_status.go supervisorStatusLine) renders
/// for the same payload.
String supervisorStatusLine(Map<String, dynamic> payload) {
  final cat = payload['supervisor_category'];
  if (cat is! String || cat.trim().isEmpty) {
    return supervisorStatusOff;
  }
  return 'supervisor: ${cat.toLowerCase()}';
}

/// Derives the stable clickable zone id for the supervisor element
/// from the SAME payload — the Dart twin of supervisorStatusZoneID in
/// internal/tui/supervisor_status.go (lowercase, non-empty,
/// deterministic; click routing parity across surfaces).
String supervisorStatusZoneId(Map<String, dynamic> payload) {
  final agentId = payload['agent_id'];
  final cat = payload['supervisor_category'];
  final a = agentId is String ? agentId.trim().toLowerCase() : '';
  final c = cat is String ? cat.trim().toLowerCase() : '';
  return 'supervisor-$a-$c';
}

/// True when the element should render at all: ONLY when the payload
/// carries a supervisor_category key (non-supervisor escalations keep
/// the existing render path).
bool supervisorStatusPresent(Map<String, dynamic> payload) {
  final cat = payload['supervisor_category'];
  return cat is String && cat.trim().isNotEmpty;
}

/// The supervisor status element: a lowercase status token wrapped in
/// an InkWell tap target (clickable parity with the TUI zone-id
/// contract). Tap handlers are optional callables so the agents tab
/// can route clicks to detail without this file owning navigation.
class SupervisorStatusWidget extends StatelessWidget {
  const SupervisorStatusWidget({
    super.key,
    required this.payload,
    this.onTap,
    this.zoneId,
  });

  /// The C-RS5 escalation payload (existing agent_progress keys plus
  /// the additive supervisor_category).
  final Map<String, dynamic> payload;

  /// Invoked when the element is tapped (detail view routing).
  final VoidCallback? onTap;

  /// Overrides the derived zone id (agents tab supplies the row-scoped
  /// id; defaults to supervisorStatusZoneId of [payload]).
  final String? zoneId;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      onTap: onTap,
      child: Text(
        supervisorStatusLine(payload),
        semanticsLabel: zoneId ?? supervisorStatusZoneId(payload),
      ),
    );
  }
}
