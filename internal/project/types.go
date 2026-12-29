package project

import (
	"strings"
	"time"
)

type Mode string

const (
	ModeGit   Mode = "git"
	ModeLocal Mode = "local"
)

type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Mode      Mode   `json:"mode"`
	GitURL    string `json:"git_url,omitempty"`
	Branch    string `json:"branch"`
	LocalPath string `json:"local_path"`
	// GitRoot is the absolute repo root: == LocalPath unless LocalPath is a
	// subdirectory of the repository.
	GitRoot   string    `json:"git_root,omitempty"`
	Status    string    `json:"status"` // "active", "archived", "error"
	LastSync  time.Time `json:"last_sync,omitzero"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// NormalizeGitURL canonicalises a git URL/path for identity comparison:
// surrounding whitespace is trimmed, trailing slashes and a trailing ".git"
// suffix are stripped, and the scheme and host are lowercased while the
// repository path keeps its original case. Empty input yields "".
func NormalizeGitURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	// Lowercase scheme + host, keep path case.
	if idx := strings.Index(u, "://"); idx >= 0 {
		scheme := strings.ToLower(u[:idx])
		rest := u[idx+3:]
		hostEnd := strings.IndexAny(rest, "/?#")
		if hostEnd < 0 {
			hostEnd = len(rest)
		}
		u = scheme + "://" + strings.ToLower(rest[:hostEnd]) + rest[hostEnd:]
	} else if at := strings.Index(u, "@"); at > 0 {
		// scp-like syntax (user@host:path): lowercase the host only.
		if colon := strings.Index(u[at+1:], ":"); colon > 0 {
			host := u[at+1 : at+1+colon]
			u = u[:at+1] + strings.ToLower(host) + u[at+1+colon:]
		}
	}
	for len(u) > 1 && strings.HasSuffix(u, "/") && !strings.HasSuffix(u, "://") {
		u = strings.TrimSuffix(u, "/")
	}
	if len(u) > 4 && strings.EqualFold(u[len(u)-4:], ".git") {
		u = u[:len(u)-4]
	}
	return u
}

type Worktree struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"project_id"`
	SessionID string    `json:"session_id,omitempty"`
	PlanID    string    `json:"plan_id,omitempty"`
	Path      string    `json:"path"`
	Branch    string    `json:"branch"`
	Status    string    `json:"status"` // "active", "completed", "cleaned"
	CreatedAt time.Time `json:"created_at"`
}

// ProjectStatus holds runtime status info for a project.
type ProjectStatus struct {
	Branch        string `json:"branch"`
	Dirty         bool   `json:"dirty"`
	Ahead         int    `json:"ahead"`
	Behind        int    `json:"behind"`
	ModifiedFiles int    `json:"modified_files"`
}
