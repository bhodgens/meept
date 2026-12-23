//
//  Agent.swift
//  MeeptMenuBar
//
//  Wire model for AI employees (Phase 9 of the AI Employee Design spec).
//  Mirrors the daemon's `agents.list` envelope (`{agents: [...]}`) and the
//  per-employee fields surfaced via `agents.get`. Lowercase JSON keys match
//  the Go side exactly so Codable round-trips without custom mapping.
//
//  NOTE: ConfigModels.swift already declares `Agent` and
//  `AgentsListResponse` types for the config editor tab. To avoid type
//  ambiguity we name our types `Employee*` here.
//

import Foundation

// MARK: - Wire types

/// Wrapper for the `GET /api/v1/agents` response: `{"agents": [...]}`.
struct EmployeeListResponse: Codable {
    let agents: [EmployeeWire]
}

/// Single entry returned by the daemon's agents.list endpoint. Combines the
/// Employee wrapper with runtime state (drift, cost, findings) produced by
/// Manager.Review. Field names mirror the Go JSON tags.
struct EmployeeWire: Codable {
    let id: String
    let name: String?
    let description: String?
    let model: String?
    let enabled: Bool?
    // Constitution-derived fields surfaced for the card view.
    let constitution: ConstitutionWire?

    // Encoding for the embedded bot.BotDefinition fields we don't decode yet.
    // Keeps Codable forward-compatible when the daemon adds new fields.
    let tools: [String]?
}

/// Constitution subset rendered in the agent detail view.
struct ConstitutionWire: Codable {
    let purpose: String?
    let role: String?
    let charter: String?
    let autonomyTier: String?
    let escalatesTo: [String]?
    let constraints: ConstraintsWire?

    enum CodingKeys: String, CodingKey {
        case purpose, role, charter
        case autonomyTier = "autonomy_tier"
        case escalatesTo = "escalates_to"
        case constraints
    }
}

struct ConstraintsWire: Codable {
    let toolsAllowed: [String]?
    let toolsForbidden: [String]?
    let riskCeiling: String?
    let never: [String]?

    enum CodingKeys: String, CodingKey {
        case toolsAllowed = "tools_allowed"
        case toolsForbidden = "tools_forbidden"
        case riskCeiling = "risk_ceiling"
        case never
    }
}

// MARK: - Roster wire types
//
// plan/voice-agent-visibility leaf 04 (contract C4): the menubar agents LIST
// moved from GET /api/v1/agents (employees only) to GET /api/v1/agents/roster
// (unified population: registry agents + bots + employees), so it shows the
// same rows as TUI/GUI and voice-bound employees finally appear here.
// RosterWire mirrors the frozen C1 + M11 key set of rpc.RosterEntry
// (internal/rpc/roster.go) plus the additive C1 voice_legs key. EVERY field
// except id is optional — forward-compatible Codable, mirroring the
// EmployeeWire pattern above: unknown or absent future keys never break the
// decode.

/// Wrapper for the `GET /api/v1/agents/roster` response: `{"agents": [...]}`.
struct RosterListResponse: Codable {
    let agents: [RosterWire]
}

/// Single unified-roster row. Field list is frozen by contract C4; snake_case
/// keys get explicit CodingKeys so the decode is byte-exact vs the Go tags.
struct RosterWire: Codable {
    let id: String
    let name: String?
    let type: String?        // "agent" | "bot" | "employee"
    let status: String?      // running | paused | error | stopped | quota_wait
    let role: String?
    let description: String?
    let enabled: Bool?
    let activeCount: Int?    // active_count
    let dailyCostCents: Int? // daily_cost_cents
    let driftScore: Double?  // drift_score
    let findingsCount: Int?  // findings_count
    let executorAgent: String? // executor_agent
    let voiceLegs: [RosterVoiceLegWire]? // voice_legs (C1; employee rows only)

    enum CodingKeys: String, CodingKey {
        case id, name, type, status, role, description, enabled
        case activeCount = "active_count"
        case dailyCostCents = "daily_cost_cents"
        case driftScore = "drift_score"
        case findingsCount = "findings_count"
        case executorAgent = "executor_agent"
        case voiceLegs = "voice_legs"
    }
}

/// One voice binding on a roster row (C1 `RosterVoiceLeg`). All fields
/// optional: `haru` is tri-state (nil = inherit), `tts_voice` may be absent.
struct RosterVoiceLegWire: Codable {
    let leg: String?
    let ttsVoice: String?    // tts_voice
    let haru: Bool?

    enum CodingKeys: String, CodingKey {
        case leg, haru
        case ttsVoice = "tts_voice"
    }
}

/// Frozen C2 token for one leg: `<tts_voice>·<leg>` (middle dot U+00B7) when
/// tts_voice is non-empty, bare `<leg>` otherwise; `+haru` appended when
/// haru == true. Shared format with the TUI voice column and GUI badge.
func rosterVoiceLegToken(_ l: RosterVoiceLegWire) -> String {
    let name = (l.leg?.isEmpty == false) ? l.leg! : "leg"
    let voice = (l.ttsVoice?.isEmpty == false) ? l.ttsVoice! : "unknown voice"
    var token = "\(voice)·\(name)"
    if l.haru == true { token += "+haru" }
    return token
}

// MARK: - Row model

/// Flattened, Identifiable row model used by AgentsView. Built from
/// EmployeeWire + runtime stats. Never decoded directly from JSON.
struct Employee: Codable, Identifiable {
    let id: String
    var name: String
    var role: String
    var tier: String
    var health: String          // "healthy" | "at_risk" | "broken" | "unknown"
    var status: String          // "running" | "paused" | "error" | "stopped"
    var driftScore: Double
    var dailyCostCents: Int
    var findingsCount: Int
    var purpose: String
    var escalatesTo: [String]
    var charter: String
    /// Roster type discriminator ("agent" | "bot" | "employee"); "employee"
    /// for rows built from the legacy EmployeeWire detail payload. C4, leaf 04.
    var kind: String = "employee"
    /// Voice bindings for this row (C1 `voice_legs`); empty for unbound rows
    /// and for every non-employee. C4, leaf 04.
    var voiceLegs: [RosterVoiceLegWire] = []

    /// Builds a row model from the wire type with safe defaults for every
    /// optional field so the view never has to nil-check.
    init(from wire: EmployeeWire) {
        self.id = wire.id
        self.name = wire.name ?? wire.id
        self.role = wire.constitution?.role ?? wire.description ?? ""
        self.tier = wire.constitution?.autonomyTier ?? "tier_1_reactive"
        self.health = "unknown"
        self.status = wire.enabled == false ? "paused" : "running"
        self.driftScore = 0
        self.dailyCostCents = 0
        self.findingsCount = 0
        self.purpose = wire.constitution?.purpose ?? ""
        self.escalatesTo = wire.constitution?.escalatesTo ?? []
        self.charter = wire.constitution?.charter ?? ""
        // The detail endpoint serves employees only.
        self.kind = "employee"
        self.voiceLegs = []
    }

    /// Builds a row model from a unified-roster row (C4 mapping). The roster
    /// wire carries no constitution, so tier/health are honestly "unknown"
    /// until the per-id detail fetch fills them; drift/cost/findings ride
    /// the M11 keys when present.
    init(from wire: RosterWire) {
        self.id = wire.id
        self.name = wire.name ?? wire.id
        self.role = wire.role ?? wire.description ?? wire.type ?? ""
        self.tier = "unknown"
        self.health = "unknown"
        self.status = wire.status ?? (wire.enabled == false ? "paused" : "running")
        self.driftScore = wire.driftScore ?? 0
        self.dailyCostCents = wire.dailyCostCents ?? 0
        self.findingsCount = wire.findingsCount ?? 0
        self.purpose = ""
        self.escalatesTo = []
        self.charter = ""
        self.kind = wire.type ?? ""
        self.voiceLegs = wire.voiceLegs ?? []
    }
}

extension Employee {
    /// True for rows the employee endpoints (`/api/v1/agents/{id}` pause/
    /// resume/trigger/goals) actually serve: explicit "employee" roster rows
    /// and legacy EmployeeWire detail rows (kind defaults to "employee").
    var isEmployeeLike: Bool { kind.isEmpty || kind == "employee" }

    /// Formatted daily cost in USD (e.g. "$1.23"). Returns "$0.00" when the
    /// daemon has not reported any cost.
    var formattedDailyCost: String {
        String(format: "$%d.%02d", dailyCostCents / 100, dailyCostCents % 100)
    }

    /// Short label for the tier badge (e.g. "t2 propose").
    var tierLabel: String {
        switch tier {
        case "tier_1_reactive": return "t1 reactive"
        case "tier_2_propose": return "t2 propose"
        case "tier_3_autonomous": return "t3 autonomous"
        default: return tier
        }
    }
}

// MARK: - Goal types

/// Audit findings count for one employee (`GET /api/v1/agents/{id}/audit/
/// findings-count` → RPC `agents.findings.count`). All keys optional so an
/// older daemon's error shape never breaks the decode — count falls back 0.
struct FindingsCountResponse: Codable {
    let employeeID: String?  // employee_id
    let window: String?
    let count: Int?

    enum CodingKeys: String, CodingKey {
        case employeeID = "employee_id"
        case window, count
    }
}

/// Wrapper for the `GET /api/v1/agents/{id}/goals` response: `{"goals": [...]}`.
struct GoalListResponse: Codable {
    let goals: [GoalWire]
}

/// Single goal entry returned by the daemon.
struct GoalWire: Codable {
    let id: String
    let employeeID: String?
    let title: String?
    let state: String?
    let health: String?
    let activePlanID: String?
    let gate: GateWire?

    enum CodingKeys: String, CodingKey {
        case id
        case employeeID = "employee_id"
        case title, state, health, gate
        case activePlanID = "active_plan_id"
    }
}

/// Completion-gate payload on a goal (`gate.command` etc).
struct GateWire: Codable {
    let command: String?
    let timeoutSeconds: Int?
    let skipWhenUnchanged: Bool?

    enum CodingKeys: String, CodingKey {
        case command
        case timeoutSeconds = "timeout_seconds"
        case skipWhenUnchanged = "skip_when_unchanged"
    }
}

/// Flattened goal row model used by AgentsView.
struct Goal: Identifiable {
    let id: String
    let employeeID: String
    var title: String
    var state: String
    var health: String
    var activePlanID: String
    var gateCommand: String

    init(from wire: GoalWire) {
        self.id = wire.id
        self.employeeID = wire.employeeID ?? ""
        self.title = wire.title ?? ""
        self.state = wire.state ?? "unknown"
        self.health = wire.health ?? "unknown"
        self.activePlanID = wire.activePlanID ?? ""
        self.gateCommand = wire.gate?.command ?? ""
    }
}
