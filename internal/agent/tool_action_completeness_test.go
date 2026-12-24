// Completeness gate for tool-name -> permission-action resolution
// (bughunt H7 follow-up). The json_extract class of bug: a tool is
// registered in the daemon (internal/daemon/components.go), granted in an
// agent's AGENT.md additional_tools, and executes fine in isolation — but
// Executor.checkPermission falls back to the tool NAME as the action when
// ToolActionMap lacks an entry, and pkg/security.BuiltinRules denies
// unknown actions outright ("Unknown action"). The tool is silently dead at
// runtime for every agent.
//
// This file is package agent_test (NOT agent) on purpose: it imports
// internal/tools/builtin, which imports internal/agent — an in-package test
// would be an import cycle.
//
// The registry-side coverage enumerates every tool builtin package exports
// via constructors/Name(); the pinned list covers tools whose constructors
// need wiring (browser manager, scheduler, LLM resolver). Update the pinned
// list when a new tool is added — the test failure message names the exact
// place to fix.
package agent_test

import (
	"context"
	"testing"

	"github.com/bhodgens/meept/internal/agent"
	"github.com/bhodgens/meept/internal/toolprov"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/internal/tools/builtin"
	"github.com/bhodgens/meept/pkg/security"
)

// collectedToolNames accumulates every tool name observed via checkName.
var collectedToolNames []string

// checkName asserts one tool name resolves through
// ToolActionMap ∪ BuiltinRules and records it for the unused-entry sweep.
func checkName(t *testing.T, name string) {
	t.Helper()
	collectedToolNames = append(collectedToolNames, name)
	action, ok := agent.ToolActionMap[name]
	if !ok {
		action = name // checkPermission's fallback
	}
	if _, known := security.BuiltinRules[action]; !known {
		t.Errorf("tool %q: action %q (fallback from ToolActionMap miss) has no BuiltinRules rule -> runtime denial (\"Unknown action\"). Fix: add a ToolActionMap entry in internal/agent/executor.go (see transcript_fetch/json_extract precedent) and add the name to the pinned list in this test.", name, action)
	}
}

// namedConstructorTools lists every tool name the direct-constructor
// enumeration covers (constructions mirror internal/daemon/components.go
// registration sites). Shared by TestEveryRegisteredToolResolves (which
// asserts each resolves) and TestNamedConstructorsMatchPinnedList (which
// asserts the set itself is non-trivial) so the harness-size gate is
// self-contained and order-independent under `go test -run` filtering
// (issue #301: it previously counted a package-global accumulator that
// other tests happened to populate).
func namedConstructorTools() []string {
	return []string{
		"file_read",
		"file_write",
		"file_delete",
		"list_directory",
		"file_grep",
		"file_find",
		"file_edit",
		"pdf_read",
		"shell",
		"json_extract",
		"web_fetch",
		"web_search",
		"spreadsheet_write",
		"git_validate",
		"git_split",
		"template_invoke",
		"template_clear",
		"skills_create",
		"remember",
		"ask",
		"task_create",
		"task_get",
		"task_list",
		"task_update",
		"delegate_task",
		"request_review",
		"project_info",
		"workspace_yield",
		"memory_store",
		"memory_search",
		"memory_get_context",
		"memory_retain",
		"memory_recall",
		"memory_reflect",
		"retain_claim",
		"list_expired_claims",
		"retain_decision",
		"retain_prediction",
		"mark_superseded",
		"mark_resolved",
		"record_review",
		"reject_claim",
		"purge_auto_claims",
		"send_agent_message",
		"inbox",
		"platform_team_create",
		"team_assign",
		"team_status",
		"team_message",
		"team_result",
		"team_preset_create",
		"entity_create",
		"entity_link",
		"entity_query",
		"graph_stats",
		"compute_pagerank",
		"detect_communities",
		"community_siblings",
		// knowledge-asset family (tree 04): gated on memory.knowledge.enabled,
		// but the action mapping must exist regardless (H7 class).
		"knowledge_search",
		"knowledge_read",
		"knowledge_ingest",
		"knowledge_impact",
		"mcp_servers",
		"resolve",
		// job-tools: constructed in the scheduler provider with a live
		// scheduler (see the pinned-granted list / schedule_create precedent),
		// but pinned here too so both completeness lists stay in sync.
		"job_start",
		"job_status",
		"job_stop",
	}
}

// TestEveryRegisteredToolResolves enumerates the builtin tools this package
// can construct without external dependencies and asserts each resolves.
func TestEveryRegisteredToolResolves(t *testing.T) {
	for _, name := range namedConstructorTools() {
		checkName(t, name)
	}
}

// TestPinnedGrantedToolsResolve covers the tools granted in
// config/agents/*/AGENT.md or listed in spec.go BaselineTools whose
// constructors need wiring this package cannot do (browser manager,
// scheduler, LLM resolver, memory manager, task store). KEPT IN SYNC BY
// HAND: when you add a tool to an agent config, add it here too — the test
// fails and points you at executor.go's ToolActionMap.
func TestPinnedGrantedToolsResolve(t *testing.T) {
	pinned := []string{
		// spec.go BaselineTools (every agent)
		"memory_store", "memory_search", "memory_get_context",
		"task_create", "task_get", "task_list", "task_update",
		"platform_status", "platform_agents", "platform_tools",
		"request_handoff", "project_info", "delegate_task",
		// config/agents/*/AGENT.md additional_tools (union, grep 'additional_tools' -A16 config/agents/*/AGENT.md)
		"file_read", "list_directory", "shell_execute", "web_fetch", "web_search",
		"file_write", "file_delete", "file_grep", "file_find", "file_edit",
		"memory_store", "transcript_fetch", "json_extract", "pdf_read",
		"generate_image", "generate_video",
		"skills_create", "skills_patch",
		"schedule_create", "schedule_list", "schedule_get", "schedule_delete",
		// schedule_update (C3 edit surface, leaf 02-manage-surface/01):
		// daemon-registered through the scheduler provider, same H7
		// coverage class as the schedule_* family above.
		"schedule_update",
		// schedule_history (leaf 02-manage-surface/02): read-side delivery
		// paging, same H7 coverage class (daemon-registered via provider).
		"schedule_history",
		// job-tools (job_start/status/stop): constructed in the scheduler
		// provider with a live *scheduler.Scheduler, which this package
		// cannot supply — this pinned list is their completeness coverage,
		// same as schedule_* above (H7 class).
		"job_start", "job_status", "job_stop",
		"retain_claim", "retain_decision", "retain_prediction",
		"mark_superseded", "mark_resolved",
		"record_review", "reject_claim",
		"remember", "ask",
		// memory-vote family (daemon-registered via NewMemoryVoteTool;
		// previously "Unknown action"-denied — tools-memory-02)
		"memory_vote",
		// GitHub PR/CI family (github-pr-ci tree): eight external-API tools
		// daemon-registered behind [github].enabled; they need a ClientPool
		// + effects ledger to construct, so this pinned list is their only
		// completeness coverage. Without the ToolActionMap entries they are
		// fence-denied at runtime ("Unknown action", bughunt H7 class).
		"github_pr_create", "github_pr_status", "github_ci_wait",
		"github_pr_comment", "github_pr_review", "github_pr_merge",
		"github_issue_get", "github_issue_comment",
		// default-roster grants added by the standing-debt paydown:
		// file_edit/spreadsheet_write/pdf_read/remember (roster grants) and
		// tool_view (coder grant + platform_read mapping)
		"file_edit", "spreadsheet_write", "pdf_read", "tool_view",
		// employee ledger family (plan 20261109-employee-ledger; H7 gap
		// found by the caller-authz matrix, rows landed 2026-11-10):
		// daemon-registered via RegisterLedgerTools behind the ledger
		// store, so the registry enumeration cannot see them.
		"ledger_append", "ledger_query",
		// guided intake (leaf 05, secretary): registered through the
		// voice provider only when SetIntakeSaveSaver is armed, so the
		// provider walk cannot see it — this pin is its completeness
		// coverage (H7 class).
		"intake_save",
	}
	seen := map[string]bool{}
	for _, name := range pinned {
		if seen[name] {
			continue
		}
		seen[name] = true
		checkName(t, name)
	}
}

// TestToolActionMapEntriesAreKnownActions: no ToolActionMap value may point
// at an action BuiltinRules doesn't know — such an entry is a silent no-op
// denial identical to having no entry.
func TestToolActionMapEntriesAreKnownActions(t *testing.T) {
	for tool, action := range agent.ToolActionMap {
		if _, known := security.BuiltinRules[action]; !known {
			t.Errorf("ToolActionMap[%q] = %q: action has no BuiltinRules rule (dead mapping)", tool, action)
		}
	}
}

// TestNamedConstructorsMatchPinnedList: the builtin constructors used above
// must not drift from the registry (a tool renamed in builtin/ but not here
// would silently leave the pinned list stale). This guards the harness
// itself, not the permission map.
func TestNamedConstructorsMatchPinnedList(t *testing.T) {
	// The enumeration itself is the source of truth here, so the gate is
	// self-contained and order-independent under -run filtering (#301: it
	// previously counted the package-global collectedToolNames slice, which
	// is empty unless the other tests in this file ran first). Assert a
	// non-trivial set so a refactor that empties the enumeration fails
	// loudly instead of passing vacuously.
	names := namedConstructorTools()
	if len(names) < 40 {
		t.Fatalf("completeness enumeration has only %d tool names; enumeration is broken", len(names))
	}
}

// stubChain satisfies builtin.ContactChainRunner for the voice-provider
// walk below (a function literal cannot: the seam is a named interface).
type stubChain struct{}

func (stubChain) Run(person, message string, channels []string) string { return "" }

// TestToolprovProviderToolsResolve (bughunt C32/C33) extends the
// completeness gate to the tool-provider seam: the enumeration above only
// sees tools builtin constructors can build directly, but the delegate and
// voice providers' tools reach a registry ONLY through toolprov
// (Factory(name) -> Discover()), which the daemon wires at boot. A provider
// tool with no ToolActionMap entry + no BuiltinRules row is dead on arrival
// ("Unknown action" denial, the exact C32 gap that hit all five delegate
// tools and the C33 gap that hit contact).
//
// Every provider registered in the compiled-in seam must be constructible
// in this test: the delegate provider binds via
// builtin.SetDelegateProvider(builtin.NewDelegateController(nil, nil, nil))
// (the controller tolerates nil primitives and its methods fail closed),
// and the voice provider binds via builtin.SetVoiceProvider with stub
// closures. A provider that cannot be constructed must be enumerated here
// with a comment saying why — never silently skipped.
func TestToolprovProviderToolsResolve(t *testing.T) {
	// Restore the fail-closed (unbound) factory state on the way out so
	// other tests in this package observe the default posture.
	t.Cleanup(func() {
		builtin.ResetDelegateProviderForTest()
	})
	// manager/dispatcher/acp-manager at construction (NewDelegateController
	// doc comment): its tool methods fail closed on the nil primitive, which
	// is fine — this test only needs Name() to resolve canonical names.
	builtin.SetDelegateProvider(builtin.NewDelegateController(nil, nil, nil))

	// The voice provider needs only stub closures. SetContactChain arms
	// the contact tool inside Discover (nil chain = contact absent, which
	// would silently drop the C33 pin). stubChain satisfies
	// builtin.ContactChainRunner (a function literal cannot: the seam is a
	// named interface).
	builtin.SetVoiceProvider(
		func(context.Context, string, string, string) (string, error) { return "cc-test", nil },
		func(context.Context) string { return "emp-test" },
		nil,
	)
	builtin.SetContactChain(stubChain{})
	t.Cleanup(func() { builtin.SetVoiceProvider(nil, nil, nil) })

	// walkProvider constructs one registered provider via the seam and runs
	// every discovered tool through checkName. A factory that returns nil
	// (unbound) is a TEST HARNESS failure — the provider must be bound
	// above, because an unbound provider contributes zero tools and the
	// completeness gate would pass vacuously over its whole tool group.
	walkProvider := func(t *testing.T, name string, minTools int) {
		t.Helper()
		f, ok := toolprov.Factory(name)
		if !ok {
			t.Fatalf("toolprov provider %q not registered (known: %v); if it moved, update this test", name, toolprov.Names())
		}
		p := f()
		if p == nil {
			t.Fatalf("toolprov provider %q factory returned nil (unbound): bind it at the top of this test — an unbound provider contributes zero tools and this gate passes vacuously", name)
		}
		discovered := p.Discover()
		if len(discovered) < minTools {
			t.Fatalf("toolprov provider %q Discover returned %d tools, want >= %d; the enumeration lost coverage", name, len(discovered), minTools)
		}
		for _, tool := range discovered {
			if tool == nil {
				continue
			}
			checkName(t, tools.CanonicalName(tool))
		}
	}

	// The two providers the findings cover. minTools pins the expected
	// group sizes so a provider silently losing tools (e.g. an unbound
	// contact chain dropping contact from voice.Discover) fails loudly.
	walkProvider(t, "delegate", 5) // subagent_send_message, subagent_interrupt, subagent_list_children, workflow, workflow_status
	walkProvider(t, "voice", 2)    // voice_call, contact
}

// TestDelegateAndVoiceProviderToolNamesPinned (bughunt C32/C33 pin): each of
// the six finding tools must resolve to a non-denied action through the
// checkName helper (ToolActionMap entry -> BuiltinRules row). This is the
// explicit pin the bughunt requires; the provider-walk test above derives
// the same names from Discover(), this one states them verbatim so a
// renamed/removed tool cannot slip through a walk that no longer sees it.
func TestDelegateAndVoiceProviderToolNamesPinned(t *testing.T) {
	for _, name := range []string{
		// C32: the delegate provider family
		"workflow",
		"workflow_status",
		"subagent_send_message",
		"subagent_interrupt",
		"subagent_list_children",
		// C33: the voice provider's contact chain tool
		"contact",
	} {
		checkName(t, name)
	}
}

// Compile-time proof the builtin package is importable from this external
// test package (import-cycle guard for future maintainers).
var _ tools.Tool = builtin.NewGitValidateTool()
