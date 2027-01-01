package rpc

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/internal/skills"
	"github.com/bhodgens/meept/internal/skills/lifecycle"
	"github.com/bhodgens/meept/internal/strictjson"
)

// ---- param + response DTOs (rpc.skills strictjson seam) --------------------

type skillsNameParams struct {
	Name string `json:"name"`
}

type skillsExecuteParams struct {
	Name  string `json:"name"`
	Input string `json:"input"`
}

type skillsRestoreParams struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
}

type skillsListEntry struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Requires    []string `json:"requires"`
	Path        string   `json:"path"`
	Priority    int      `json:"priority"`
	RiskLevel   string   `json:"risk_level"`
}

type skillsListResult struct {
	Skills []skillsListEntry `json:"skills"`
	Count  int               `json:"count"`
}

type skillsGetResult struct {
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	Tags          []string `json:"tags"`
	Requires      []string `json:"requires"`
	Examples      []string `json:"examples"`
	Body          string   `json:"body"`
	Path          string   `json:"path"`
	Priority      int      `json:"priority"`
	AllowedTools  []string `json:"allowed_tools"`
	RiskLevel     string   `json:"risk_level"`
	MaxIterations int      `json:"max_iterations"`
}

type skillsExecuteResult struct {
	Content          string `json:"content"`
	Model            string `json:"model"`
	PromptTokens     int    `json:"prompt_tokens"`
	CompletionTokens int    `json:"completion_tokens"`
	TotalTokens      int    `json:"total_tokens"`
}

type skillsStatsResult struct {
	Stats map[string]*lifecycle.UsageStats `json:"stats"`
	Count int                              `json:"count"`
}

type skillsArchiveResult struct {
	Archived bool   `json:"archived"`
	Name     string `json:"name"`
}

// skillsRestoreResult: version rides only the version-restore answer
// (the archive-restore path leaves it zero and the key absent).
type skillsRestoreResult struct {
	Restored bool   `json:"restored"`
	Name     string `json:"name"`
	Version  int    `json:"version,omitempty"`
}

type skillsHistoryResult struct {
	Name    string                   `json:"name"`
	Entries []lifecycle.VersionEntry `json:"entries"`
	Count   int                      `json:"count"`
}

type skillsEvolveResult struct {
	Refined  int                           `json:"refined"`
	Promoted int                           `json:"promoted"`
	Pruned   int                           `json:"pruned"`
	Gaps     int                           `json:"gaps"`
	Skipped  int                           `json:"skipped"`
	Rejected int                           `json:"rejected"`
	Planned  int                           `json:"planned"`
	Details  []lifecycle.EvolutionProposal `json:"details"`
}

type skillsGapsResult struct {
	Gaps  []lifecycle.LowMatchQuery `json:"gaps"`
	Count int                       `json:"count"`
}

// decodeSkillsParams decodes params under the rpc.skills strictjson policy
// (Warn by default: unknown keys ignored and logged; Strict rejects them).
func decodeSkillsParams(params json.RawMessage, dst any) error {
	if _, err := strictjson.Decode(params, dst, strictjson.Policy("rpc.skills")); err != nil {
		return fmt.Errorf("invalid parameters: %w", err)
	}
	return nil
}

// RegisterDirectHandlers registers skill handlers directly on the RPC server.
// This is an alternative to using the message bus for skills operations.
// The tracker, writer, versioner, and evolver parameters enable skills.stats,
// skills.archive, skills.restore (archive un-move OR version restore),
// skills.history, and skills.evolve. They may be nil (those handlers return an error).
func RegisterSkillsHandlers(server *Server, registry *skills.Registry, executor *skills.Executor, tracker lifecycle.UsageTracker, writer *lifecycle.Writer, versioner *lifecycle.Versioner, evolver *lifecycle.Evolver) {
	// skills.list - list all available skills
	server.RegisterHandler("skills.list", func(ctx context.Context, params json.RawMessage) (any, error) {
		if registry == nil {
			return nil, fmt.Errorf("skill registry not configured")
		}

		skillsList := registry.List()
		skillsData := make([]skillsListEntry, len(skillsList))
		for i, s := range skillsList {
			skillsData[i] = skillsListEntry{
				Name:        s.Name,
				Description: s.Description,
				Tags:        s.Tags,
				Requires:    s.Requires,
				Path:        s.Path,
				Priority:    s.Priority,
				RiskLevel:   s.RiskLevel,
			}
		}

		return skillsListResult{
			Skills: skillsData,
			Count:  len(skillsData),
		}, nil
	})

	// skills.get - get skill details by name
	server.RegisterHandler("skills.get", func(ctx context.Context, params json.RawMessage) (any, error) {
		var p skillsNameParams
		if err := decodeSkillsParams(params, &p); err != nil {
			return nil, err
		}

		if registry == nil {
			return nil, fmt.Errorf("skill registry not configured")
		}

		skill := registry.Get(p.Name)
		if skill == nil {
			return nil, fmt.Errorf("skill not found: %s", p.Name)
		}

		return skillsGetResult{
			Name:          skill.Name,
			Description:   skill.Description,
			Tags:          skill.Tags,
			Requires:      skill.Requires,
			Examples:      skill.Examples,
			Body:          skill.Body,
			Path:          skill.Path,
			Priority:      skill.Priority,
			AllowedTools:  skill.AllowedTools,
			RiskLevel:     skill.RiskLevel,
			MaxIterations: skill.MaxIterations,
		}, nil
	})

	// skills.execute - execute a skill
	server.RegisterHandler("skills.execute", func(ctx context.Context, params json.RawMessage) (any, error) {
		var p skillsExecuteParams
		if err := decodeSkillsParams(params, &p); err != nil {
			return nil, err
		}

		if registry == nil {
			return nil, fmt.Errorf("skill registry not configured")
		}

		if executor == nil {
			return nil, fmt.Errorf("skill executor not configured")
		}

		skill := registry.Get(p.Name)
		if skill == nil {
			return nil, fmt.Errorf("skill not found: %s", p.Name)
		}

		// Execute the skill
		result, err := executor.Execute(ctx, skill, p.Input)
		if err != nil {
			return nil, fmt.Errorf("skill execution failed: %w", err)
		}

		return skillsExecuteResult{
			Content:          result.Content,
			Model:            result.Model,
			PromptTokens:     result.PromptTokens,
			CompletionTokens: result.CompletionTokens,
			TotalTokens:      result.TotalTokens,
		}, nil
	})

	// skills.stats - get usage statistics for one or all skills
	server.RegisterHandler("skills.stats", func(ctx context.Context, params json.RawMessage) (any, error) {
		if tracker == nil {
			return nil, fmt.Errorf("skill usage tracker not configured")
		}

		var p skillsNameParams
		if len(params) > 0 {
			if err := decodeSkillsParams(params, &p); err != nil {
				return nil, err
			}
		}

		if p.Name != "" {
			stats, err := tracker.GetStats(p.Name)
			if err != nil {
				return nil, fmt.Errorf("failed to get stats: %w", err)
			}
			return stats, nil
		}

		// Return all stats.
		all, err := tracker.GetAllStats()
		if err != nil {
			return nil, fmt.Errorf("failed to get all stats: %w", err)
		}
		return skillsStatsResult{
			Stats: all,
			Count: len(all),
		}, nil
	})

	// skills.archive - archive a skill (move to archived dir, unregister)
	server.RegisterHandler("skills.archive", func(ctx context.Context, params json.RawMessage) (any, error) {
		if writer == nil {
			return nil, fmt.Errorf("skill writer not configured")
		}

		var p skillsNameParams
		if err := decodeSkillsParams(params, &p); err != nil {
			return nil, err
		}
		if p.Name == "" {
			return nil, fmt.Errorf("skill name is required")
		}

		if err := writer.ArchiveSkill(p.Name); err != nil {
			return nil, fmt.Errorf("failed to archive skill: %w", err)
		}

		return skillsArchiveResult{
			Archived: true,
			Name:     p.Name,
		}, nil
	})

	// skills.restore - restore an archived skill (move back, re-register) or
	// restore a prior version (when version > 0).
	server.RegisterHandler("skills.restore", func(ctx context.Context, params json.RawMessage) (any, error) {
		var p skillsRestoreParams
		if err := decodeSkillsParams(params, &p); err != nil {
			return nil, err
		}
		if p.Name == "" {
			return nil, fmt.Errorf("skill name is required")
		}

		// Version-restore path: revert SKILL.md from the version bundle.
		if p.Version > 0 {
			if versioner == nil {
				return nil, fmt.Errorf("skill versioner not configured")
			}
			if err := versioner.Restore(p.Name, p.Version); err != nil {
				return nil, fmt.Errorf("failed to restore skill version: %w", err)
			}
			return skillsRestoreResult{
				Restored: true,
				Name:     p.Name,
				Version:  p.Version,
			}, nil
		}

		// Archive-restore path (default): move from archived dir back to live.
		if writer == nil {
			return nil, fmt.Errorf("skill writer not configured")
		}
		if err := writer.RestoreSkill(p.Name); err != nil {
			return nil, fmt.Errorf("failed to restore skill: %w", err)
		}
		return skillsRestoreResult{
			Restored: true,
			Name:     p.Name,
		}, nil
	})

	// skills.history - list version history for a skill
	server.RegisterHandler("skills.history", func(ctx context.Context, params json.RawMessage) (any, error) {
		if versioner == nil {
			return nil, fmt.Errorf("skill versioner not configured")
		}

		var p skillsNameParams
		if err := decodeSkillsParams(params, &p); err != nil {
			return nil, err
		}
		if p.Name == "" {
			return nil, fmt.Errorf("skill name is required")
		}

		entries, err := versioner.History(p.Name)
		if err != nil {
			return nil, fmt.Errorf("failed to get skill history: %w", err)
		}

		return skillsHistoryResult{
			Name:    p.Name,
			Entries: entries,
			Count:   len(entries),
		}, nil
	})

	// skills.evolve - manually trigger an evolver cycle.
	// Runs one full cycle (refine + promote + prune) synchronously and returns
	// the EvolutionReport. The evolver respects its configured AutoApply flag:
	// when false, proposals are emitted as plans (if a plan manager is wired)
	// rather than applied directly.
	server.RegisterHandler("skills.evolve", func(ctx context.Context, params json.RawMessage) (any, error) {
		if evolver == nil {
			return nil, fmt.Errorf("skill evolver not configured")
		}

		report, err := evolver.RunCycle(ctx)
		if err != nil {
			return nil, fmt.Errorf("evolution cycle failed: %w", err)
		}

		return skillsEvolveResult{
			Refined:  report.Refined,
			Promoted: report.Promoted,
			Pruned:   report.Pruned,
			Gaps:     report.Gaps,
			Skipped:  report.Skipped,
			Rejected: report.Rejected,
			Planned:  report.Planned,
			Details:  report.Details,
		}, nil
	})

	// skills.gaps - show low-match queries (coverage gaps).
	// Returns queries that recurred without matching any existing skill above
	// threshold, ranked by descending count. Used to identify what new skills
	// should be created.
	server.RegisterHandler("skills.gaps", func(ctx context.Context, params json.RawMessage) (any, error) {
		if tracker == nil {
			return nil, fmt.Errorf("skill usage tracker not configured")
		}

		gaps, err := tracker.GetLowMatchQueries(ctx, 0.5, 50)
		if err != nil {
			return nil, fmt.Errorf("failed to get low-match queries: %w", err)
		}

		return skillsGapsResult{
			Gaps:  gaps,
			Count: len(gaps),
		}, nil
	})
}
