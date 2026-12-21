package agent

import (
	"context"
	"strings"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/memory/memvid"
	"github.com/bhodgens/meept/internal/task"
)

// memoryRecallItem is one recalled memory rendered for prompt injection,
// carrying the leaf-03 C6 stable flag (metadata "stable" truthy = standing
// context that renders in the cacheable "Memory (standing)" section) and the
// leaf-04 C5 telemetry identity: the memory's id + salient tokens so the
// turn-terminal capture can write the recall_outcomes.jsonl row. Items
// assembled without an id (legacy/seam paths) carry an empty id and
// contribute NO outcome row (conservative: an unidentifiable injection is
// not measurable).
type memoryRecallItem struct {
	text   string
	stable bool
	id     string
	query  string
}

// buildMemoryContext fetches and formats memory context for the task.
// Every recall branch passes the C2 scope filter (leaf 03-agent-recall-
// wiring T2): the loop's resolved B1 tuple (agent MemoryMaxScope + the
// session's bound project + multiuser identity) scopes inherited memories,
// explicit refs, and the auto-search identically. An unbound session under
// a project max recalls NOTHING project-scoped (global + own-user rows
// stay recallable) — never a daemon-CWD fallback.
func (l *AgentLoop) buildMemoryContext(ctx context.Context, t *task.Task) []memoryRecallItem {
	var items []memoryRecallItem
	add := func(m memvid.Memory) {
		items = append(items, memoryRecallItem{
			text:   formatMemoryForPrompt(m),
			stable: memoryItemIsStable(memory.MemoryResult{Memory: memory.Memory{Metadata: m.Metadata}}),
			// Leaf 04 C5: identity for the recall-outcome row.
			id:    m.ID,
			query: t.ContextQuery,
		})
	}
	// Scope filter for THIS loop's session (T2): applied to every fetched
	// slice below via memory.FilterResults — the committed C2 predicate.
	// bughunt 2026-11-07 agent-fixes F-D: fold through memoryScopeOptions
	// (the same helper dispatcher_scope.go and the tool lane use), NOT the
	// verbatim MaxScope. A declared-global chief-of-staff maps to the USER
	// purview there; passing ScopeGlobal verbatim made the C2 predicate
	// hide every project/user row from prompt-injected recall — the exact
	// contradiction f5eb3e03 closed on the tool lane, reopened here on the
	// loop lane (three-site rule, scope_wiring.go:11-13).
	scopeOpts := l.recallScopeOptions()
	addScoped := func(mems []memvid.Memory) {
		for _, m := range mems {
			res := memory.FilterResults([]memory.MemoryResult{memory.MemoryToResult(memory.Memory{
				ID:       m.ID,
				Content:  m.Content,
				Metadata: m.Metadata,
			})}, scopeOpts...)
			if len(res) > 0 {
				add(m)
			}
		}
	}

	// Fetch inherited memories from parent task
	if l.memvid != nil && l.taskStore != nil && t.InheritedFrom != "" {
		parentTask, err := l.taskStore.GetByID(t.InheritedFrom)
		if err != nil {
			l.logger.Warn("Failed to fetch parent task", "parent", t.InheritedFrom, "error", err)
		} else if parentTask != nil && len(parentTask.CreatedMemories) > 0 {
			inherited, err := l.memvid.GetByIDs(ctx, parentTask.CreatedMemories)
			if err != nil {
				l.logger.Warn("Failed to fetch inherited memories", "error", err)
			} else {
				addScoped(inherited)
			}
		}
	}

	// Fetch explicit memory refs
	if l.memvid != nil && len(t.MemoryRefs) > 0 {
		memories, err := l.memvid.GetByIDs(ctx, t.MemoryRefs)
		if err != nil {
			l.logger.Warn("Failed to fetch memory refs", "error", err)
		} else {
			addScoped(memories)
		}
	}

	// Auto-search additional context
	if l.memvid != nil && t.HasContextQuery() {
		results, err := l.memvid.Search(ctx, t.ContextQuery, 5)
		if err != nil {
			l.logger.Warn("Failed to search memory context", "error", err)
		} else {
			for _, r := range results {
				addScoped([]memvid.Memory{r.Memory})
			}
		}
	}

	return items
}

// injectProjectContext adds artifact context (CLAUDE.md, .claude/ skills/agents),
// project metadata (name, path, git branch, dirty status), and AGENTS.md
// conventions to the prompt builder. Shared by all system prompt builders to
// ensure no code path omits project context when a working directory is set.
func (l *AgentLoop) injectProjectContext(builder *PromptBuilder) {
	workingDir := l.GetWorkingDir()
	ctx := context.Background()

	// Add Claude artifact context (CLAUDE.md, .claude/ skills/agents)
	if l.artifactManager != nil && workingDir != "" {
		// Context assembler (leaf 03, T5): the ENABLED path calls the
		// budgeted builder with Allocation.SystemDynamicDocs so a huge
		// CLAUDE.md can no longer eat the window. Issue #193 increment 2:
		// the seam-DISABLED path no longer dumps CLAUDE.md verbatim either
		// — it routes through the same budgeted builder with the
		// DefaultDocBudgetTokens fallback. AgentConfig
		// .ArtifactContextWholeDoc restores the unbounded
		// BuildFullArtifactContext byte-for-byte as the escape hatch
		// (caller rewiring contract: BuildFullArtifactContext itself is
		// unchanged).
		var artifactCtx string
		if docBudget, enabled := l.docBudgetViaSeam(ctx); enabled {
			var truncated bool
			artifactCtx, truncated = l.artifactManager.BuildFullArtifactContextBudgeted(
				"", workingDir, docBudget, nil)
			if truncated {
				l.logger.Debug("artifact context truncated to doc budget",
					"working_dir", workingDir,
					"doc_budget_tokens", docBudget,
				)
			}
		} else if l.config.ArtifactContextWholeDoc {
			artifactCtx = l.artifactManager.BuildFullArtifactContext("", workingDir)
		} else {
			var truncated bool
			artifactCtx, truncated = l.artifactManager.BuildFullArtifactContextBudgeted(
				"", workingDir, 0, nil)
			if truncated {
				l.logger.Debug("artifact context truncated to default doc budget",
					"working_dir", workingDir,
					"doc_budget_tokens", DefaultDocBudgetTokens,
				)
			}
		}
		if artifactCtx != "" {
			l.logger.Debug("artifact context loaded",
				"working_dir", workingDir,
				"size", len(artifactCtx),
			)
			// Telemetry taxonomy (#193 increment 2): classified
			// "artifact-context" (the CLAUDE.md/README lane) so its
			// bounded size is aggregable across turns regardless of
			// assembly position.
			builder.AddSectionWithKind("Artifact Context", artifactCtx, "artifact-context")
		} else {
			l.logger.Debug("no artifact context found", "working_dir", workingDir)
		}
	}

	// Inject current project metadata (name, path, git branch, dirty status) so
	// the agent always knows what project it is working in. Skipped when no
	// working directory is bound.
	if name, dir, branch, dirty, lang, ok := l.resolveProjectInfo(workingDir); ok {
		l.logger.Debug("project info resolved",
			"name", name, "dir", dir, "branch", branch,
			"dirty", dirty, "language", lang,
		)
		builder.WithProjectInfo(name, dir, branch, lang, dirty)
	} else {
		l.logger.Debug("project info not resolved", "working_dir", workingDir)
	}

	// Load AGENTS.md context for project conventions and symbol references.
	// Issue #193: chain-scoped (root -> workingDir ancestors only) and routed
	// through the builder's dedicated agents-context component (Stable:false,
	// so the cacheable stable prefix never moves) instead of a generic custom
	// section — the section is named "agents-context" in telemetry.
	if workingDir != "" {
		agentsCtx := l.loadAgentsContext(workingDir)
		if agentsCtx != "" {
			builder.WithAgentsContext(agentsCtx)
		}
	}
}

// memoryBudgetTruncatedMarker is appended to the memory context when the
// token budget dropped any item (observability: the model and logs can see
// the context is incomplete).
const memoryBudgetTruncatedMarker = "\n\n...[memory truncated due to token budget]..."

// EnforceMemoryItemBudget drops WHOLE lowest-ranked items from a relevance-
// ordered item list (last item first) until the estimated token count of
// the joined context fits maxTokens. Items that fit are never touched, and
// the relevance order of kept items is preserved. When anything was dropped the
// "...[memory truncated due to token budget]..." marker is appended so the
// incompleteness stays observable.
//
// If a SINGLE item alone exceeds the budget, that item (the top-ranked
// one) is kept on its own — truncated via its own 300-rune per-item
// truncation upstream — and every lower-ranked item is dropped, rather than
// emptying the context entirely; the marker is appended.
//
// The optional estimate overrides the heuristic token counter (the
// context assembler's seam passes the serving model's tokenizer so the
// budget and the content are counted by the SAME counter; leaf 03 T3).
// A nil estimate keeps the historical heuristic byte-identically.
func EnforceMemoryItemBudget(items []string, maxTokens int, estimate ...func(string) int) []string {
	if maxTokens <= 0 || len(items) == 0 {
		return items
	}

	join := func(parts []string) string { return strings.Join(parts, "\n") }
	estimateFn := llm.EstimateTokenCountHeuristic
	if len(estimate) > 0 && estimate[0] != nil {
		estimateFn = estimate[0]
	}

	if estimateFn(join(items)) <= maxTokens {
		return items // everything fits; nothing dropped
	}

	// Greedy keep in relevance order: walk from the top-ranked item and stop
	// at the first item that no longer fits. Everything after it is dropped
	// whole. Prefix +1 accounts for the "\n" separator after each item.
	kept := 0
	running := 0
	for i, item := range items {
		next := running + estimateFn(item)
		if i > 0 {
			next++ // "\n" separator
		}
		if next > maxTokens {
			break
		}
		running = next
		kept++
	}

	if kept == 0 {
		// The top-ranked item ALONE exceeds the budget: keep only that one
		// item (its 300-rune per-item truncation upstream is the item-shaped
		// last resort) rather than dropping everything and emptying the
		// context — but NEVER keep the items that did not fit. Appending
		// items... here would bypass the budget wholesale while the marker
		// still claimed truncation (bughunt M6). The marker keeps the
		// over-budget state observable. len(items) >= 1 is guaranteed: the
		// empty list returned above.
		result := make([]string, 0, 2)
		result = append(result, items[0])
		result = append(result, memoryBudgetTruncatedMarker)
		return result
	}

	result := make([]string, kept, kept+1)
	copy(result, items[:kept])
	result = append(result, memoryBudgetTruncatedMarker)
	return result
}

// SplitMemoryItems splits an assembled memory context string back into its
// structured items. A new item starts at each line beginning with the "- "
// bullet written by RunWithTask; continuation lines (multi-line memory
// content, the budget marker) stay attached to the preceding item so a
// whole-item drop never orphans them.
func SplitMemoryItems(context string) []string {
	lines := strings.Split(context, "\n")
	var items []string
	var current []string
	flush := func() {
		if len(current) > 0 {
			items = append(items, strings.Join(current, "\n"))
			current = current[:0]
		}
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "- ") && len(current) > 0 {
			flush()
		}
		current = append(current, line)
	}
	flush()
	return items
}
