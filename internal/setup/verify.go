package setup

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// probeTimeout bounds the live one-token model probe.
const probeTimeout = 30 * time.Second

// Verify runs the environment checks and the model probe and returns a
// VerifyResult with at least one check per configured provider.
func Verify(ctx context.Context, env Env) (*VerifyResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("setup: verify: %w", err)
	}
	if env == nil {
		return nil, fmt.Errorf("setup: verify: nil env")
	}
	res := &VerifyResult{Checks: []Check{}}

	st, err := LoadState(env)
	switch {
	case err != nil:
		res.Checks = append(res.Checks, Check{Name: "state", Detail: err.Error()})
	case st.UpdatedAt.IsZero():
		res.Checks = append(res.Checks, Check{Name: "state", Warn: true, Detail: "setup has not been applied"})
	default:
		res.Checks = append(res.Checks, Check{
			Name:   "state",
			OK:     true,
			Detail: fmt.Sprintf("instance %s role=%s exposure=%s", st.InstanceID, st.Role, st.Exposure),
		})
	}

	cfg, cfgErr := env.ProvidersConfig()
	if cfgErr != nil {
		res.Checks = append(res.Checks, Check{Name: "models_config", Detail: cfgErr.Error()})
	} else {
		res.Checks = append(res.Checks, Check{
			Name:   "models_config",
			OK:     true,
			Detail: fmt.Sprintf("%d providers configured", len(cfg.Providers)),
		})
	}

	if store, err := env.CredentialStore(); err != nil {
		res.Checks = append(res.Checks, Check{Name: "credentials", Detail: err.Error()})
	} else if ids := store.List(); len(ids) > 0 {
		sort.Strings(ids)
		res.Checks = append(res.Checks, Check{
			Name:   "credentials",
			OK:     true,
			Detail: "stored credentials for " + strings.Join(ids, ", "),
		})
	} else {
		res.Checks = append(res.Checks, Check{Name: "credentials", OK: true, Detail: "no stored credentials"})
	}

	runtime := env.RuntimeStatus()
	res.Checks = append(res.Checks, Check{
		Name:   "runtime",
		OK:     runtime.Installed,
		Warn:   true,
		Detail: nonEmpty(runtime.Detail, "local runtime status unavailable"),
	})
	service := env.ServiceStatus()
	res.Checks = append(res.Checks, Check{
		Name:   "service",
		OK:     service.Installed,
		Warn:   true,
		Detail: nonEmpty(service.Detail, "service status unavailable"),
	})

	if cfg != nil {
		ids := make([]string, 0, len(cfg.Providers))
		for id := range cfg.Providers {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			provider := cfg.Providers[id]
			ok := provider.Options.NoAuth || strings.TrimSpace(provider.Options.APIKey) != ""
			detail := "credential present"
			switch {
			case provider.Options.NoAuth:
				detail = "no authentication required"
			case !ok:
				detail = "no credential resolved"
			}
			res.Checks = append(res.Checks, Check{
				Name:   "provider:" + id,
				OK:     ok,
				Warn:   !ok,
				Detail: detail,
			})
		}
	}

	modelRef := ""
	if cfg != nil {
		modelRef = cfg.Model
	}
	probe, err := env.Probe(ctx, modelRef)
	if err != nil {
		res.ModelProbe = &Probe{OK: false, Model: modelRef, Detail: err.Error()}
	} else if probe != nil {
		res.ModelProbe = probe
	}
	return res, nil
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// Probe runs one bounded, one-token chat completion through the resolved
// provider configuration (credential store, env, and env-script resolution
// all run through ProvidersConfig) so Verify proves the configured model
// answers. Expected failures (config error, unresolved model, transport or
// provider error, timeout) return Probe{OK:false, Detail: ...} with a nil
// error so Verify reports them as a failed probe instead of failing Verify.
func (e *RealEnv) Probe(ctx context.Context, modelRef string) (*Probe, error) {
	cfg, err := e.ProvidersConfig()
	if err != nil {
		return &Probe{OK: false, Model: modelRef, Detail: err.Error()}, nil
	}
	ref := strings.TrimSpace(modelRef)
	if ref == "" {
		ref = strings.TrimSpace(cfg.Model)
	}
	if ref == "" {
		return &Probe{OK: false, Detail: "no model configured"}, nil
	}
	mc := llm.ResolveModelRef(ref, cfg)
	if mc == nil {
		return &Probe{OK: false, Model: ref, Detail: fmt.Sprintf("model %q is not present in models config", ref)}, nil
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	var client llm.Chatter
	if llm.ChatTransportFor(mc) == "anthropic" {
		client = llm.NewAnthropicClient(mc)
	} else {
		client = llm.NewClient(mc)
	}
	start := time.Now()
	resp, err := client.Chat(pctx, []llm.ChatMessage{{
		Role:    llm.RoleUser,
		Content: "ping",
	}}, llm.WithMaxTokens(1))
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return &Probe{OK: false, Model: ref, LatencyMS: latency, Detail: err.Error()}, nil
	}
	model := ref
	if resp != nil && strings.TrimSpace(resp.Model) != "" {
		model = resp.Model
	}
	return &Probe{OK: true, Model: model, LatencyMS: latency, Detail: "one-token probe succeeded"}, nil
}
