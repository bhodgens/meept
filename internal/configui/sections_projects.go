// internal/configui/sections_projects.go
package configui

import ()

func buildProjectsFields() []Field {
	cfg := loadMainConfigOrFallback()
	s := &cfg.Projects
	return []Field{
		NewToggleField("enabled", "enabled", s.Enabled),
		NewTextField("base_dir", "base dir", s.BaseDir),
		NewTextField("default_branch", "default branch", s.DefaultBranch),
		// worktree_isolation_threshold is DEPRECATED (worktree-hygiene
		// plan): the key stays parseable but has no effect; the hygiene
		// block is its successor. No editable field — surfacing a dead
		// knob invites writes config load only Warns about.
	}
}
