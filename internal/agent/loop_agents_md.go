package agent

import (
	"fmt"
	"strings"

	"github.com/bhodgens/meept/internal/project"
	"github.com/bhodgens/meept/pkg/id"
)

// loadAgentsContext loads AGENTS.md project-convention context scoped to the
// session's working directory (issue #193): the root -> workingDir ancestor
// chain only, NOT a whole-tree walk. Deep-package invariant docs in sibling or
// sub-directories no longer ride the ambient prompt of a session working
// elsewhere; the project-root conventions and every directory on the chain to
// cwd still do. The joined output is capped at maxAgentsContextBytes,
// matching the ArtifactManager.LoadAgentsContext precedent.
// Returns empty string if no context found.
func (l *AgentLoop) loadAgentsContext(workingDir string) string {
	if workingDir == "" {
		return ""
	}

	// Escape hatch (opt-in): the pre-#193 whole-tree walk, for audits that
	// need every package's invariant doc on every turn. Keeps
	// project.LoadAllAgentsMD wired on a production path.
	if l.config.AgentsContextWholeTree {
		return joinAgentsMD(project.LoadAllAgentsMD(workingDir))
	}

	// Resolve the project root once (git toplevel walk-up, cheap stat loop).
	// Without a real repo marker FindProjectRoot returns workingDir itself,
	// which degrades safely to "root file + ancestors within cwd".
	projectRoot := project.FindProjectRoot(workingDir)
	agentsFiles, err := project.LoadAgentsMDChain(projectRoot, workingDir)
	return joinAgentsMD(agentsFiles, err)
}

// joinAgentsMD renders loaded AGENTS.md files root-to-leaf under the shared
// 8KB ambient cap (maxAgentsContextBytes, ArtifactManager.LoadAgentsContext
// precedent).
func joinAgentsMD(agentsFiles []project.AgentsMD, err error) string {
	if err != nil || len(agentsFiles) == 0 {
		return ""
	}

	var sb strings.Builder
	for _, af := range agentsFiles {
		if af.RelPath == "" {
			sb.WriteString("# AGENTS.md (project root)\n\n")
		} else {
			fmt.Fprintf(&sb, "# AGENTS.md (%s)\n\n", af.RelPath)
		}
		sb.WriteString(af.Content)
		sb.WriteString("\n\n")
	}
	result := sb.String()
	if len(result) > maxAgentsContextBytes {
		result = truncateAtNewline(result, maxAgentsContextBytes)
		result += "\n\n[... AGENTS.md context truncated at 8KB ...]"
	}
	return result
}

// skillDiscoveryThreshold returns the configured skill discovery confidence threshold.
func (l *AgentLoop) skillDiscoveryThreshold() float64 {
	if l.config.SkillDiscoveryThreshold > 0 {
		return l.config.SkillDiscoveryThreshold
	}
	return 0.5 // default
}

// generateConversationID creates a new conversation ID.
func generateConversationID() string {
	return id.Generate("conv-")
}
