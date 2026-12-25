// Package config provides configuration loading and validation for meept.
package config

import (
	"log/slog"
)

// Agent ID constants used throughout the codebase as identifiers. These are
// the canonical IDs referenced by routing tables, review policies, and
// worker bootstrapping. The canonical definitions live in AGENT.md files
// under config/agents/<id>/AGENT.md; these constants exist so Go callers
// can reference agent IDs without string literals.
const (
	AgentIDDispatcher = "dispatcher"
	AgentIDCoder      = "coder"
	AgentIDDebugger   = "debugger"
	AgentIDPlanner    = "planner"
	AgentIDAnalyst    = "analyst"
	AgentIDCommitter  = "committer"
	AgentIDScheduler  = "scheduler"
	AgentIDChat       = "chat"
	AgentIDResearcher = "researcher"

	// Knowledge-work specialists (Plan 2: Agent Roster Extension).
	AgentIDWriter    = "writer"
	AgentIDArchitect = "architect"
	AgentIDSkeptic   = "skeptic"
	AgentIDLibrarian = "librarian"

	// Media specialists (image/video generation + image identification).
	AgentIDImageGen = "image-gen"
	AgentIDVideoGen = "video-gen"
	AgentIDImageID  = "image-id"
)

// Agent role constants used for role validation and assignment.
const (
	AgentRoleDispatcher     = "dispatcher"
	AgentRoleExecutor       = "executor"
	AgentRoleConversational = "conversational"
	AgentRoleReviewer       = "reviewer"
	AgentRoleBot            = "bot"
)

// Config is the root configuration structure loaded from meept.toml.
//
//gendoc:section config
//gendoc:desc Root configuration structure containing all subsystem configurations.
//gendoc:example [config] daemon.socket_path = "~/.meept/meept.sock"
type Config struct {
	Daemon              DaemonConfig              `json:"daemon"             toml:"daemon"`
	Transport           TransportConfig           `json:"transport"          toml:"transport"`
	LLM                 LLMConfig                 `json:"llm"                toml:"llm"`
	Memory              MemoryConfig              `json:"memory"             toml:"memory"`
	Memvid              MemvidConfig              `json:"memvid"             toml:"memvid"`
	MultiAgent          MultiAgentConfig          `json:"multiagent"         toml:"multiagent"`
	Agents              AgentsConfig              `json:"agents"             toml:"agents"`
	Agent               AgentConfig               `json:"agent"              toml:"agent"`
	Security            SecurityConfig            `json:"security"           toml:"security"`
	ToolProviders       ToolProvidersConfig       `json:"tool_providers"     toml:"tool_providers"`
	Scheduler           SchedulerConfig           `json:"scheduler"          toml:"scheduler"`
	Queue               QueueConfig               `json:"queue"              toml:"queue"`
	Workers             WorkersConfig             `json:"workers"            toml:"workers"`
	Isolation           IsolationConfig           `json:"isolation"          toml:"isolation"`
	Telegram            TelegramConfig            `json:"telegram"           toml:"telegram"`
	Web                 WebConfig                 `json:"web"                toml:"web"`
	MCP                 MCPConfig                 `json:"mcp"                toml:"mcp"`
	ACP                 ACPConfig                 `json:"acp"                toml:"acp"`
	Plugins             PluginsConfig             `json:"plugins"            toml:"plugins"`
	Workspace           WorkspaceConfig           `json:"workspace"          toml:"workspace"`
	Skills              SkillsConfig              `json:"skills"             toml:"skills"`
	SelfImprove         SelfImproveConfig         `json:"selfimprove"        toml:"selfimprove"`
	Eval                EvalConfig                `json:"eval"               toml:"eval"`
	Orchestrator        OrchestratorConfig        `json:"orchestrator"       toml:"orchestrator"`
	Shadow              ShadowConfig              `json:"shadow"             toml:"shadow"`
	DistributedMemory   DistributedMemoryConfig   `json:"distributed_memory" toml:"distributed_memory"`
	QAgent              QAgentConfig              `json:"q_agent"            toml:"q_agent"`
	CodeIntel           CodeIntelConfig           `json:"code_intel"         toml:"code_intel"`
	Calendar            CalendarConfig            `json:"calendar"           toml:"calendar"`
	Tooling             ToolingConfig             `json:"tooling"            toml:"tooling"`
	Compaction          CompactionConfig          `json:"compaction"         toml:"compaction"`
	Spill               SpillConfig               `json:"spill"              toml:"spill"`
	AuditLog            AuditLogConfig            `json:"auditlog"           toml:"auditlog"`
	Session             SessionConfig             `json:"session"            toml:"session"`
	Cluster             ClusterConfig             `json:"cluster"             toml:"cluster"`
	Bots                BotsConfig                `json:"bots"                toml:"bots"`
	Employees           EmployeesConfig           `json:"employees"           toml:"employees"`
	Plans               PlansConfig               `json:"plans"               toml:"plans"`
	Projects            ProjectsConfig            `json:"projects"            toml:"projects"`
	ProjectsRecent      ProjectRecentConfig       `json:"projects_recent"     toml:"projects_recent"`
	STT                 STTConfig                 `json:"stt"                 toml:"stt"`
	TTS                 TTSConfig                 `json:"tts"                 toml:"tts"`
	Voice               VoiceConfig               `json:"voice"                toml:"voice"`
	OAuth               OAuthConfig               `json:"oauth"               toml:"oauth"`
	Analytics           AnalyticsConfig           `json:"analytics,omitzero" toml:"analytics"`
	Notifications       NotificationsConfig       `json:"notifications,omitzero" toml:"notifications"`
	Runtime             RuntimeConfig             `json:"runtime"             toml:"runtime"`
	PTY                 PTYConfig                 `json:"pty"                  toml:"pty"`
	Reasoning           ReasoningGlobalConfig     `json:"reasoning"            toml:"reasoning"`
	Hooks               HooksConfig               `json:"hooks"                toml:"hooks"`
	ReflectionCollector ReflectionCollectorConfig `json:"reflection_collector" toml:"reflection_collector"`
	Backup              BackupConfig              `json:"backup"              toml:"backup"`
	PeerSync            PeerSyncConfig            `json:"peer_sync"           toml:"peer_sync"`
	ConfigSync          ConfigSyncConfig          `json:"config_sync"         toml:"config_sync"`
	Learning            LearningConfig            `json:"learning"            toml:"learning"`
	Media               MediaConfig               `json:"media"               toml:"media"`
	Secrets             SecretsConfig             `json:"secrets"             toml:"secrets"`
	Browser             BrowserConfig             `json:"browser"             toml:"browser"`
	Transcript          TranscriptConfig          `json:"transcript"          toml:"transcript"`
	MultiUser           MultiUserConfig           `json:"multiuser"           toml:"multiuser"`
	Hermes              HermesConfig              `json:"hermes"               toml:"hermes"`
	Metrics             MetricsConfig             `json:"metrics"              toml:"metrics"`
	GitHub              GitHubConfig              `json:"github"               toml:"github"`
	Intake              IntakeConfig              `json:"intake"               toml:"intake"`
	Hygiene             HygieneConfig             `json:"hygiene"              toml:"hygiene"`
	// N8n configures the opt-in skill-to-workflow promotion subsystem
	// (plan 20261224-n8n-promotion C9): client + breaker probe, preview
	// sweeper, drift loop, scanner policy, secrets-broker token selector.
	// Absent/zero block = feature dark (no client, no sweepers; the
	// bridge's promote branch fails the plan with a visible reason).
	N8n N8nConfig `json:"n8n" toml:"n8n"`
	// Tools is the ROOT [tools] section (registry tool-execution
	// defaults, HI-3) — NOT the nested [agent.tools] (AgentToolsConfig)
	// above. The daemon arms tools.Registry from it at construction.
	Tools      ToolsConfig      `json:"tools"                toml:"tools"`
	Kanban     KanbanConfig     `json:"kanban"               toml:"kanban"`
	Slack      SlackConfig      `json:"slack"                toml:"slack"`
	Signal     SignalConfig     `json:"signal"               toml:"signal"`
	Delegation DelegationConfig `json:"delegation,omitzero"  toml:"delegation"`
	Contact    ContactConfig    `json:"contact,omitzero"     toml:"contact"`
	Ledger     LedgerConfig     `json:"ledger"               toml:"ledger"`
	Parking    ParkingConfig    `json:"parking"              toml:"parking"`
	Awareness  AwarenessConfig  `json:"awareness"            toml:"awareness"`
	// RefusalSupervisor configures the opt-in refusal-supervisor judge
	// lane (refusal-supervisor plan C-RS1, A1): the refusal_supervisor
	// block of meept.json5 — a small local judge that inspects
	// near-boundary replies and can disclose, one-hop retry, sanitize,
	// or surface per the resolved action. Absent/zero block = feature
	// off (byte-identical); defaults resolve through the
	// RefusalSupervisorConfig Resolved* methods (config.go). Field docs
	// and a live-usage quickstart: docs/workflows/refusal-supervisor.md.
	RefusalSupervisor RefusalSupervisorConfig `json:"refusal_supervisor,omitempty" toml:"refusal_supervisor,omitempty"`
}

// ParseLogLevel converts a string log level to slog.Level.
//
// The name is matched case-insensitively with surrounding whitespace ignored:
// meept.json5 in the wild carries both the lowercase documented forms
// ("debug", "info", "warn", "error" — see docs/configuration/config-sync.md)
// and the uppercase forms the config editor writes ("DEBUG"), and a
// case-sensitive match silently resolved every lowercase value to INFO —
// which made daemon.log_level look inert. Unrecognised values fall back to
// info; callers that want to warn about them use ParseLogLevelValue.
func ParseLogLevel(level string) slog.Level {
	lvl, _ := ParseLogLevelValue(level)
	return lvl
}
