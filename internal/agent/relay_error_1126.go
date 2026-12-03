package agent

import (
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// RelayError (bughunt 2026-11-24 M8) carries a user-facing sentence
// together with the typed error the relay lost on the way here.
//
// The task-relay boundary turns failures into strings:
// handleTaskCompleted (handler.go) takes payload.Result / payload.Error off
// JSON and does UserFacingError(errors.New(relayError)), so every typed lane
// inside UserFacingError (llm.IsContextTooSmall, llm.IsTierFloorError, the
// errors.Is quota/empty checks) sees a brand-new *errors.errorString and
// dies — the user gets the sanitized raw text instead of the actionable
// sentence. Error() returns Text verbatim, so user copy is unchanged;
// Unwrap exposes Cause so errors.As/Is classifiers survive the hop.
type RelayError struct {
	// Text is the user-facing sentence (what the wire carries today).
	Text string
	// Cause is the typed error recovered from the relayed text, or nil
	// when the text carried no recognizable machine sentinel.
	Cause error
}

// Error returns the user sentence, never the raw sentinel internals.
func (r *RelayError) Error() string {
	if r == nil {
		return ""
	}
	return r.Text
}

// Unwrap exposes the typed cause so errors.As / errors.Is reach it.
func (r *RelayError) Unwrap() error {
	if r == nil {
		return nil
	}
	return r.Cause
}

// Machine-sentinel shapes this package can restore from relayed text. The
// llm error types render as "<sentinel>: provider=... model=..." (see
// llm.ContextTooSmallError.Error / llm.TierFloorError.Error).
//
// Fixwave 2026-11-27 (bughunt A-4/M6): the match is strings.Contains, not
// HasPrefix. Every production producer of a failed task's relayed result
// WRAPS the verdict before it reaches this seam — components.go
// "agent execution failed: %w", tactical.go "step X has validation error:",
// "reviewer error: ", and the planner's "planning failed: " lane — so a
// prefix match never fired on real relay text and the M8 typing restore was
// dead in production. The sentinel constants are unique repo-minted strings
// this package never accepts from user prose (the garbage pin below), so
// containment cannot over-match a non-context-too-small error: the verdict
// carries the structured provider=/model=/est_input= tail the regexes parse,
// and no producer legitimately embeds the sentinel inside a different error
// class (grep-verified across the producers above). The same argument covers
// the three sibling sentinels (regression RG-4): each producer prefix chain
// ends in exactly ONE sentinel whose full text is repo-minted — the
// "quota-blocked" phrase appears in resolver wraps ONLY as the
// ErrAllModelsQuotaBlocked prefix plus its own ": alias ..." tail, and the
// PM pool-exhaustion shape names CREDENTIALS, not "all models in alias" —
// while "empty content" only collides with the bare ErrEmptyResponse text
// itself ("intent analysis: empty content" wraps the same sentinel). Order
// matters: context-too-small is checked first because its verdict can also
// carry other phrases, and the remaining cases are mutually exclusive by
// sentinel text.
var (
	relayContextTooSmallRe = regexp.MustCompile(`(?i)\best_input=(\d+)\b.*?\bcontext_limit=(\d+)\b`)
	relayProviderIDRe      = regexp.MustCompile(`(?i)\bprovider=([^\s:,]+)`)
	relayModelIDRe         = regexp.MustCompile(`(?i)\bmodel=([^\s:,]+)`)
	// RefusalError.Error() renders "model refusal: provider=... source=...
	// reason=..." — these parse back the two structured fields the refusal
	// lanes classify on (issue #185: the refusal lane died on relay text).
	relayRefusalSourceRe = regexp.MustCompile(`(?i)\bsource=([^\s:,]+)`)
	relayRefusalReasonRe = regexp.MustCompile(`(?i)\breason=([^\s:,]+)`)
	// QuotaResetError tail fields: "code=Z" and optional
	// "resets_at=<RFC3339>" (llm/errors_quota.go Error()).
	relayQuotaCodeRe = regexp.MustCompile(`(?i)\bcode=([^\s:,]+)`)
	// RFC3339 stamps carry colons, so the capture class only excludes
	// whitespace/commas; trailing sentence punctuation is trimmed before
	// parse (same posture as tactical.go quotaResetAtFromMessage).
	relayResetsAtRe = regexp.MustCompile(`(?i)\bresets_at=(\S+)`)
)

// Machine-rendered prefixes restored by relayCause beyond the sentinel
// constants: *llm.QuotaResetError and *llm.RefusalError hard-code these
// shapes in their Error() (llm/errors_quota.go, llm/errors_refusal.go) and
// carry no sentinel constant. Matching the FULL "prefix: provider=" shape
// (not the bare phrase) keeps prose false-positives out of the typed
// restore, same posture as the garbage pin.
const (
	relayQuotaResetPrefix = "quota limit exceeded: provider="
	relayRefusalErrPrefix = "model refusal: provider="
)

// relayCause restores a typed error from relayed machine text, best-effort.
// It recognizes ONLY the constants/shapes this repo mints (never user
// prose): a context-too-small verdict, a tier-floor verdict, quota-blocked,
// empty response, a quota-reset verdict, and a model-refusal verdict. The
// returned errors satisfy llm.IsContextTooSmall / llm.IsTierFloorError via
// errors.As, llm.ErrAllModelsQuotaBlocked / llm.ErrEmptyResponse via
// errors.Is, and llm.IsQuotaResetError / errors.As[*llm.RefusalError] for
// the issue-#185 quota/refusal lanes. Numeric fields are parsed when the
// text carries them; absent fields stay zero rather than fabricated.
func relayCause(text string) error {
	if text == "" {
		return nil
	}
	switch {
	case strings.Contains(text, llm.ErrContextTooSmall.Error()):
		te := &llm.ContextTooSmallError{}
		if m := relayContextTooSmallRe.FindStringSubmatch(text); m != nil {
			te.EstInput = atoiSafe(m[1])
			te.ContextLimit = atoiSafe(m[2])
		}
		te.ProviderID = firstSubmatch(relayProviderIDRe, text)
		te.ModelID = firstSubmatch(relayModelIDRe, text)
		return te
	case strings.Contains(text, llm.ErrTierFloor.Error()):
		te := &llm.TierFloorError{Cause: errors.New(text)}
		te.ProviderID = firstSubmatch(relayProviderIDRe, text)
		te.ModelID = firstSubmatch(relayModelIDRe, text)
		return te
	case strings.Contains(text, llm.ErrAllModelsQuotaBlocked.Error()):
		return llm.ErrAllModelsQuotaBlocked
	case strings.Contains(text, llm.ErrEmptyResponse.Error()):
		return llm.ErrEmptyResponse
	case strings.Contains(text, relayQuotaResetPrefix):
		// *llm.QuotaResetError rendered by errors_quota.go:
		// "quota limit exceeded: provider=X model=Y code=Z [resets_at=T]".
		// The relay parks/quota lanes classify with
		// llm.IsQuotaResetError (errors.As), so recovering the typed
		// verdict restores the deferral policy on the consumer side.
		qe := &llm.QuotaResetError{}
		qe.ProviderID = firstSubmatch(relayProviderIDRe, text)
		qe.ModelID = firstSubmatch(relayModelIDRe, text)
		qe.Code = firstSubmatch(relayQuotaCodeRe, text)
		if raw := firstSubmatch(relayResetsAtRe, text); raw != "" {
			raw = strings.TrimRight(raw, ".,;:!?)\"'")
			if ts, err := time.Parse(time.RFC3339, raw); err == nil {
				qe.ResetAt = ts
			}
		}
		return qe
	case strings.Contains(text, relayRefusalErrPrefix):
		// *llm.RefusalError rendered by errors_refusal.go:
		// "model refusal: provider=X model=Y source=S reason=R".
		// The refusal lane (delegate classifyStopReason, loop_refusal)
		// recovers it via errors.As[*llm.RefusalError]; Source/
		// FinishReason parse back so the refusal shape stays structured.
		re := &llm.RefusalError{}
		re.ProviderID = firstSubmatch(relayProviderIDRe, text)
		re.ModelID = firstSubmatch(relayModelIDRe, text)
		re.Source = firstSubmatch(relayRefusalSourceRe, text)
		re.FinishReason = firstSubmatch(relayRefusalReasonRe, text)
		return re
	}
	return nil
}

// relayUserFacingIfTyped restores typed classification for a relayed
// machine error string (issue #185, 11-24 M8). It is the shared seam for
// both task relays: the text is routed through UserFacingError over a
// RelayError wrapper ONLY when relayCause recognizes one of the machine
// shapes this repo mints — known sentinel classes then render as their
// actionable sentence, and errors.As/Is classifiers recover the type from
// the wrapper's Unwrap. Unknown (user-prose) errors return the text
// byte-identically, so no relayed plain-language failure ever changes its
// user-visible copy through this seam.
func relayUserFacingIfTyped(text string) string {
	if text == "" {
		return ""
	}
	cause := relayCause(text)
	if cause == nil {
		return text
	}
	return UserFacingError(&RelayError{Text: text, Cause: cause})
}

// relayFailureTextForPublish is the notification-side twin of
// relayUserFacingIfTyped (issue #223): it maps a relayed machine verdict
// to its actionable user sentence (same seam the chat reply path uses)
// and, for text carrying a repo-minted machine sentinel, hands back the
// FULL verdict text so downstream typed-restore lanes (quota resets_at,
// provider/model fields) keep every byte. Ordinary prose falls back to
// the display cut (first line, 400 chars) the producer has always
// applied — the exemption widens nothing for user text.
func relayFailureTextForPublish(text string) string {
	if text == "" {
		return ""
	}
	// Producer-side preservation FIRST: a recognized sentinel means the
	// text is repo-minted machine verdict, not display prose — its
	// structured tail must survive truncation or relayCause (and every
	// errors.As/Is lane behind it) loses the fields it parses back.
	if relayCause(text) != nil {
		return text
	}
	return truncateString(firstLine(text), 400)
}

// firstSubmatch returns capture group 1 of the first match, or "".
func firstSubmatch(re *regexp.Regexp, text string) string {
	m := re.FindStringSubmatch(text)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// atoiSafe parses a positive int, returning 0 on any noise (relay text is
// user-adjacent input; a parse failure must never break the error path).
func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
		if n > 1<<31-1 {
			return 0
		}
	}
	return n
}
