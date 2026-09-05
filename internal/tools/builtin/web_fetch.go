package builtin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	intsecurity "github.com/bhodgens/meept/internal/security"
	"github.com/bhodgens/meept/internal/security/ssrf"
	"github.com/bhodgens/meept/internal/security/taint"
	"github.com/bhodgens/meept/internal/tools"
	"github.com/bhodgens/meept/pkg/models"
	"golang.org/x/net/html"
)

const (
	// DefaultFetchTimeout is the default timeout for HTTP requests.
	DefaultFetchTimeout = 10 * time.Second
	// MaxResponseSize is the maximum response body size (100 KB).
	MaxResponseSize = 100 * 1024
	// DefaultMaxOutputLength is the maximum output length after processing.
	DefaultMaxOutputLength = 50000
)

var (
	// multiWhitespaceRE collapses runs of 3+ newlines to exactly two.
	multiWhitespaceRE = regexp.MustCompile(`\n{3,}`)
)

// WebFetchTool fetches content from URLs and converts to plain text.
type WebFetchTool struct {
	tools.ToolDefaults
	timeout   time.Duration
	maxLength int
	client    *http.Client
	secOrch   *intsecurity.Orchestrator
	// allowPrivateRanges disables the SSRF private/loopback IP filter.
	// Production code never sets this; it exists for unit tests that run
	// against httptest.NewServer (which binds to 127.0.0.1).
	allowPrivateRanges bool
	// guard is the centralized SSRF guard ([security.ssrf] enabled, default).
	// When non-nil it supersedes the legacy checkURL/ssrfDialContext path.
	guard *ssrf.Guard

	// clientMu guards client, its Transport, guard, and allowPrivateRanges
	// to prevent a race with concurrent Execute reads.
	clientMu sync.Mutex
}

// NewWebFetchTool creates a new web fetch tool.
func NewWebFetchTool(timeout time.Duration, maxLength int) *WebFetchTool {
	if timeout == 0 {
		timeout = DefaultFetchTimeout
	}
	if maxLength == 0 {
		maxLength = DefaultMaxOutputLength
	}

	t := &WebFetchTool{
		timeout:   timeout,
		maxLength: maxLength,
	}
	t.client = &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			MaxConnsPerHost: 8,
			DialContext:     ssrfDialContext(false),
		},
		CheckRedirect: t.checkRedirect,
	}
	return t
}

func (t *WebFetchTool) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return fmt.Errorf("too many redirects")
	}
	if !t.allowPrivateRanges {
		if err := t.checkURLGuarded(req.URL.String()); err != nil {
			return fmt.Errorf("redirect blocked: %w", err)
		}
	}
	return nil
}

// checkURLGuarded validates raw against the centralized SSRF guard when one
// is installed, falling back to the legacy package-level checkURL otherwise.
func (t *WebFetchTool) checkURLGuarded(raw string) error {
	t.clientMu.Lock()
	g := t.guard
	t.clientMu.Unlock()
	if g != nil {
		return g.CheckURL(raw)
	}
	return checkURL(raw)
}

// guardEnabled reports whether a centralized SSRF guard is installed.
func (t *WebFetchTool) guardEnabled() bool {
	t.clientMu.Lock()
	defer t.clientMu.Unlock()
	return t.guard != nil
}

func (t *WebFetchTool) Name() string { return "web_fetch" }

// SetSecurityOrchestrator sets the security orchestrator for taint/exfil checks and output sanitization.
// Follows the typed-nil interface guard pattern mandated by CLAUDE.md.
func (t *WebFetchTool) SetSecurityOrchestrator(orch *intsecurity.Orchestrator) {
	if orch != nil {
		t.secOrch = orch
	}
}

// SetAllowPrivateRanges disables SSRF protection for private/loopback IPs.
// Intended only for unit tests that exercise the fetch path against
// httptest.NewServer. Production callers must never invoke this. It also
// removes any installed centralized SSRF guard (legacy disabled behavior).
func (t *WebFetchTool) SetAllowPrivateRanges(allow bool) {
	t.clientMu.Lock()
	defer t.clientMu.Unlock()
	t.allowPrivateRanges = allow
	if allow {
		t.guard = nil
	}
	// Rebuild the transport so the dial-time SSRF check is also disabled.
	t.client.Transport = &http.Transport{
		MaxConnsPerHost: 8,
		DialContext:     ssrfDialContext(allow),
	}
}

// SetSSRFGuard installs the centralized SSRF guard from
// internal/security/ssrf ([security.ssrf] config, enabled by default).
// The client is rebuilt via Guard.WrapClient with a fresh transport, which
// installs per-hop redirect re-validation and dial-time IP re-checks,
// superseding the legacy checkURL/ssrfDialContext path. Follows the
// typed-nil guard pattern: a nil g leaves legacy behavior in place. Must be
// called before the tool serves requests.
func (t *WebFetchTool) SetSSRFGuard(g *ssrf.Guard) {
	if g == nil {
		return
	}
	t.clientMu.Lock()
	defer t.clientMu.Unlock()
	t.guard = g
	// Fresh transport (no legacy ssrfDialContext) so AllowedCIDRs are
	// honored; WrapClient installs CheckRedirect and the guarded dialer.
	t.client = g.WrapClient(&http.Client{
		Timeout:   t.timeout,
		Transport: &http.Transport{MaxConnsPerHost: 8},
	})
}

func (t *WebFetchTool) Category() string { return "web" }

func (t *WebFetchTool) Description() string {
	return "Fetch the content of a URL and return it as plain text. HTML is automatically stripped. Useful for reading web pages, API responses, and documentation."
}

func (t *WebFetchTool) Parameters() llm.FunctionParameters {
	return llm.FunctionParameters{
		Type: schemaTypeObject,
		Properties: map[string]llm.ParameterProperty{
			"url": {
				Type:        schemaTypeString,
				Description: "The URL to fetch.",
			},
			"max_length": {
				Type:        schemaTypeInteger,
				Description: "Maximum characters to return (default 50000).",
			},
		},
		Required: []string{"url"},
	}
}

// FetchResult contains the result of a web fetch operation.
type FetchResult struct {
	Content     string `json:"content"`
	URL         string `json:"url"`
	StatusCode  int    `json:"status_code"`
	ContentType string `json:"content_type"`
	Truncated   bool   `json:"truncated,omitempty"`
}

func (t *WebFetchTool) Execute(ctx context.Context, args map[string]any) (any, error) {
	url, _ := args["url"].(string)
	if url == "" {
		return nil, fmt.Errorf("no URL specified")
	}

	// Check taint/exfiltration policy
	if t.secOrch != nil {
		if blocked, reason := t.secOrch.CheckWebFetch(url); blocked {
			return nil, fmt.Errorf("web fetch blocked by security policy: %s", reason)
		}
	}

	// SSRF guard: refuse private/loopback/link-local targets before
	// constructing the request. This catches both raw-IP and hostname
	// targets that resolve to blocked ranges. Uses the centralized guard
	// when installed, legacy checkURL otherwise.
	if !t.allowPrivateRanges {
		if err := t.checkURLGuarded(url); err != nil {
			return nil, fmt.Errorf("web_fetch blocked: %w", err)
		}
	}

	// Validate URL scheme (defense in depth; checkURL also enforces this)
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("only http:// and https:// URLs are supported")
	}

	maxLength := t.maxLength
	if ml, ok := args["max_length"].(float64); ok && ml > 0 {
		maxLength = int(ml)
	}

	// Create request
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("User-Agent", "Meept/0.2 (autonomous assistant)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,*/*")

	// Snapshot client under lock to avoid race with SetAllowPrivateRanges.
	t.clientMu.Lock()
	client := t.client
	t.clientMu.Unlock()

	// Execute request
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("request timed out after %v", t.timeout)
		}
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	// Read body with size limit
	limitedReader := io.LimitReader(resp.Body, MaxResponseSize)
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	contentType := resp.Header.Get("Content-Type")
	text := string(body)

	// Never pass PDF bytes through stripHTML or text processing: sniff
	// first and redirect to the pdf_read tool (Contract B,
	// plan 20260905-research-audit-tools).
	if pdfSniff(contentType, body) {
		return tools.ToolResult{
			Success: true,
			Result: FetchResult{
				Content:     fmt.Sprintf("PDF detected (%d bytes). Use the pdf_read tool to extract text.", len(body)),
				URL:         resp.Request.URL.String(),
				StatusCode:  resp.StatusCode,
				ContentType: "application/pdf",
			},
			TaintLabel: taint.TaintExternal, // web-sourced content is externally tainted
		}, nil
	}

	// Strip HTML if the response looks like HTML
	if strings.Contains(strings.ToLower(contentType), "html") || strings.HasPrefix(strings.TrimSpace(text), "<!") {
		text = stripHTML(text)
	}

	// Sanitize output for injection patterns if security orchestrator is available
	if t.secOrch != nil && t.secOrch.InputSanitizer() != nil {
		sanitizeResult := t.secOrch.InputSanitizer().Sanitize(text)
		if sanitizeResult.WasModified || len(sanitizeResult.ThreatsDetected) > 0 {
			// Log the sanitization for audit trail
			slog.Debug("Web content sanitized",
				"url", url,
				"threats", len(sanitizeResult.ThreatsDetected),
				"modified", sanitizeResult.WasModified)
		}
		text = sanitizeResult.CleanText
	}

	// Truncate to max length
	truncated := false
	if len(text) > maxLength {
		text = text[:maxLength]
		truncated = true
	}

	result := FetchResult{
		Content:     text,
		URL:         resp.Request.URL.String(),
		StatusCode:  resp.StatusCode,
		ContentType: contentType,
		Truncated:   truncated,
	}

	// Build evidence: API response confirmation
	evidence := []models.Evidence{
		models.NewEvidence(
			models.EvidenceAPIResponse,
			url,
			fmt.Sprintf("status=%d,size=%d,content_type=%s", resp.StatusCode, len(body), contentType),
			t.Name(),
		),
	}

	return tools.ToolResult{
		Success:    true,
		Result:     result,
		Evidence:   evidence,
		TaintLabel: taint.TaintExternal, // web-sourced content is externally tainted
	}, nil
}

// pdfSniff reports whether the response is a PDF, per Contract B
// (plan 20260905-research-audit-tools): content-type OR %PDF magic bytes.
func pdfSniff(contentType string, body []byte) bool {
	if strings.Contains(strings.ToLower(contentType), "application/pdf") {
		return true
	}
	return bytes.HasPrefix(body, []byte("%PDF"))
}

// stripHTML converts HTML to plain text using a proper HTML parser.
func stripHTML(s string) string {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		// Should never happen with valid html.Parse, but return raw on error
		return s
	}

	var b strings.Builder
	renderText(&b, doc)

	text := b.String()
	text = multiWhitespaceRE.ReplaceAllString(text, "\n\n")
	return strings.TrimSpace(text)
}

// renderText recursively walks the HTML node tree and writes text content.
// It skips <script> and <style> blocks entirely and adds whitespace
// around block-level elements.
func renderText(b *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		b.WriteString(n.Data)
	case html.ElementNode:
		switch n.Data {
		case "script", "style", "noscript":
			// Skip these subtrees entirely
			return
		case "br":
			b.WriteByte('\n')
		case "p", "div", "h1", "h2", "h3", "h4", "h5", "h6":
			if n.FirstChild != nil {
				b.WriteByte('\n')
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				renderText(b, c)
			}
			b.WriteByte('\n')
			return
		case "li":
			b.WriteString("- ")
		case "tr":
			if n.FirstChild != nil {
				b.WriteByte('\n')
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderText(b, c)
		}
	case html.DocumentNode, html.DoctypeNode:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderText(b, c)
		}
	}
}

// Ensure WebFetchTool implements the Tool interface
var _ tools.Tool = (*WebFetchTool)(nil)

// ExecuteStreaming implements tools.StreamingTool with progress updates during fetch.
func (t *WebFetchTool) ExecuteStreaming(ctx context.Context, args map[string]any, onUpdate func(tools.ProgressUpdate)) (any, error) {
	url, _ := args["url"].(string)
	if url == "" {
		return nil, fmt.Errorf("no URL specified")
	}

	onUpdate(tools.ProgressUpdate{Message: fmt.Sprintf("fetching %s...", url), Percent: 10})

	// Check taint/exfiltration policy
	if t.secOrch != nil {
		if blocked, reason := t.secOrch.CheckWebFetch(url); blocked {
			return nil, fmt.Errorf("web fetch blocked by security policy: %s", reason)
		}
	}

	// SSRF guard: refuse private/loopback/link-local targets before
	// constructing the request. Uses the centralized guard when installed,
	// legacy checkURL otherwise.
	if !t.allowPrivateRanges {
		if err := t.checkURLGuarded(url); err != nil {
			return nil, fmt.Errorf("web_fetch blocked: %w", err)
		}
	}

	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, fmt.Errorf("only http:// and https:// URLs are supported")
	}

	maxLength := t.maxLength
	if ml, ok := args["max_length"].(float64); ok && ml > 0 {
		maxLength = int(ml)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("User-Agent", "Meept/0.2 (autonomous assistant)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,*/*")

	// Snapshot client under lock to avoid race with SetAllowPrivateRanges.
	t.clientMu.Lock()
	client := t.client
	t.clientMu.Unlock()

	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("request timed out after %v", t.timeout)
		}
		return nil, fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	onUpdate(tools.ProgressUpdate{Message: fmt.Sprintf("received response, reading body (%d status)...", resp.StatusCode), Percent: 40})

	limitedReader := io.LimitReader(resp.Body, MaxResponseSize)
	body, err := io.ReadAll(limitedReader)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	onUpdate(tools.ProgressUpdate{
		Message: fmt.Sprintf("received %d bytes, parsing response...", len(body)),
		Percent: 70,
	})

	contentType := resp.Header.Get("Content-Type")
	text := string(body)

	// Never pass PDF bytes through stripHTML or text processing: sniff
	// first and redirect to the pdf_read tool (Contract B,
	// plan 20260905-research-audit-tools).
	if pdfSniff(contentType, body) {
		return tools.ToolResult{
			Success: true,
			Result: FetchResult{
				Content:     fmt.Sprintf("PDF detected (%d bytes). Use the pdf_read tool to extract text.", len(body)),
				URL:         resp.Request.URL.String(),
				StatusCode:  resp.StatusCode,
				ContentType: "application/pdf",
			},
			TaintLabel: taint.TaintExternal, // web-sourced content is externally tainted
		}, nil
	}

	if strings.Contains(strings.ToLower(contentType), "html") || strings.HasPrefix(strings.TrimSpace(text), "<!") {
		text = stripHTML(text)
	}

	// Sanitize output for injection patterns if security orchestrator is available
	if t.secOrch != nil && t.secOrch.InputSanitizer() != nil {
		sanitizeResult := t.secOrch.InputSanitizer().Sanitize(text)
		if sanitizeResult.WasModified || len(sanitizeResult.ThreatsDetected) > 0 {
			slog.Debug("Web content sanitized (streaming)",
				"url", url,
				"threats", len(sanitizeResult.ThreatsDetected),
				"modified", sanitizeResult.WasModified)
		}
		text = sanitizeResult.CleanText
	}

	truncated := false
	if len(text) > maxLength {
		text = text[:maxLength]
		truncated = true
	}

	result := FetchResult{
		Content:     text,
		URL:         resp.Request.URL.String(),
		StatusCode:  resp.StatusCode,
		ContentType: contentType,
		Truncated:   truncated,
	}

	evidence := []models.Evidence{
		models.NewEvidence(
			models.EvidenceAPIResponse,
			url,
			fmt.Sprintf("status=%d,size=%d,content_type=%s", resp.StatusCode, len(body), contentType),
			t.Name(),
		),
	}

	partialJSON, _ := json.Marshal(map[string]any{"url": result.URL, "status": result.StatusCode, "size": len(body)})
	onUpdate(tools.ProgressUpdate{Message: "complete", Percent: 100, PartialResult: partialJSON})

	return tools.ToolResult{
		Success:    true,
		Result:     result,
		Evidence:   evidence,
		TaintLabel: taint.TaintExternal, // web-sourced content is externally tainted
	}, nil
}

// IsReadOnly reports that web fetches are always read-only.
func (t *WebFetchTool) IsReadOnly(map[string]any) bool { return true }

// IsConcurrencySafe reports that web fetches are safe for concurrent execution.
func (t *WebFetchTool) IsConcurrencySafe(map[string]any) bool { return true }

// Ensure WebFetchTool implements the StreamingTool interface.
var _ tools.StreamingTool = (*WebFetchTool)(nil)
