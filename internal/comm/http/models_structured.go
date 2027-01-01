package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/configwrite"
	"github.com/bhodgens/meept/internal/llm"
)

// modelsStructuredSlots is the flat slot view returned by
// GET/PUT /api/v1/config/models/structured. Every key is always present
// (empty string / 0 / false / [] when unset).
type modelsStructuredSlots struct {
	Model                       string   `json:"model"`
	SmallModel                  string   `json:"small_model"`
	ClassifierModel             string   `json:"classifier_model"`
	SummarizerModel             string   `json:"summarizer_model"`
	VisionModel                 string   `json:"vision_model"`
	ImageModel                  string   `json:"image_model"`
	VideoModel                  string   `json:"video_model"`
	ExtractModel                string   `json:"extract_model"`
	MemoryModel                 string   `json:"memory_model"`
	PlannerModel                string   `json:"planner_model"`
	CriticModel                 string   `json:"critic_model"`
	HostileCriticModel          string   `json:"hostile_critic_model"`
	DecisionModel               string   `json:"decision_model"`
	DecisionEscalationThreshold float64  `json:"decision_escalation_threshold"`
	DecisionGateEnabled         bool     `json:"decision_gate_enabled"`
	DecisionGateTools           []string `json:"decision_gate_tools"`
	RefusalModel                string   `json:"refusal_model"`
	SupervisorModel             string   `json:"supervisor_model"`
	DisabledProviders           []string `json:"disabled_providers"`
}

// modelsStructuredAlias is one model_aliases entry, with every field present.
type modelsStructuredAlias struct {
	Models                 []string `json:"models"`
	Timeout                int      `json:"timeout"`
	MaxFails               int      `json:"max_fails"`
	DefaultModel           string   `json:"default_model"`
	BalancedStickyRequests bool     `json:"balanced_sticky_requests"`
	PriceGroup             string   `json:"price_group"`
}

// modelsStructuredProvider is the masked provider view. It NEVER carries an
// apiKey value (raw, expanded or masked) — only has_api_key.
type modelsStructuredProvider struct {
	Name         string   `json:"name"`
	API          string   `json:"api"`
	BaseURL      string   `json:"base_url"`
	DefaultModel string   `json:"default_model"`
	NoAuth       bool     `json:"no_auth"`
	HasAPIKey    bool     `json:"has_api_key"`
	Disabled     bool     `json:"disabled"`
	Models       []string `json:"models"`
	// ModelMeta carries the effective per-model metadata keyed by model id
	// (issue #599, additive shape):
	//   {"<model>": {"context_limit": int, "context_source":
	//     "config"|"discovered"|"catalog"|"unknown", "max_output": int}}
	ModelMeta map[string]llm.EffectiveModelMeta `json:"model_meta"`
}

type modelsStructuredResponse struct {
	Slots     modelsStructuredSlots            `json:"slots"`
	Aliases   map[string]modelsStructuredAlias `json:"aliases"`
	Providers []modelsStructuredProvider       `json:"providers"`
}

// modelsStructuredSlotKinds maps every writable slot key to its JSON value
// type. The set matches the modelsStructuredSlots JSON keys exactly.
type modelsStructuredSlotKind int

const (
	modelsStructuredSlotString modelsStructuredSlotKind = iota
	modelsStructuredSlotNumber
	modelsStructuredSlotBool
	modelsStructuredSlotStringList
)

var modelsStructuredSlotKinds = map[string]modelsStructuredSlotKind{
	"model":                         modelsStructuredSlotString,
	"small_model":                   modelsStructuredSlotString,
	"classifier_model":              modelsStructuredSlotString,
	"summarizer_model":              modelsStructuredSlotString,
	"vision_model":                  modelsStructuredSlotString,
	"image_model":                   modelsStructuredSlotString,
	"video_model":                   modelsStructuredSlotString,
	"extract_model":                 modelsStructuredSlotString,
	"memory_model":                  modelsStructuredSlotString,
	"planner_model":                 modelsStructuredSlotString,
	"critic_model":                  modelsStructuredSlotString,
	"hostile_critic_model":          modelsStructuredSlotString,
	"decision_model":                modelsStructuredSlotString,
	"decision_escalation_threshold": modelsStructuredSlotNumber,
	"decision_gate_enabled":         modelsStructuredSlotBool,
	"decision_gate_tools":           modelsStructuredSlotStringList,
	"refusal_model":                 modelsStructuredSlotString,
	"supervisor_model":              modelsStructuredSlotString,
	"disabled_providers":            modelsStructuredSlotStringList,
}

// extraModelsSlotKeys are the slots that live on config.ModelsConfig but not
// on llm.ProvidersConfig; they are read from the raw files (no expansion).
var extraModelsSlotKeys = map[string]bool{
	"memory_model":         true,
	"critic_model":         true,
	"hostile_critic_model": true,
}

// modelsStructuredUserPath mirrors llm.userModelsConfigPath's resolution rules
// ($MEEPT_HOME/models.json5 when MEEPT_HOME is set — leading "~/" expanded —
// else ~/.meept/models.json5). Unlike llm.userModelsConfigPath it always
// returns a path, whether or not the file exists (writes may create it).
func modelsStructuredUserPath() string {
	home := strings.TrimSpace(os.Getenv("MEEPT_HOME"))
	if strings.HasPrefix(home, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, home[2:])
		}
	}
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".meept")
		} else {
			home = ".meept"
		}
	}
	return filepath.Join(home, "models.json5")
}

// modelsStructuredBundledCandidates mirrors llm.bundledModelsPaths.
func modelsStructuredBundledCandidates() []string {
	paths := []string{"config/models.json5"}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		paths = append(paths,
			filepath.Join(dir, "config", "models.json5"),
			filepath.Join(dir, "..", "config", "models.json5"),
		)
	}
	return paths
}

// modelsStructuredConfigExists reports whether either the user file or a
// bundled config/models.json5 exists.
func modelsStructuredConfigExists() bool {
	if _, err := os.Stat(modelsStructuredUserPath()); err == nil {
		return true
	}
	for _, p := range modelsStructuredBundledCandidates() {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// rawModelsDocument parses a JSON5 file into a generic map WITHOUT env
// expansion (mirrors llm.LoadProvidersConfig's parse minus expandEnvVars).
func rawModelsDocument(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	std, err := hujson.Standardize([]byte(configwrite.QuoteBareKeys(string(raw))))
	if err != nil {
		return nil, fmt.Errorf("failed to parse JSON5: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(std, &doc); err != nil {
		return nil, fmt.Errorf("failed to decode models document: %w", err)
	}
	return doc, nil
}

// rawModelsSlotString returns doc[key] when it is a string, else "".
func rawModelsSlotString(doc map[string]any, key string) string {
	if doc == nil {
		return ""
	}
	if s, ok := doc[key].(string); ok {
		return s
	}
	return ""
}

// extraModelsSlotValues reads memory_model/critic_model/hostile_critic_model
// from the bundled config then the user file (raw, no env expansion); a
// non-empty user value overlays the bundled one.
func extraModelsSlotValues() map[string]string {
	out := make(map[string]string, len(extraModelsSlotKeys))
	for k := range extraModelsSlotKeys {
		out[k] = ""
	}
	for _, p := range modelsStructuredBundledCandidates() {
		doc, err := rawModelsDocument(p)
		if err != nil {
			continue
		}
		for k := range extraModelsSlotKeys {
			out[k] = rawModelsSlotString(doc, k)
		}
		break
	}
	if doc, err := rawModelsDocument(modelsStructuredUserPath()); err == nil {
		for k := range extraModelsSlotKeys {
			if v := rawModelsSlotString(doc, k); v != "" {
				out[k] = v
			}
		}
	}
	return out
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

// buildModelsStructuredResponse assembles the effective structured view from
// llm.LoadProvidersConfigDefault (bundled + user overlay) plus the raw-file
// extra slots. When neither config file exists it returns the empty skeleton
// (200) rather than an error.
func buildModelsStructuredResponse() (*modelsStructuredResponse, error) {
	resp := &modelsStructuredResponse{
		Slots: modelsStructuredSlots{
			DecisionGateTools: []string{},
			DisabledProviders: []string{},
		},
		Aliases:   map[string]modelsStructuredAlias{},
		Providers: []modelsStructuredProvider{},
	}

	cfg, err := llm.LoadProvidersConfigDefault()
	if err != nil {
		if !modelsStructuredConfigExists() {
			return resp, nil
		}
		return nil, err
	}

	if cfg != nil {
		resp.Slots = modelsStructuredSlots{
			Model:                       cfg.Model,
			SmallModel:                  cfg.SmallModel,
			ClassifierModel:             cfg.ClassifierModel,
			SummarizerModel:             cfg.SummarizerModel,
			VisionModel:                 cfg.VisionModel,
			ImageModel:                  cfg.ImageModel,
			VideoModel:                  cfg.VideoModel,
			ExtractModel:                cfg.ExtractModel,
			PlannerModel:                cfg.PlannerModel,
			DecisionModel:               cfg.DecisionModel,
			DecisionEscalationThreshold: cfg.DecisionEscalationThreshold,
			DecisionGateEnabled:         cfg.DecisionGateEnabled,
			DecisionGateTools:           nonNilStrings(cfg.DecisionGateTools),
			RefusalModel:                cfg.RefusalModel,
			SupervisorModel:             cfg.SupervisorModel,
			DisabledProviders:           nonNilStrings(cfg.DisabledProviders),
		}

		for name, a := range cfg.ModelAliases {
			resp.Aliases[name] = modelsStructuredAlias{
				Models:                 nonNilStrings(a.Models),
				Timeout:                a.Timeout,
				MaxFails:               a.MaxFails,
				DefaultModel:           a.DefaultModel,
				BalancedStickyRequests: a.BalancedStickyRequests,
				PriceGroup:             a.PriceGroup,
			}
		}

		names := make([]string, 0, len(cfg.Providers))
		for name := range cfg.Providers {
			names = append(names, name)
		}
		sort.Strings(names)
		// Effective per-model metadata (issue #599): stored discovered rows
		// fill blank config values, explicit config always wins, static
		// catalog defaults are last resort.
		stored := llm.LoadStoredModelMetadata(llm.ModelMetadataDBPath(), nil)
		allowOverride := false
		if fullCfg, cerr := config.LoadDefault(); cerr == nil && fullCfg != nil {
			allowOverride = fullCfg.LLM.ContextDiscovery.AllowContextOverride
		}
		effectiveMeta := llm.BuildModelMeta(cfg, stored, allowOverride)
		for _, name := range names {
			p := cfg.Providers[name]
			modelIDs := make([]string, 0, len(p.Models))
			for id := range p.Models {
				modelIDs = append(modelIDs, id)
			}
			sort.Strings(modelIDs)
			modelMeta := make(map[string]llm.EffectiveModelMeta, len(modelIDs))
			for _, id := range modelIDs {
				if em, ok := effectiveMeta[name+"/"+id]; ok {
					modelMeta[id] = em
				} else {
					modelMeta[id] = llm.EffectiveModelMeta{ContextSource: llm.ContextSourceUnknown}
				}
			}
			resp.Providers = append(resp.Providers, modelsStructuredProvider{
				Name:         name,
				API:          p.API,
				BaseURL:      p.Options.BaseURL,
				DefaultModel: p.Options.DefaultModel,
				NoAuth:       p.Options.NoAuth,
				HasAPIKey:    p.Options.APIKey != "",
				Disabled:     slices.Contains(cfg.DisabledProviders, name),
				Models:       modelIDs,
				ModelMeta:    modelMeta,
			})
		}
	}

	extra := extraModelsSlotValues()
	resp.Slots.MemoryModel = extra["memory_model"]
	resp.Slots.CriticModel = extra["critic_model"]
	resp.Slots.HostileCriticModel = extra["hostile_critic_model"]
	return resp, nil
}

// modelsStructuredPutRequest is the PUT body. Both fields are optional.
type modelsStructuredPutRequest struct {
	Slots   map[string]json.RawMessage `json:"slots"`
	Aliases map[string]json.RawMessage `json:"aliases"`
}

// modelsStructuredAliasUpdate is one validated alias change: either a delete
// (null) or a full entry replacement.
type modelsStructuredAliasUpdate struct {
	name  string
	del   bool
	value map[string]any
}

func trimJSONRaw(raw json.RawMessage) []byte {
	return bytes.TrimSpace([]byte(raw))
}

func decodeModelsStructuredString(raw []byte, path string) (string, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return "", fmt.Errorf("%s must be a string", path)
	}
	var s string
	if err := json.Unmarshal(t, &s); err != nil {
		return "", fmt.Errorf("%s must be a string", path)
	}
	return s, nil
}

func decodeModelsStructuredBool(raw []byte, path string) (bool, error) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be a boolean", path)
}

func decodeModelsStructuredNumber(raw []byte, path string) (float64, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || (t[0] != '-' && (t[0] < '0' || t[0] > '9')) {
		return 0, fmt.Errorf("%s must be a number", path)
	}
	var f float64
	if err := json.Unmarshal(t, &f); err != nil {
		return 0, fmt.Errorf("%s must be a number", path)
	}
	return f, nil
}

func decodeModelsStructuredInt(raw []byte, path string) (int, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || (t[0] != '-' && (t[0] < '0' || t[0] > '9')) {
		return 0, fmt.Errorf("%s must be an integer", path)
	}
	var n int
	if err := json.Unmarshal(t, &n); err != nil {
		return 0, fmt.Errorf("%s must be an integer", path)
	}
	return n, nil
}

func decodeModelsStructuredStringList(raw []byte, path string) ([]string, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, fmt.Errorf("%s must be an array of strings", path)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(t, &items); err != nil {
		return nil, fmt.Errorf("%s must be an array of strings", path)
	}
	out := make([]string, 0, len(items))
	for i, item := range items {
		s, err := decodeModelsStructuredString(item, fmt.Sprintf("%s[%d]", path, i))
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func escapeModelsStructuredPointer(token string) string {
	return strings.NewReplacer("~", "~0", "/", "~1").Replace(token)
}

// modelsStructuredSlotPatchOps validates the provided slot values and returns
// the JSON-patch operations for the top-level slot keys. Unknown keys and
// type mismatches are errors; nothing is written on error.
func modelsStructuredSlotPatchOps(slots map[string]json.RawMessage) ([]map[string]any, error) {
	if len(slots) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(slots))
	for k := range slots {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	ops := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		kind, ok := modelsStructuredSlotKinds[k]
		if !ok {
			return nil, fmt.Errorf("unknown slot %q", k)
		}
		path := "slots." + k
		var value any
		var err error
		switch kind {
		case modelsStructuredSlotString:
			value, err = decodeModelsStructuredString(slots[k], path)
		case modelsStructuredSlotNumber:
			value, err = decodeModelsStructuredNumber(slots[k], path)
		case modelsStructuredSlotBool:
			value, err = decodeModelsStructuredBool(slots[k], path)
		case modelsStructuredSlotStringList:
			value, err = decodeModelsStructuredStringList(slots[k], path)
		}
		if err != nil {
			return nil, err
		}
		ops = append(ops, map[string]any{
			"op":    "add",
			"path":  "/" + escapeModelsStructuredPointer(k),
			"value": value,
		})
	}
	return ops, nil
}

// parseModelsStructuredAliases validates the provided alias map. A null value
// deletes the alias; an object replaces it. Empty names, non-object/non-null
// values and type-mismatched known fields are errors.
func parseModelsStructuredAliases(aliases map[string]json.RawMessage) ([]modelsStructuredAliasUpdate, error) {
	if len(aliases) == 0 {
		return nil, nil
	}
	names := make([]string, 0, len(aliases))
	for name := range aliases {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]modelsStructuredAliasUpdate, 0, len(names))
	for _, name := range names {
		if strings.TrimSpace(name) == "" {
			return nil, fmt.Errorf("alias name must not be empty")
		}
		raw := trimJSONRaw(aliases[name])
		path := "aliases." + name
		if bytes.Equal(raw, []byte("null")) {
			out = append(out, modelsStructuredAliasUpdate{name: name, del: true})
			continue
		}
		if len(raw) == 0 || raw[0] != '{' {
			return nil, fmt.Errorf("%s must be an object or null", path)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, fmt.Errorf("%s must be an object or null", path)
		}
		for _, field := range sortedRawKeys(fields) {
			fieldPath := path + "." + field
			var err error
			switch field {
			case "models":
				_, err = decodeModelsStructuredStringList(fields[field], fieldPath)
			case "timeout", "max_fails":
				_, err = decodeModelsStructuredInt(fields[field], fieldPath)
			case "default_model", "price_group":
				_, err = decodeModelsStructuredString(fields[field], fieldPath)
			case "balanced_sticky_requests":
				_, err = decodeModelsStructuredBool(fields[field], fieldPath)
			}
			if err != nil {
				return nil, err
			}
		}
		var value map[string]any
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, fmt.Errorf("%s must be an object or null", path)
		}
		out = append(out, modelsStructuredAliasUpdate{name: name, value: value})
	}
	return out, nil
}

func sortedRawKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// seedModelsStructuredFile atomically creates path with "{}" at mode 0600.
// An already-existing file is left untouched (concurrent seed is a no-op).
func seedModelsStructuredFile(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // path is <MEEPT_HOME>/models.json5
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if err := f.Chmod(0o600); err != nil {
		return errors.Join(fmt.Errorf("chmod %s: %w", path, err), f.Close())
	}
	if _, err := f.WriteString("{}\n"); err != nil {
		return errors.Join(fmt.Errorf("write %s: %w", path, err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

// writeModelsStructured applies the validated operations to the USER
// models.json5 only, through configwrite.Edit (raw-AST patch: comments and
// ${VAR} text are never expanded or re-marshaled; atomic 0600 write + .bak).
func writeModelsStructured(slotOps []map[string]any, aliasUpdates []modelsStructuredAliasUpdate) error {
	path := modelsStructuredUserPath()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("create meept home: %w", err)
		}
		if err := seedModelsStructuredFile(path); err != nil {
			return err
		}
	} else if err != nil {
		return fmt.Errorf("stat %s: %w", path, err)
	}
	if len(slotOps) == 0 && len(aliasUpdates) == 0 {
		return nil
	}
	return configwrite.Edit(path, func(v *hujson.Value) error {
		ops := append([]map[string]any{}, slotOps...)
		if len(aliasUpdates) > 0 {
			hasUpsert := false
			for _, u := range aliasUpdates {
				if !u.del {
					hasUpsert = true
					break
				}
			}
			aliasesExist := v.Find("/model_aliases") != nil
			if !aliasesExist && hasUpsert {
				ops = append(ops, map[string]any{
					"op":    "add",
					"path":  "/model_aliases",
					"value": map[string]any{},
				})
				aliasesExist = true
			}
			for _, u := range aliasUpdates {
				aliasPath := "/model_aliases/" + escapeModelsStructuredPointer(u.name)
				if u.del {
					if aliasesExist && v.Find(aliasPath) != nil {
						ops = append(ops, map[string]any{"op": "remove", "path": aliasPath})
					}
					continue
				}
				ops = append(ops, map[string]any{
					"op":    "add",
					"path":  aliasPath,
					"value": u.value,
				})
			}
		}
		if len(ops) == 0 {
			return nil
		}
		patch, err := json.Marshal(ops)
		if err != nil {
			return fmt.Errorf("marshal models patch: %w", err)
		}
		if err := v.Patch(patch); err != nil {
			return fmt.Errorf("patch models config: %w", err)
		}
		return nil
	})
}

// handleGetModelsStructured handles GET /api/v1/config/models/structured.
//
// Like the existing GET/POST /api/v1/config/models pair, the write path is
// self-contained (no configService / reload): handleSaveModelsConfig only
// validates and writes the file, and the daemon registers no models.json5
// reload hook (internal/daemon/components_lifecycle.go logs that a daemon
// restart is required). This endpoint mirrors that behavior exactly.
func (s *Server) handleGetModelsStructured(w http.ResponseWriter, _ *http.Request) {
	resp, err := buildModelsStructuredResponse()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handlePutModelsStructured handles PUT /api/v1/config/models/structured.
// Validation completes before any filesystem write; the response re-reads the
// effective config so it is the truth.
func (s *Server) handlePutModelsStructured(w http.ResponseWriter, r *http.Request) {
	var body modelsStructuredPutRequest
	if !s.readJSON(w, r, &body) {
		return
	}
	slotOps, err := modelsStructuredSlotPatchOps(body.Slots)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	aliasUpdates, err := parseModelsStructuredAliases(body.Aliases)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := writeModelsStructured(slotOps, aliasUpdates); err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// models.json5 hot reload (issue #598): after a successful write, apply
	// the new config to the live daemon. A reload failure is a request
	// failure — never claim success on a failed reload.
	if s.modelsReload != nil {
		if err := s.modelsReload(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError,
				fmt.Sprintf("models config written but reload failed: %v", err))
			return
		}
	}
	resp, err := buildModelsStructuredResponse()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, resp)
}
