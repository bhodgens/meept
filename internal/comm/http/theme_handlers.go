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
	// Same write policy as the sibling main-config write (G-08): the handler
	// overwrites a host file under MEEPT_HOME, so loopback clients are always
	// admitted and non-loopback clients only when
	// transport.http.allow_remote_config is true AND the request carries a
	// validated credential context from the auth middleware (fail closed
	// otherwise). The refusal names the loopback restriction explicitly so a
	// remote web client hitting this from a LAN/Tailscale daemon sees why
	// palette save cannot persist (R3-01).
	if !s.allowOffHostAdmin(r) {
		s.writeError(w, http.StatusForbidden,
			"theme save is restricted to loopback clients: the daemon writes theme.json5 on its own host, remote clients cannot save palettes")
		return
	}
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
