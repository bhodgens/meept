package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// SystemOneNoul is the C1 systemone transport (jev-voice-supervisor plan,
// leaf 03): ONE POST to <base>/v1/systemone (BaseURL already ends in /v1)
// whose body is {"state":..., "questions":{"speak":{"type":"noul",
// "instructions":..., "criteria":{"true":...,"false":...}}}}; the answer
// maps answers["speak"].noul -> P(yes) verbatim. Shared by the decision
// client's Ask path (decision_client.go askSystemOne) and the daemon's
// voice-supervisor decider adapter (components.go voice-supervisor-llm):
// one transport, one wire shape, never a fork.
//
// Transport posture mirrors the canary/Warm infra-call contract
// (internal/llm/AGENTS.md): fresh http.Client, ctx-bounded, SINGLE
// attempt — no retry loop, no ledger row, no alias health, no slot gate,
// no RecordAliasFailure. Bad status / malformed JSON return as plain
// errors, never panic. logger may be nil (no DEBUG line).
func SystemOneNoul(ctx context.Context, logger *slog.Logger, cfg *ModelConfig, state, qType, instructions, criteriaTrue, criteriaFalse string) (float64, error) {
	body := systemOneRequest{
		State: state,
		Questions: map[string]systemOneQBody{
			// C1 pins the question key verbatim as "speak".
			"speak": {
				Type:         qType,
				Instructions: instructions,
				Criteria: &systemOneCriteria{
					True:  criteriaTrue,
					False: criteriaFalse,
				},
			},
		},
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, fmt.Errorf("decision systemone: encode request: %w", err)
	}

	url := strings.TrimSuffix(cfg.BaseURL, "/") + "/systemone"
	// Infra-call posture: own client, no shared transport state, single
	// attempt bounded by the caller's ctx.
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return 0, fmt.Errorf("decision systemone: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("decision systemone: POST %s: %w", url, err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, fmt.Errorf("decision systemone: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("decision systemone: unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed systemOneResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return 0, fmt.Errorf("decision systemone: malformed response: %w", err)
	}
	ans, ok := parsed.Answers["speak"]
	if !ok || ans.Noul == nil {
		return 0, fmt.Errorf("decision systemone: response missing answers.speak.noul")
	}
	p := *ans.Noul

	if logger != nil {
		logger.Debug("decision systemone served",
			"model", cfg.ProviderID+"/"+cfg.ModelID,
			"noul", p,
		)
	}
	return p, nil
}
