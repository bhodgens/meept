package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Runner is the surface the CLI wizard and command sections drive. The local
// implementation calls the engine in-process; the API implementation talks to
// a daemon's /api/v1/setup/* endpoints. Both return identical engine types.
type Runner interface {
	Detect(ctx context.Context) (*State, error)
	Plan(ctx context.Context, opts Options) (*Plan, error)
	Apply(ctx context.Context, planID string) (*ApplyResult, error)
	Verify(ctx context.Context) (*VerifyResult, error)
}

// localRunner executes the setup engine in the current process. It retains
// the built plans by id so Apply can look up the plan the caller just built
// (the engine's Apply takes the plan, while the Runner interface passes the
// plan id).
type localRunner struct {
	env   Env
	mu    sync.Mutex
	plans map[string]*Plan
}

// NewLocalRunner returns a Runner backed by the in-process engine. A nil env
// resolves to the production RealEnv.
func NewLocalRunner(env Env) Runner {
	if env == nil {
		env = &RealEnv{}
	}
	return &localRunner{env: env, plans: make(map[string]*Plan)}
}

func (r *localRunner) Detect(ctx context.Context) (*State, error) {
	return Detect(ctx, r.env)
}

func (r *localRunner) Plan(ctx context.Context, opts Options) (*Plan, error) {
	plan, err := BuildPlan(ctx, r.env, opts)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.plans[plan.ID] = plan
	r.mu.Unlock()
	return plan, nil
}

func (r *localRunner) Apply(ctx context.Context, planID string) (*ApplyResult, error) {
	r.mu.Lock()
	plan, ok := r.plans[strings.TrimSpace(planID)]
	r.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("setup: apply: unknown plan id %q", planID)
	}
	return Apply(ctx, r.env, plan, nil)
}

func (r *localRunner) Verify(ctx context.Context) (*VerifyResult, error) {
	return Verify(ctx, r.env)
}

// apiRunner drives a daemon's setup API over HTTP with a bearer key.
type apiRunner struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

// NewAPIRunner returns a Runner that talks to the daemon setup API rooted at
// baseURL (e.g. "https://localhost:8081") presenting apiKey as a bearer key.
func NewAPIRunner(baseURL, apiKey string) Runner {
	return &apiRunner{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:  strings.TrimSpace(apiKey),
		client:  &http.Client{Timeout: 60 * time.Second},
	}
}

func (r *apiRunner) Detect(ctx context.Context) (*State, error) {
	var status StatusResponse
	if _, err := r.doJSON(ctx, http.MethodGet, "/api/v1/setup/status", nil, &status); err != nil {
		return nil, err
	}
	return &State{
		Version:    status.Version,
		InstanceID: status.InstanceID,
		Role:       status.Role,
		Exposure:   status.Exposure,
		Cloud:      status.Cloud,
		Complete:   status.Complete,
	}, nil
}

func (r *apiRunner) Plan(ctx context.Context, opts Options) (*Plan, error) {
	var plan Plan
	if _, err := r.doJSON(ctx, http.MethodPost, "/api/v1/setup/plan", opts, &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

func (r *apiRunner) Apply(ctx context.Context, planID string) (*ApplyResult, error) {
	body := map[string]string{"plan_id": planID}
	var result ApplyResult
	status, err := r.doJSON(ctx, http.MethodPost, "/api/v1/setup/apply", body, &result)
	if err != nil {
		return nil, err
	}
	if status == http.StatusAccepted && strings.TrimSpace(result.RunID) != "" {
		return r.waitRun(ctx, result.RunID)
	}
	return &result, nil
}

// waitRun polls GET /api/v1/setup/runs/{id} until the daemon returns a
// completed ApplyResult or the context expires.
func (r *apiRunner) waitRun(ctx context.Context, runID string) (*ApplyResult, error) {
	path := "/api/v1/setup/runs/" + url.PathEscape(runID)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		var result ApplyResult
		status, err := r.doJSON(ctx, http.MethodGet, path, nil, &result)
		if err != nil {
			return nil, err
		}
		if status != http.StatusAccepted {
			return &result, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("setup api: wait for run %s: %w", runID, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (r *apiRunner) Verify(ctx context.Context) (*VerifyResult, error) {
	var result VerifyResult
	if _, err := r.doJSON(ctx, http.MethodPost, "/api/v1/setup/verify", nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// doJSON sends one setup API request and decodes the JSON response into out
// when out is non-nil. Non-2xx responses become errors carrying the status and
// trimmed body; the response body is always closed.
func (r *apiRunner) doJSON(ctx context.Context, method, path string, body, out any) (int, error) {
	if r.baseURL == "" {
		return 0, fmt.Errorf("setup api: empty base url")
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("setup api: marshal %s %s request: %w", method, path, err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.baseURL+path, reader)
	if err != nil {
		return 0, fmt.Errorf("setup api: build %s %s request: %w", method, path, err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if r.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+r.apiKey)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("setup api: %s %s: %w", method, path, err)
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return resp.StatusCode, fmt.Errorf("setup api: read %s %s response: %w", method, path, readErr)
	}
	if closeErr != nil {
		return resp.StatusCode, fmt.Errorf("setup api: close %s %s response: %w", method, path, closeErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := strings.TrimSpace(string(raw))
		if len(detail) > 512 {
			detail = detail[:512]
		}
		return resp.StatusCode, fmt.Errorf("setup api: %s %s: status %d: %s", method, path, resp.StatusCode, detail)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, fmt.Errorf("setup api: decode %s %s response: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}
