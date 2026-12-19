package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Context-aware widening for the HTTP transport (leaf 16, finding O1).
// These are the ONLY sites in the package where a caller ctx reaches the
// socket: every request is built with http.NewRequestWithContext, so
// cancellation aborts dial, TLS handshake, body write, and the
// response-body read. The legacy Client methods keep their
// context.Background() roots untouched — behavior preservation — and now
// delegate here.

// CallContext sends a bus-proxy call bound to ctx.
func (c *httpClient) CallContext(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return c.callAPI(ctx, method, params)
}

// ConnectContext performs the health probe bound to ctx. With a
// deadline-free ctx it keeps the historical client-timeout ceiling so the
// call cannot hang forever (http.Client.Timeout no longer applies once
// requests carry contexts, so the ceiling is re-applied explicitly).
func (c *httpClient) ConnectContext(ctx context.Context) error {
	ctx, cancel := mergedProbeCtx(ctx, c.probeCeiling())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/health", http.NoBody)
	if err != nil {
		return fmt.Errorf("build health request: %w", err)
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("daemon not reachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("daemon returned %d", resp.StatusCode)
	}
	return nil
}

// IsConnectedContext is the ctx form of IsConnected; the probe stays
// bounded by the legacy 2 s ceiling when ctx carries no deadline.
func (c *httpClient) IsConnectedContext(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/health", http.NoBody)
	if err != nil {
		return false
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// probeCeiling returns the configured per-call timeout for deadline-free ctx
// widening calls; NewHTTPClient guarantees a non-zero value (default 120 s).
// A zero value (SetTimeout(0)) means "no ceiling", matching http.Client
// semantics where Timeout=0 disables the client-level timeout.
func (c *httpClient) probeCeiling() time.Duration {
	return c.client.Timeout
}
