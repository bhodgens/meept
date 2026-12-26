package agent

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/bhodgens/meept/internal/agent/prompts"
)

// buildValidationAnchorInstructions builds the validation/escalation anchor message
// that persists through context truncation. This ensures agents always have access
// to validation requirements and escalation procedures.
//
// The anchor is ONE template string; only the JSON evidence-format block is
// conditional (defect A, 2026-11-10): a tools-LESS voice employee echoed the
// template into its SPOKEN reply (TTS read "claims/evidence/tool_call_id" to
// the caller). When OmitEvidenceFormatTemplate is set the block is dropped —
// the prose rules ("tool use comes first", the completion checklist, the
// partial/failed reporting lines) stay byte-identical. Chat/task loops never
// set the flag: their anchor ships exactly as before.
func (l *AgentLoop) buildValidationAnchorInstructions() string {
	prose := `## Validation & Escalation Instructions

**Tool use comes first.** If the task requires reading, writing, running, or
extracting anything, you MUST call the appropriate tool. A tool call is the
only way work happens in this system — describing work, or returning data in
prose, does not perform it. Do not answer "extract this into JSON" with a
JSON blob in prose: call the tool that does the extraction.

**Before reporting completion**, you must verify:
1. All described work in the task has been completed
2. Evidence (file hashes, exit codes, command output) supports your claims
3. No error indicators remain in the output

`
	if l.config.OmitEvidenceFormatTemplate {
		prose += `**If you cannot complete the task**: Report status as "partial" or "failed" with specific reasons.
**If blocked**: Describe what you need and suggest next steps.`
		return prose
	}
	return prose + `**Evidence format** (include in your final response, AFTER any tool calls have
returned — this summarizes work already done, it is not a substitute for it):
` + "```" + `json
{
  "claims": ["description of what was done"],
  "evidence": [{"type": "file_exists", "path": "/path/to/file"}]
}
` + "```" + `

**If you cannot complete the task**: Report status as "partial" or "failed" with specific reasons.
**If blocked**: Describe what you need and suggest next steps.`
}

// buildSystemPromptWithSkills builds system prompt with discovered skill context.
func (l *AgentLoop) buildSystemPromptWithSkills(ctx context.Context, discovered []*DiscoveredSkill) string {
	// Use override if set (skills don't apply to overridden prompts)
	if l.config.SystemPromptOveride != "" {
		return l.buildSystemPromptWithOverride()
	}

	// Build from components
	builder := NewPromptBuilderFromConfig(PromptConfig{
		Constitution: l.config.Constitution,
		Restrictions: l.config.Restrictions,
		Purpose:      l.config.Purpose,
		Personality:  l.effectivePersonality(),
	})

	// Worked tool-call exemplar (2026-09-24 8B prose-answer investigation):
	// LFM-family executor turns get a worked example — proof by
	// demonstration that the tools can act. Gated executor+LFM-only; no-op
	// for every other role/model. Placed FIRST among custom sections and
	// classified stable on purpose (issue #316): the daemon's
	// context-firewall bounds any single system message to
	// llm.maxSystemMessageBytes (12 KiB), and volatile sections render
	// AFTER the stable ones — an exemplar appended late was silently cut
	// from the wire on real (constitution + rules + memory) prompts.
	// Within a step/conversation the gated identity does not change, so
	// the stable classification holds turn-to-turn.
	if section := l.buildToolExemplarSectionForCurrentModel(); section != "" {
		builder.AddSectionWithStability("How to act with tools", section, true)
	}

	// Add baseline capabilities and platform introspection guidelines
	builder.AddSectionWithStability("Platform Capabilities", prompts.BaselineCapabilities, true)
	builder.AddSectionWithStability("Platform Guidelines", prompts.BaselineGuidelines, true)

	// Inject session/project context so the agent knows where it is.
	if ctxSection := l.buildSessionContextSection(); ctxSection != "" {
		builder.AddSection("Session Context", ctxSection)
	}

	// Add global rules if configured
	if l.config.GlobalRules != "" {
		builder.AddSectionWithStability("Global Rules", l.config.GlobalRules, true)
	}

	// Inject turn-start inter-agent messages (drained exactly once).
	// Placed after global rules so messages read as fresh per-turn input.
	l.injectAgentMessages(ctx, builder)

	// Add discovered skill context (loaded on-demand)
	if len(discovered) > 0 {
		skillContext := l.buildSkillContextSection(ctx, discovered)
		if skillContext != "" {
			// Telemetry taxonomy (#193 increment 2): classified "skills"
			// so the section size aggregates across turns.
			builder.AddSectionWithKind("Skills", skillContext, "skills")
		}
	}

	// Inject project context (artifact, project info, AGENTS.md)
	l.injectProjectContext(builder)

	// Evidence requirements apply to all prompt variants
	builder.AddSectionWithStability("Evidence Requirements", evidenceSection, true)

	// Inject compression instructions when compression is active
	if l.compressionPipeline != nil {
		builder.AddSectionWithStability("Context Compression", compressionPrompt, true)
	}

	return l.assembleSystemPrompt(builder)
}

// buildSessionContextSection builds a "Session Context" block for the system
// prompt so the agent knows which session, project, and working directory it
// is operating in. Returns "" when no meaningful context is available.
func (l *AgentLoop) buildSessionContextSection() string {
	l.mu.RLock()
	sessID := l.sessionID
	projID := l.projectID
	wd := l.workingDir
	dc := l.detectionContext
	l.mu.RUnlock()

	var b strings.Builder
	if sessID != "" {
		fmt.Fprintf(&b, "Session ID: %s\n", sessID)
	}
	if projID != "" {
		fmt.Fprintf(&b, "Project ID: %s\n", projID)
	}
	if wd != "" {
		fmt.Fprintf(&b, "Working directory: %s\n", wd)
		// Path hygiene (e2e run 11, 2026-09-11 0hqmgO): with the working
		// directory stated, a model that still invents an absolute path
		// ("file_read /hello.txt") gets security-blocked and fails its own
		// verification step even though the write succeeded. One explicit
		// rule steers verification reads to relative paths.
		fmt.Fprintf(&b, "Use paths relative to the working directory for file tools; never invent absolute paths.\n")
		// Run oCbPZZ: when a Client CWD is also present, the model has
		// written to the CLIENT's directory instead of the working
		// directory. The working directory is authoritative for file
		// tools; the client cwd is provenance metadata only. State that
		// explicitly, after the rule, so the last-read path instruction
		// is the authoritative one.
		fmt.Fprintf(&b, "All file tools operate inside the working directory above.\n")
	}
	if dc != nil && wd == "" {
		// Client CWD is only surfaced when there is no working directory
		// (provenance/diagnostic value). When both exist, printing it
		// invites the model to write files to the client's shell
		// directory instead of the session working directory (e2e run
		// oCbPZZ, 2026-09-11).
		if dc.CWD != "" {
			fmt.Fprintf(&b, "Client CWD: %s\n", dc.CWD)
		}
		if dc.DetectedProjectID != "" {
			fmt.Fprintf(&b, "Detected project: %s\n", dc.DetectedProjectID)
		}
	} else if dc != nil && dc.DetectedProjectID != "" {
		fmt.Fprintf(&b, "Detected project: %s\n", dc.DetectedProjectID)
	}
	// Context-usage rule (e2e A5, gh #37): state how to USE this context,
	// generically — when the user asks about past work, answer from it with
	// specifics instead of replying minimally or re-asking for details it
	// already contains.
	if sessID != "" || projID != "" || wd != "" {
		b.WriteString("When the user asks about work done in this session (status, results, files, changes), answer specifically from the context above rather than replying generically or asking for details recorded here.\n")
	}
	return b.String()
}

// buildSystemPromptWithOverride builds system prompt with an override.
// Global rules are appended even when an override is set.
// Tool descriptions are omitted because they are sent via the API's tools parameter.
func (l *AgentLoop) buildSystemPromptWithOverride() string {
	base := l.config.SystemPromptOveride
	if l.config.GlobalRules != "" {
		base = base + "\n\n## Global Rules\n\n" + l.config.GlobalRules
	}
	// Moment block (plan 20261110-situational leaf 01/02, gate §4): voice
	// turns short-circuit the whole PromptBuilder, so the override lane
	// appends the SAME rendered block the chat lane adds as a volatile
	// section. The override still LEADS the prompt; the block lands last,
	// after any Global Rules suffix. nil renderer / empty render = no
	// append (D1: byte-identical to the pre-tree concatenation).
	l.mu.RLock()
	render := l.momentRenderer
	l.mu.RUnlock()
	if render != nil {
		if block := render(); block != "" {
			base = base + "\n\n" + block
		}
	}
	return base
}

// assembleSystemPrompt finalizes a PromptBuilder into a system prompt. When
// stable-first assembly is enabled (the default; opt out via
// AgentConfig.StablePrefixDisabled, the [agent] cache_stable_prefix=false
// equivalent), sections are reordered stable-before-volatile via
// BuildSystemPromptOrdered and the sha256 of the stable prefix is recorded
// for LastStablePrefixHash(). When disabled, the legacy call-order Build()
// output is returned byte-for-byte. Drift between successive builds is logged
// at debug level (loop-economics leaf 01).
func (l *AgentLoop) assembleSystemPrompt(builder *PromptBuilder) string {
	// Inject status bar (leaf 13, unstable section for turn-level info)
	builder.AddSectionWithStability("[status]", StatusBar(l.turnStatus()), false)

	// Inject the volatile moment block (plan 20261110-situational leaf
	// 01/02, gate §3): a builder custom section titled EXACTLY "moment",
	// stability=false — it rides the volatile tail and NEVER joins the
	// cacheable stable prefix (prompt-cache discipline; StatusBar
	// precedent). Rendered once per turn build (fresh clock each turn);
	// nil renderer or empty render adds no section (D1 inert).
	l.mu.RLock()
	render := l.momentRenderer
	l.mu.RUnlock()
	if render != nil {
		if block := render(); block != "" {
			builder.AddSectionWithStability("moment", block, false)
		}
	}

	// Turn boundary (branch 01 #103 / C1): attach the loop's refresh-capable
	// capabilities builder so this per-turn build settles a mid-session
	// skill-index refresh (BuildSystemPromptOrdered -> refreshIfNeeded). The
	// builder is shared across turns and nil-guarded: when the daemon has
	// not wired one the refresh is a no-op. Reads the loop field under the
	// lock, mirroring the capabilityIndex read in discoverRelevantSkills.
	l.mu.RLock()
	cb := l.capabilitiesBuilder
	l.mu.RUnlock()
	if cb != nil {
		builder.SetCapabilitiesBuilder(cb)
	}

	prompt, hash := builder.BuildSystemPromptOrdered(!l.config.StablePrefixDisabled)

	// Per-section prompt telemetry (issue #193): one datapoint per non-empty
	// section per assembly, tagged with the section name and cache-stability,
	// so ambient-context growth (the monolithic AGENTS.md/skills sections) is
	// measurable in metrics.db before any allocator wires budgets to it.
	// Emission is debug-gated on the recorder path: nil recorder = dark.
	l.recordPromptSections(builder)

	l.mu.Lock()
	prev := l.lastStablePrefixHash
	l.lastStablePrefixHash = hash
	l.mu.Unlock()

	if prev != "" && prev != hash {
		l.logger.Debug("stable prefix hash drift",
			"session_id", l.sessionID,
			"previous", prev,
			"current", hash,
		)
	}
	return prompt
}

// LastStablePrefixHash returns the hex sha256 of the stable prefix of the
// most recently assembled system prompt. Empty before the first build.
// Intended for logging/metrics hooks that detect prompt-cache drift
// (loop-economics leaf 01).
func (l *AgentLoop) LastStablePrefixHash() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.lastStablePrefixHash
}

// PromptSectionBytesMetric is the per-section system-prompt size gauge
// (issue #193). Tags: section (the PromptSection name, e.g.
// "agents-context", "custom-Skills-N"), stable ("true"/"false"),
// turn (loop turn counter), session_id. One point per non-empty section
// per assembly; the value is the section body's byte length.
const PromptSectionBytesMetric = "agent.prompt_section.bytes"

// recordPromptSections emits the per-section composition telemetry for one
// assembly (issue #193, docs/workflows/context-firewall.md observability).
// Best-effort: a metrics failure never fails the turn (Record errors are
// swallowed inside metrics.Store), and the emission never aborts — a
// panic in the recorder path is recovered so assembly still returns its
// prompt. Dark unless a recorder is wired or debug logging is enabled.
// Aggregate read surface: metrics.Store.QueryPromptSectionComposition
// (per-section avg/max bytes over a window, chars/4 token estimate per
// the contextalloc margin); the daemon RPC server is the natural wiring
// seam (same posture as RegisterDispatchHandlers), left unwired until the
// #193 rewiring decision needs it.
func (l *AgentLoop) recordPromptSections(builder *PromptBuilder) {
	l.mu.RLock()
	recorder := l.promptSectionRecorder
	l.mu.RUnlock()
	debug := l.logger.Enabled(context.Background(), slog.LevelDebug)
	if recorder == nil && !debug {
		return
	}
	defer func() {
		// Best-effort emission: a panic in a wired recorder (or in the
		// tag/section handling) must never fail the turn. The prompt is
		// already assembled by the time this runs, so recovering here
		// simply drops the telemetry datapoint.
		if r := recover(); r != nil {
			l.logger.Debug("prompt section telemetry recorder panicked",
				"panic", r)
		}
	}()
	sections := builder.classifySections()
	if recorder == nil {
		// Debug lane only: carry turn + section + bytes so the ambient
		// composition is inspectable from daemon logs without metrics.db.
		turn := l.turnCounter.Load()
		for _, s := range sections {
			if s.Body == "" {
				continue
			}
			l.logger.Debug("prompt section",
				"stage", "prompt_assembly",
				"session_id", l.sessionID,
				"turn", turn,
				"section", s.Name,
				"stable", s.Stable,
				"bytes", len(s.Body),
			)
		}
		return
	}
	turn := strconv.FormatInt(l.turnCounter.Load(), 10)
	for _, s := range sections {
		if s.Body == "" {
			continue
		}
		recorder.Record(PromptSectionBytesMetric, float64(len(s.Body)), map[string]string{
			"section":    s.Name,
			"stable":     strconv.FormatBool(s.Stable),
			"turn":       turn,
			"session_id": l.sessionID,
		})
	}
}

// WithPromptSectionRecorder wires the per-section prompt telemetry sink
// (issue #193). Nil-safe per the Set*/option convention.
func WithPromptSectionRecorder(rec TurnMetricRecorder) LoopOption {
	return func(l *AgentLoop) {
		if rec != nil {
			l.promptSectionRecorder = rec
		}
	}
}

// SetPromptSectionRecorder wires the per-section prompt telemetry sink after
// loop creation (the daemon builds metrics.Store after the template loop;
// SetTaskCollector precedent). Nil-guarded.
func (l *AgentLoop) SetPromptSectionRecorder(rec TurnMetricRecorder) {
	if l == nil || rec == nil {
		return
	}
	l.mu.Lock()
	l.promptSectionRecorder = rec
	l.mu.Unlock()
}
