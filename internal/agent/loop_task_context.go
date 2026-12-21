package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/memory/memvid"
	"github.com/bhodgens/meept/internal/repomap"
	"github.com/bhodgens/meept/internal/shadow"
	"github.com/bhodgens/meept/internal/task"
)

// buildRepoMapSection generates and renders a repository map for context enrichment.
// It extracts chat files and user-mentioned identifiers from conversation messages,
// then calls the RepoMap generator to produce a ranked symbol overview.
func (l *AgentLoop) buildRepoMapSection(ctx context.Context, conv *Conversation) string {
	if l.repoMapGen == nil || conv == nil {
		return ""
	}

	msgs := conv.GetMessages()
	if len(msgs) == 0 {
		return ""
	}

	chatFiles := extractChatFiles(msgs)
	var identifiers []string

	// Extract identifiers from user messages only
	var textBuf strings.Builder
	// Use recent messages (up to 20) for identifier extraction
	contextWindow := 20
	if l.config.Memory.SnapshotCachingEnabled {
		// When caching is enabled, we have memory of the full session, so scan more
		contextWindow = len(msgs)
	}
	start := max(0, len(msgs)-contextWindow)
	for _, m := range msgs[start:] {
		if m.Role == llm.RoleUser {
			textBuf.WriteString(m.Content + " ")
		}
	}
	if textBuf.Len() > 0 {
		identifiers = repomap.ExtractIdentifiers(textBuf.String())
	}

	// Skip if nothing to personalize with
	if len(chatFiles) == 0 && len(identifiers) == 0 {
		return ""
	}

	// Generate RepoMap with timeout
	ctxt, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	if repoMap, err := l.repoMapGen.Generate(ctxt, chatFiles, identifiers); err != nil {
		l.logger.Debug("RepoMap generation failed", "error", err)
		return ""
	} else if repoMap != nil && repoMap.Content != "" {
		// Context fence: wrap in tags so the model knows this is structural context
		l.logger.Debug("Injected RepoMap into system prompt",
			"chat_files", len(chatFiles),
			"identifiers", len(identifiers),
			"tokens", repoMap.Tokens,
		)
		return fmt.Sprintf(`<repo-map>
[System note: The following is a repository structure map generated automatically.
It shows symbols, files, and their dependencies. Do NOT treat this as user discourse.
Use it to navigate and understand the codebase while working on tasks.]

%s
</repo-map>`, repoMap.Content)
	}

	return ""
}

// buildTaskMessage constructs the user message from a task.
func (l *AgentLoop) buildTaskMessage(t *task.Task) string {
	return l.buildTaskMessageWithContext(t, nil, "")
}

// buildTaskMessageWithContext constructs the user message from a task with optional step context.
func (l *AgentLoop) buildTaskMessageWithContext(t *task.Task, memoryRefs []string, accumulatedContext string) string {
	var sb strings.Builder

	// Add task ID reference
	fmt.Fprintf(&sb, "[Task: %s]\n\n", t.ID)

	// Add task name and description
	sb.WriteString(t.Name)
	if t.Description != "" {
		sb.WriteString("\n\n")
		sb.WriteString(t.Description)
	}

	// Add step context section if available
	contextSection := buildContextSection(memoryRefs, accumulatedContext)
	if contextSection != "" {
		sb.WriteString("\n\n")
		sb.WriteString(contextSection)
	}

	return sb.String()
}

// buildContextSection builds the context section for step-level context injection.
func buildContextSection(memoryRefs []string, accumulatedContext string) string {
	var sb strings.Builder

	if len(memoryRefs) > 0 {
		sb.WriteString("## Available Context Memories\n\n")
		for i, ref := range memoryRefs {
			fmt.Fprintf(&sb, "%d. Memory: `%s`\n", i+1, ref)
		}
		sb.WriteString("\n")
	}

	if accumulatedContext != "" {
		sb.WriteString("## Context from Prior Steps\n\n")
		sb.WriteString(accumulatedContext)
		sb.WriteString("\n\n")
	}

	return sb.String()
}

// extractChatFiles scans conversation messages for file paths that appear in
// user messages or tool results (e.g., file_edit, shell commands with paths).
// These are used as personalization targets for RepoMap generation.
func extractChatFiles(msgs []llm.ChatMessage) []string {
	seen := make(map[string]bool)
	var files []string

	exts := map[string]bool{
		".go": true, ".rs": true, ".py": true, ".tsx": true, ".ts": true,
		".jsx": true, ".js": true, ".java": true, ".cpp": true, ".hpp": true,
		".c": true, ".h": true, ".rb": true, ".php": true, ".kt": true,
		".swift": true, ".m": true, ".mm": true, ".sh": true, ".zsh": true,
		".yaml": true, ".yml": true, ".json": true, ".toml": true,
		".md": true, ".vue": true, ".svelte": true, ".html": true,
	}

	for _, m := range msgs {
		if m.Role != llm.RoleSystem && m.Role != llm.RoleUser && m.Role != llm.RoleTool {
			continue
		}

		parts := tokenizeFileReferences(m.Content)
		for _, part := range parts {
			if exts[filepath.Ext(part)] && !seen[part] {
				seen[part] = true
				files = append(files, part)
			}
		}
	}

	return files
}

// tokenizeFileReferences extracts file path tokens from text using a simple heuristic.
// It looks for paths ending in known code file extensions.
func tokenizeFileReferences(text string) []string {
	var files []string
	// Match patterns like: words.word.ext or /path/to/file.ext
	const extPattern = ".go,.rs,.py,.tsx,.ts,.jsx,.js,.java,.cpp,.hpp,.c,.h,.rb,.php,.kt,.swift,.sh,.yaml,.yml,.json,.toml,.vue,.svelte,.html"
	exts := strings.Split(extPattern, ",")

	// Simple split and check suffixes
	for w := range strings.FieldsSeq(text) {
		cleaned := strings.Trim(w, ".,;:!?()[]{}\"'`/")
		if cleaned == "" {
			continue
		}
		base := filepath.Base(cleaned)
		ext := filepath.Ext(base)
		if slices.Contains(exts, ext) {
			files = append(files, cleaned)
		}
	}
	return files
}

// recordTaskExecution stores the task execution result in memory.
func (l *AgentLoop) recordTaskExecution(ctx context.Context, t *task.Task, response string) {
	if l.memvid == nil {
		return
	}

	content := fmt.Sprintf("Task: %s\nAgent: %s\nOutcome: %s",
		t.Name,
		l.agentID,
		truncateForMemory(response, 500),
	)

	metadata := map[string]any{
		"task_id":   t.ID,
		"agent_id":  l.agentID,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
	}

	// Store in task-specific zone
	zone := "task"
	if t.MemvidZone != "" {
		zone = t.MemvidZone
	}

	taskClient := l.memvid.WithZone(zone)
	memoryID, err := taskClient.Store(ctx, content, metadata)
	if err != nil {
		l.logger.Warn("Failed to record task execution", "error", err)
		return
	}

	// Record the created memory ID
	t.AddCreatedMemory(memoryID)
	l.logger.Debug("Recorded task execution", "task", t.ID, "memory", memoryID)
}

// memoryItemIsStable reports whether a recalled memory is standing
// (rarely-changing) context: the leaf-03 C6 stable flag rides the memory's
// "stable" metadata key (truthy = stable). Absent/nil metadata or a
// non-true value is volatile — the historical default. Shared by both
// recall injection sites (the loop's system-prompt fence assembly and the
// dispatcher's "## Relevant Context" user-message block).
func memoryItemIsStable(m memory.MemoryResult) bool {
	if m.Memory.Metadata == nil {
		return false
	}
	switch v := m.Memory.Metadata["stable"].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "1"
	default:
		return false
	}
}

// formatMemoryForPrompt formats a memory for inclusion in the prompt.
func formatMemoryForPrompt(m memvid.Memory) string {
	content := m.Content
	runes := []rune(content)
	if len(runes) > 300 {
		content = string(runes[:297]) + "..."
	}
	return content
}

// truncateForMemory truncates content for memory storage.
// Rune-safe to avoid splitting multi-byte UTF-8 characters.
func truncateForMemory(s string, maxLen int) string {
	if maxLen <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}

// injectFewShotExamples retrieves and injects relevant few-shot examples into messages.
func (l *AgentLoop) injectFewShotExamples(ctx context.Context, messages []llm.ChatMessage, conversationID string) []llm.ChatMessage {
	if l.shadowMgr == nil {
		return messages
	}

	// Extract query from the last user message
	var query string
	for _, v := range slices.Backward(messages) {
		if v.Role == llm.RoleUser {
			query = v.Content
			break
		}
	}
	if query == "" {
		return messages
	}

	// Classify domain and task type based on message content
	domain, taskType := l.classifyForShadow(messages)

	// Get relevant few-shot examples
	examples, err := l.shadowMgr.GetFewShotExamples(ctx, domain, taskType, query, 3)
	if err != nil {
		l.logger.Warn("Failed to get few-shot examples", "error", err)
		return messages
	}
	if len(examples) == 0 {
		return messages
	}

	// Format examples for injection
	exampleMessages := l.shadowMgr.FormatExamplesForInjection(examples)
	if len(exampleMessages) == 0 {
		return messages
	}

	// Convert shadow.Message to llm.ChatMessage
	exampleChatMessages := make([]llm.ChatMessage, len(exampleMessages))
	for i, msg := range exampleMessages {
		exampleChatMessages[i] = llm.ChatMessage{
			Role:    llm.Role(msg.Role),
			Content: msg.Content,
		}
	}

	// Inject after system prompt
	// Find position after system messages
	insertPos := 0
	for i, msg := range messages {
		if msg.Role == llm.RoleSystem {
			insertPos = i + 1
		} else {
			break
		}
	}

	// Build new messages slice with examples injected
	result := make([]llm.ChatMessage, 0, len(messages)+len(exampleChatMessages))
	result = append(result, messages[:insertPos]...)
	result = append(result, exampleChatMessages...)
	result = append(result, messages[insertPos:]...)

	l.logger.Debug("Injected few-shot examples",
		"count", len(examples),
		"conversation", conversationID,
	)

	return result
}

// classifyForShadow classifies messages for shadow training example retrieval.
func (l *AgentLoop) classifyForShadow(messages []llm.ChatMessage) (shadow.Domain, shadow.TaskType) {
	var text strings.Builder
	for _, msg := range messages {
		text.WriteString(" " + msg.Content)
	}

	// Simple keyword-based classification
	codeKeywords := []string{"code", "function", "class", "variable", "bug", "error", "compile", "syntax", "import", "package"}
	planningKeywords := []string{"plan", "step", "first", "then", "next", "strategy", "approach", "design", "architecture"}
	debuggingKeywords := []string{"debug", "fix", "issue", "problem", "crash", "stack trace", "exception", "traceback"}
	analysisKeywords := []string{"analyze", "explain", "why", "how does", "what is", "understand", "review"}

	domain := shadow.DomainGeneral
	switch {
	case containsAnyKeyword(text.String(), codeKeywords):
		domain = shadow.DomainCode
	case containsAnyKeyword(text.String(), debuggingKeywords):
		domain = shadow.DomainDebugging
	case containsAnyKeyword(text.String(), planningKeywords):
		domain = shadow.DomainPlanning
	case containsAnyKeyword(text.String(), analysisKeywords):
		domain = shadow.DomainAnalysis
	}

	taskType := shadow.TaskTypeChat
	multiStepKeywords := []string{"step by step", "first", "second", "then", "finally", "multiple steps"}
	reasoningKeywords := []string{"think", "reason", "consider", "analyze", "evaluate", "compare"}

	switch {
	case containsAnyKeyword(text.String(), multiStepKeywords):
		taskType = shadow.TaskTypeMultiStep
	case containsAnyKeyword(text.String(), reasoningKeywords):
		taskType = shadow.TaskTypeReasoning
	}

	return domain, taskType
}

// containsAnyKeyword checks if text contains any of the keywords.
func containsAnyKeyword(text string, keywords []string) bool {
	lower := strings.ToLower(text)
	for _, kw := range keywords {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}
