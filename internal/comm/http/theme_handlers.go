// Package http: theme endpoints for the browser/desktop GUI palette editor.
//
// GET  /api/v1/themes -> {"themes": {<variant>: {<role>: "#RRGGBB"}}}
// POST /api/v1/themes  body {"name": "...", "roles": {...}}
//
//	-> 200 {"status":"saved","name":"..."}
//
// Only valid USER variants from <MEEPT_HOME>/theme.json5 are exposed (no
// built-ins merged) so the GUI editor sees exactly what the user file owns.
package http

import (
	"errors"
	"net/http"

	config "github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/theme"
)

// handleThemesGet handles GET /api/v1/themes. Absent/invalid user files yield
// an empty object (theme.LoadUser degrades silently, C6).
func (s *Server) handleThemesGet(w http.ResponseWriter, _ *http.Request) {
	themes, err := theme.LoadUser(config.MeeptHome())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if themes == nil {
		themes = theme.Tokens{}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"themes": themes})
}

// handleThemesPost handles POST /api/v1/themes. Validates name/roles/hex via
// theme.SaveUserVariant (400 on validation errors, 500 on write failures) and
// writes the merged user theme file atomically.
func (s *Server) handleThemesPost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name  string            `json:"name"`
		Roles map[string]string `json:"roles"`
	}
	if !s.readJSON(w, r, &body) {
		return
	}
	if err := theme.SaveUserVariant(config.MeeptHome(), body.Name, body.Roles); err != nil {
		if errors.Is(err, theme.ErrInvalidUserVariant) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{KeyStatus: KeySaved, "name": body.Name})
}
