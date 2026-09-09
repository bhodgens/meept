package agent

import "github.com/bhodgens/meept/internal/config"

// IntentType represents a classified user intent.
type IntentType string

const (
	// Unknown
	IntentUnknown IntentType = "unknown"

	// Conversational (inline handling)
	IntentChat     IntentType = "chat"
	IntentReport   IntentType = "report"
	IntentRecall   IntentType = "recall"
	IntentPlatform IntentType = "platform"
	IntentStatus   IntentType = "status"

	// Execution (async to orchestrator)
	IntentCode      IntentType = "code"
	IntentDebug     IntentType = "debug"
	IntentReview    IntentType = "review"
	IntentPlan      IntentType = "plan"
	IntentQuickPlan IntentType = "quickplan" // plan+clarify+execute autonomously (adjudication record: docs/plans/classifier-iteration)
	IntentGit       IntentType = "git"
	IntentSchedule  IntentType = "schedule"

	// Analysis (inline)
	IntentAnalyze  IntentType = "analyze"
	IntentSearch   IntentType = "search"
	IntentResearch IntentType = "research"

	// Security / Tool control
	IntentSecurity IntentType = "security"
	IntentToolUse  IntentType = "tooluse"

	// Pair channel (dual-agent conversation)
	IntentPair IntentType = "pair"

	// Collaboration (peer/differential modes)
	IntentCollaborate IntentType = "collaborate"

	// Skill invocation
	IntentSkill IntentType = "skill"

	// Codebase exploration (read-only search specialist)
	IntentExplore IntentType = "explore"

	// Compound (multi-intent)
	IntentCompound IntentType = "compound"

	// Clarification (inline)
	IntentClarify IntentType = "clarify"

	// Instruction (inline) — user-instructions parsing per Phase 1 spec
	// (§7.5). Triggered by phrases like "always", "every day at",
	// "remember to". Routes to the instruction parser/handler rather than
	// the normal executor path.
	IntentInstruction IntentType = "instruction"

	// Knowledge work (Plan 2: Agent Roster Extension). Each routes to a
	// specialist executor. CategoryDefer => async dispatch.
	IntentWrite     IntentType = "write"
	IntentArchitect IntentType = "architect"
	IntentSkeptic   IntentType = "skeptic"
	IntentLibrarian IntentType = "librarian"

	// Media work. Each routes to a specialist executor.
	IntentImageGen IntentType = "image_gen"
	IntentVideoGen IntentType = "video_gen"
	IntentImageID  IntentType = "image_id"
)

// IntentCategory groups intents by routing behavior.
type IntentCategory string

const (
	CategoryInline IntentCategory = "inline"
	CategoryDefer  IntentCategory = "defer"
)

// Category returns the routing category for an intent.
func (t IntentType) Category() IntentCategory {
	switch t {
	case IntentChat, IntentReport, IntentRecall, IntentPlatform, IntentStatus,
		IntentAnalyze, IntentSearch, IntentResearch, IntentClarify, IntentInstruction, IntentExplore:
		return CategoryInline
	case IntentCode, IntentDebug, IntentReview, IntentPlan, IntentQuickPlan, IntentGit, IntentSchedule, IntentPair, IntentCollaborate:
		return CategoryDefer
	case IntentCompound:
		return CategoryDefer
	case IntentWrite, IntentArchitect, IntentSkeptic, IntentLibrarian,
		IntentImageGen, IntentVideoGen, IntentImageID:
		return CategoryDefer
	case IntentSkill:
		return CategoryInline
	case IntentSecurity, IntentToolUse:
		return CategoryDefer
	default:
		return CategoryInline
	}
}

// SuggestedMode returns the default planning mode for this intent type.
// Modes: "direct" (no LLM decomposition), "plan" (single-phase LLM plan),
// "spec_plan" (multi-phase LLM plan with Produces/Consumes), "spec_pair"
// (pair session).
func (t IntentType) SuggestedMode() string {
	switch t {
	case IntentChat, IntentRecall, IntentStatus, IntentReport, IntentPlatform, IntentSearch, IntentExplore:
		return "direct"
	case IntentCode, IntentDebug, IntentGit, IntentToolUse, IntentSecurity:
		return "plan"
	case IntentQuickPlan:
		return "quick_plan"
	case IntentCompound:
		return "spec_pair"
	case IntentPlan, IntentArchitect:
		return "spec_plan"
	default:
		return "plan"
	}
}

// DefaultAgent returns the default agent for an intent.
func (t IntentType) DefaultAgent() string {
	switch t {
	case IntentChat, IntentReport, IntentRecall, IntentPlatform, IntentStatus, IntentInstruction:
		return config.AgentIDChat
	case IntentCode, IntentReview:
		return config.AgentIDCoder
	case IntentDebug:
		return config.AgentIDDebugger
	case IntentPlan:
		return config.AgentIDPlanner
	case IntentAnalyze, IntentSearch:
		return config.AgentIDAnalyst
	case IntentExplore:
		return "explore"
	case IntentResearch:
		return config.AgentIDResearcher
	case IntentPair, IntentCollaborate:
		return config.AgentIDAnalyst
	case IntentGit:
		return config.AgentIDCommitter
	case IntentSchedule:
		return config.AgentIDScheduler
	case IntentSecurity:
		return config.AgentIDChat
	case IntentToolUse:
		return config.AgentIDCoder
	case IntentSkill:
		return "skill"
	case IntentCompound:
		return "orchestrator"
	case IntentQuickPlan:
		return "orchestrator" // adjudication record: docs/plans/classifier-iteration
	case IntentClarify:
		return config.AgentIDChat
	case IntentWrite:
		return config.AgentIDWriter
	case IntentArchitect:
		return config.AgentIDArchitect
	case IntentSkeptic:
		return config.AgentIDSkeptic
	case IntentLibrarian:
		return config.AgentIDLibrarian
	case IntentImageGen:
		return config.AgentIDImageGen
	case IntentVideoGen:
		return config.AgentIDVideoGen
	case IntentImageID:
		return config.AgentIDImageID
	default:
		return config.AgentIDChat
	}
}

// RequiresPlanning returns true if the intent benefits from orchestration.
func (t IntentType) RequiresPlanning() bool {
	switch t {
	case IntentCode, IntentPlan, IntentCompound, IntentQuickPlan:
		return true
	default:
		return false
	}
}

// ShouldCreateTask returns true if the intent should create a trackable task.
func (t IntentType) ShouldCreateTask() bool {
	switch t {
	case IntentCode, IntentDebug, IntentPlan, IntentSchedule, IntentGit, IntentCompound, IntentCollaborate, IntentArchitect, IntentQuickPlan:
		return true
	case IntentPair:
		return false // pair sessions don't create step-based tasks
	default:
		return false
	}
}

// ShouldDispatchAsync returns true if the intent should be dispatched asynchronously.
func (t IntentType) ShouldDispatchAsync(requiresPlanning bool) bool {
	switch t {
	case IntentCode, IntentDebug, IntentPlan, IntentGit, IntentCompound, IntentPair, IntentCollaborate, IntentWrite, IntentArchitect, IntentSkeptic, IntentLibrarian, IntentImageGen, IntentVideoGen, IntentImageID:
		return true
	// Quickplan follows the code/plan precedent: plan+clarify+execute
	// autonomously, dispatched to the orchestrator (adjudication record:
	// docs/plans/classifier-iteration).
	case IntentQuickPlan:
		return requiresPlanning
	case IntentSchedule:
		// Only dispatch async for schedule if it requires planning
		return requiresPlanning
	default:
		return false
	}
}

// IsValid checks if a string is a valid intent type.
func IsValidIntentType(s string) bool {
	switch IntentType(s) {
	case IntentChat, IntentReport, IntentRecall, IntentPlatform, IntentStatus,
		IntentCode, IntentDebug, IntentReview, IntentPlan, IntentQuickPlan, IntentGit,
		IntentSchedule, IntentAnalyze, IntentSearch, IntentResearch,
		IntentSecurity, IntentToolUse, IntentSkill, IntentPair, IntentCollaborate, IntentCompound, IntentClarify,
		IntentInstruction, IntentWrite, IntentArchitect, IntentSkeptic, IntentLibrarian, IntentExplore,
		IntentImageGen, IntentVideoGen, IntentImageID:
		return true
	}
	return false
}

// Keywords returns common trigger phrases for documentation/logging.
func (t IntentType) Keywords() []string {
	switch t {
	case IntentChat:
		return []string{"hello", "hi", "thanks", "help"}
	case IntentReport:
		return []string{string(IntentReport), "what did you", "summary", "progress"}
	case IntentRecall:
		return []string{"remember", string(IntentRecall), "last time"}
	case IntentPlatform:
		return []string{"capabilities", "what can you", string(IntentPlatform)}
	case IntentStatus:
		return []string{"status", "how are things", "check status"}
	case IntentCode:
		return []string{"implement", "create", "add feature", KeywordRefactor}
	case IntentDebug:
		return []string{KeywordFix + " bug", string(MessageTypeError), "broken", "not working"}
	case IntentReview:
		return []string{"review pr", "check code", "code review"}
	case IntentGit:
		return []string{KeywordCommit, "push", "pull", "merge", "branch"}
	case IntentSchedule:
		return []string{"remind", string(IntentSchedule), "alarm", "at "}
	case IntentPlan:
		// Note: "architect" was removed from this list when IntentArchitect
		// became its own intent (Plan 2). Pure planning requests still hit
		// "plan" / "design" / "how should i".
		return []string{string(IntentPlan), KeywordDesign, "how should i", "break down", "decompose"}
	case IntentQuickPlan:
		// Adjudication record: docs/plans/classifier-iteration. Trigger
		// words are direct-execution phrasing; the classifier gates these
		// with orchestration-cue evidence before routing (leaf 03).
		return []string{string(IntentQuickPlan), "quick plan", "just do it", "without asking", "all of it", "work through the plan", "knock out", "carry out the plan", "finish the remaining"}
	case IntentAnalyze, IntentSearch:
		return []string{"research", string(IntentAnalyze), KeywordExplain, "search"}
	case IntentResearch:
		return []string{"research", "investigate", "deep dive", "study"}
	case IntentSecurity:
		return []string{"security", "vulnerability", "exploit", "safety"}
	case IntentToolUse:
		return []string{"use tool", "execute", "run command"}
	case IntentSkill:
		return []string{"/skill", "invoke", "run skill"}
	case IntentPair:
		return []string{"brainstorm", "explore", "discuss", "pair"}
	case IntentCollaborate:
		return []string{"collaborate", "pair program", "debate", "a/b test", "differential", "compare approaches"}
	case IntentCompound:
		return []string{"and also", "as well as", "plus"}
	case IntentClarify:
		return []string{"clarify", "unsure", "ambiguous"}
	case IntentInstruction:
		// Trigger phrases for user-instructions parsing (Phase 1 spec §3).
		// "always" is the canonical always-on trigger word; the remaining
		// phrases cover scheduled instructions ("every day at", "remind me to")
		// and sticky preferences ("from now on", "remember to").
		return []string{"always", "every day at", "remind me to", "from now on", "remember to"}
	case IntentWrite:
		return []string{"write essay", "draft", "long form", "long-form", "write doc", "write a brief", "blog post", "article"}
	case IntentArchitect:
		return []string{"design system", "architect", "tech stack", "trade-off", "tradeoff", "should we use", "evaluate technology"}
	case IntentSkeptic:
		return []string{"stress-test", "stress test", "steelman", "what's wrong with", "what is wrong with", "challenge this", "adversarial"}
	case IntentLibrarian:
		return []string{"review memory", "memory review", "clean up tags", "mine backlog", "what contradictions", "what have i been thinking"}
	case IntentImageGen:
		return []string{"generate an image", "generate image", "text to image", "txt2img", "image generation", "create an image", "draw me", "render an image"}
	case IntentVideoGen:
		return []string{"generate a video", "generate video", "text to video", "txt2video", "video generation", "create a video", "animate this"}
	case IntentImageID:
		return []string{"identify this image", "identify the image", "what is this image", "describe this image", "what's in this photo", "analyze this image"}
	case IntentExplore:
		return []string{"explore", "find in codebase", "search codebase", "where is", "locate", "find file", "find function"}
	default:
		return nil
	}
}

// Action keyword constants used in routing tables, review policies, and capability builders.
// These represent keyword-level triggers, distinct from IntentType values.
const (
	KeywordRefactor = "refactor"
	KeywordCommit   = "commit"
	KeywordFix      = "fix"
	KeywordDesign   = "design"
	KeywordExplain  = "explain"
)
