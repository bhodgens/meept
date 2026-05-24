// internal/configui/sections_session.go
package configui

import "github.com/bhodgens/meept/internal/config"

func buildSessionFields() []Field {
	cfg, _ := config.LoadDefault()
	s := &cfg.Session
	return []Field{
		NewToggleField("persistence", "persistence", s.Persistence),
		NewToggleField("branching", "branching", s.Branching),
		NewNumberField("max_branches", "max branches", s.MaxBranches),
		NewSelectField("auto_fork", "auto fork", s.AutoFork, []string{"never", "ask", "always"}),
		NewNumberField("restore_message_limit", "restore message limit", s.RestoreMessageLimit),
	}
}
