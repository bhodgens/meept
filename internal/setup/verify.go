package setup

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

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
